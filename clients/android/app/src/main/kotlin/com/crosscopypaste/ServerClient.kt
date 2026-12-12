package com.crosscopypaste

import org.json.JSONException
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.net.ConnectException
import java.net.NoRouteToHostException
import java.net.Proxy
import java.net.SocketTimeoutException
import java.net.URI
import java.net.URISyntaxException
import java.net.URL
import java.net.UnknownHostException
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.CertificateExpiredException
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.SSLPeerUnverifiedException
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/** A problem worth showing to the user as-is; [kind] decides what the app offers to do about it. */
open class AppException(message: String, val kind: Kind = Kind.OTHER, cause: Throwable? = null) : Exception(message, cause) {
    enum class Kind {
        /** No connection to the server. */
        UNREACHABLE,

        /** This device was revoked, or the secret changed (or, on the Cloud, signed out): set it up, or sign in, again. */
        REVOKED,

        /** The server's certificate isn't trusted: its own has changed, say. Set up again. */
        UNTRUSTED,

        /** A clip was sealed with a different key. */
        DECRYPT,

        /** The server needs a newer version of this app. */
        TOO_OLD,
        OTHER,
    }
}

/** A clip that couldn't be decrypted: sealed with a different key. (Not one that's only too old.) */
class DecryptException(message: String, cause: Throwable?) : AppException(message, AppException.Kind.DECRYPT, cause)

/**
 * A clip larger than the plan's clip size as this phone last heard it
 * ([limit], bytes of text): to send, or as the server handed it out. The plan
 * may have grown since, so [Clips] asks again before it gives up.
 */
class ClipTooLargeException(message: String, val limit: Long) : AppException(message)

sealed interface Received {
    data class Clip(val text: String, val from: String?, val fromApp: String?, val at: Long) : Received
    data object Nothing : Received
}

/**
 * [via] is "local" when the phone reaches its own server directly on the home
 * network, "web" through a public address. On the Cloud it's "", and [account]
 * says what this device's account has.
 */
data class DeviceInfo(
    val id: String,
    val name: String,
    val via: String = "",
    val account: AccountInfo? = null,
    /** Whether the account's apps send problem reports ([Reports]). */
    val reports: Boolean = true,
    /** The plan's clip size, bytes of text; 0 if the server didn't say. On the Cloud and on a server of your own. */
    val clipBytes: Long = 0,
)

/**
 * A Cloud account, as a device sees it: for the account menu, and for the
 * Account page what else GET /device says (not kept: asked for afresh). Times
 * are ms; [passkeys] says whether the Cloud has them turned on.
 */
data class AccountInfo(
    val email: String,
    val plan: String,
    val limits: Limits,
    val deviceCount: Int,
    val premium: Limits?,
    val passkeys: Boolean = false,
    /** When the password last changed; null if never. */
    val passwordChanged: Long? = null,
    /** A new address waiting for its link to be opened. */
    val emailChange: EmailChange? = null,
    /** Until when the address can't change again (once a month); null if it can now. */
    val emailChangeAfter: Long? = null,
)

/** A new device's own token, swapped for its setup code's, and the content key, wrapped with the setup code's secret. */
data class Claimed(val device: DeviceInfo, val token: String, val wrappedKey: ByteArray)

/**
 * Talks to a CrossCopyPaste server as one device: its own token, and the
 * content key that clips are encrypted with before they leave. Trusts the
 * usual certificate authorities (a Cloudflare Tunnel, say) plus, for direct use
 * on your network, the server's own CA: the one it was set up with, or, while
 * setting up, the one with the fingerprint in the setup code. Plain JVM code so
 * it can be unit-tested.
 */
class ServerClient(
    serverUrl: String,
    /** None for the Cloud's sign-in calls ([CloudApi]). */
    private val token: String = "",
    private val key: ByteArray = ByteArray(0),
    caBytes: ByteArray? = null,
    /** Sent as X-Ccopy-App, like "android/0.2.0": for the web UI's device list, and for the server's "update the app" gate ([APP]). */
    private val app: String = APP,
    caSha256: ByteArray? = null,
    /** This phone's name, for the clips it sends. */
    private val name: String = "",
    /** Hears whether each request reached the server, for [Reports]. */
    private val onReach: ((Boolean) -> Unit)? = null,
    /** The plan's clip size as last heard ([DeviceInfo.clipBytes]); 0 if not known. */
    private val clipBytes: Long = 0,
    /** The longest a request may take, start to end, in ms ([DEADLINE]); sending or receiving a clip, twice that. */
    private val deadline: Long = DEADLINE,
) {
    private val base: String = normalizeUrl(serverUrl) ?: throw AppException("The server address should look like https://clips.example.com")
    private val host: String = base.removePrefix("https://")
    private val settingUp = caSha256 != null
    private val trust: OwnCa? = if (caBytes != null || caSha256 != null) OwnCa(caBytes?.let(::parseCa), caSha256) else null
    private val sockets: SSLSocketFactory? = trust?.let { SSLContext.getInstance("TLS").apply { init(null, arrayOf(it), null) }.socketFactory }

    /** The server's own CA, if a connection needed it: to keep with the setup. */
    val ownCa: ByteArray? get() = trust?.used?.encoded
    private val cloud: Boolean = base == CloudApi.CLOUD_URL

    /**
     * Swaps the setup code's one-time token (this client's) for the device's
     * own. Once the device has used its own token, the setup code is dead.
     * [claimKey] is this phone's ([Settings.claimKey]): the claim it makes is
     * the same each time, so claiming again after a lost answer works, while
     * somebody who copied the code and claimed it first makes this one fail
     * (409), so the phone learns of it. [install] is which phone this is ([phoneId]).
     */
    fun claim(claimKey: ByteArray, install: ByteArray? = null): Claimed {
        val body = JSONObject().put("claim", E2e.b64(claimValue(claimKey, token)))
        if (install != null) body.put("install", E2e.b64(install))
        val o = json(call("POST", "/device/claim", body.toString()))
        val token = o.optString("token")
        if (token.isEmpty()) throw AppException("The server didn't give this phone a token.")
        val wrapped = runCatching { E2e.unb64(o.optString("wrappedKey")) }.getOrDefault(ByteArray(0))
        return Claimed(DeviceInfo(o.optString("id"), o.optString("name")), token, wrapped)
    }

    /** This device's id and name; also checks the connection and that it's still allowed in. */
    fun device(): DeviceInfo = deviceInfo(call("GET", "/device"))

    /** Renames this device; returns the name the server keeps (tidied up). */
    fun rename(name: String): DeviceInfo =
        deviceInfo(call("POST", "/device", JSONObject().put("name", name).toString()))

    /**
     * The newest version of this app that the server knows of (GET
     * /api/status, "apps"), for the update card; null if it names none. The
     * status needs no token, so none goes with it.
     */
    fun newestApp(): String? = newestApp(request("GET", "/api/status", bearer = "").ok().json())

    /** Removes this device: signing out of the Cloud, which frees its place on the plan. */
    fun signOut() {
        call("DELETE", "/device")
    }

    /** Has the server keep the content key [wrapped] for a passkey used on this phone ([PasskeyKey]); [phone] is what it calls itself. */
    fun rememberPasskey(credentialId: String, phone: String, wrapped: ByteArray) {
        call("POST", "/device/passkey", JSONObject().put("credentialId", credentialId).put("browser", phone).put("wrappedKey", E2e.b64(wrapped)).toString())
    }

    /** Which browser is asking this phone to unlock it, like "Chrome on Windows", and since how many seconds. */
    fun unlockRequest(unlock: PhoneUnlock): Pair<String, Long> {
        val o = json(call("GET", "/device/unlock/${unlock.id}"))
        return o.optString("browser").take(60).ifEmpty { "A browser" } to o.optLong("age").coerceIn(0, 3600)
    }

    /** Sends the browser the content key, so that only it can open it. */
    fun unlock(unlock: PhoneUnlock) {
        val a = unlock.answer(key)
        val body = JSONObject().put("publicKey", E2e.b64(a.publicKey)).put("wrappedKey", E2e.b64(a.wrappedKey))
        call("POST", "/device/unlock/${unlock.id}", body.toString())
    }

    /** "Not me". */
    fun refuseUnlock(unlock: PhoneUnlock) {
        call("DELETE", "/device/unlock/${unlock.id}")
    }

    /**
     * Encrypts [text] and sends it. A text larger than the plan's clip size
     * (its UTF-8 bytes, as the server counts them) doesn't leave the phone.
     */
    fun send(text: String): E2e.Sealed {
        if (clipBytes > 0 && text.toByteArray(Charsets.UTF_8).size > clipBytes) throw clipTooLarge(clipBytes, cloud)
        val sealed = E2e.seal(key, text, E2e.Header(System.currentTimeMillis(), name, app))
        val body = JSONObject().put("iv", sealed.iv).put("data", sealed.data).put("chars", sealed.chars)
        call("PUT", "/clip", body.toString())
        return sealed
    }

    /** Tells the server what kind of problem happened here ([Reports]): never what was copied. */
    fun report(kind: String, system: String) {
        call("POST", "/device/report", JSONObject().put("kind", kind).put("os", system).toString())
    }

    /** Fetches and decrypts the waiting clip. */
    fun receive(): Received {
        val r = call("GET", "/clip")
        if (r.code == 204) return Received.Nothing
        val o = json(r)
        val clip = try {
            E2e.open(key, o.getString("iv"), o.getString("data"), System.currentTimeMillis(), MAX_AGE)
        } catch (e: DecryptException) {
            throw if (cloud) cloudDecryptError(e) else e
        } catch (e: JSONException) {
            throw AppException("The server sent a clip this app doesn't understand.", cause = e)
        }
        return Received.Clip(clip.text, clip.header.from.ifEmpty { null }, clip.header.app.ifEmpty { null }, clip.header.at)
    }

    /** An answer: its status and body. [ok] throws what a status other than 2xx means. */
    inner class Response(val code: Int, val body: ByteArray) {
        fun ok(): Response {
            if (code !in 200..299) throw statusError(code, body)
            return this
        }

        fun json(): JSONObject = try {
            JSONObject(String(body, Charsets.UTF_8))
        } catch (e: JSONException) {
            throw unexpected(e)
        } catch (e: StackOverflowError) {
            // JSON nested thousands deep: no server of ours sends that.
            throw unexpected(e)
        }
    }

    private fun call(method: String, path: String, json: String? = null): Response = request(method, path, json).ok()

    /**
     * Sends a request and returns the answer, whatever its status; a
     * [AppException] if it couldn't. [bearer] is the token it goes with: this
     * client's, or a device's that only just got it ([CloudApi.passwordKey]).
     *
     * Connecting and each read have their own time limits, but a server that
     * sends a byte now and then would pass both: the [deadline] ends the
     * request whatever it's doing, so that one server can't hold up all the
     * others ([Clips] does one thing at a time).
     */
    fun request(method: String, path: String, json: String? = null, bearer: String = token): Response {
        try {
            val response = try {
                attempt(method, path, json, bearer)
            } catch (e: IOException) {
                // A dropped connection (one reused after it went stale): a
                // request that's safe to repeat goes once more, at once.
                if (method == "GET" && dropped(e)) attempt(method, path, json, bearer) else throw e
            }
            onReach?.invoke(true)
            return response
        } catch (e: IOException) {
            val err = describe(e)
            if (err.kind == AppException.Kind.UNREACHABLE) onReach?.invoke(false)
            throw err
        }
    }

    /** One try of [request]: [CONNECT_TIMEOUT] to connect, [QUIET_TIMEOUT] without a byte, the [deadline] in all (twice that for a clip). */
    private fun attempt(method: String, path: String, json: String?, bearer: String): Response {
        val conn = URI(base + path).toURL().openConnection(Proxy.NO_PROXY) as HttpsURLConnection
        val clip = path == "/clip"
        val timedOut = AtomicBoolean(false)
        val timer = DEADLINES.schedule({
            timedOut.set(true)
            conn.disconnect() // the read or write under way fails at once
        }, if (clip) deadline * 2 else deadline, TimeUnit.MILLISECONDS)
        try {
            sockets?.let { conn.sslSocketFactory = it }
            conn.connectTimeout = CONNECT_TIMEOUT
            conn.readTimeout = QUIET_TIMEOUT
            conn.instanceFollowRedirects = false
            conn.useCaches = false
            conn.requestMethod = method
            if (bearer.isNotEmpty()) conn.setRequestProperty("Authorization", "Bearer $bearer")
            conn.setRequestProperty("X-Ccopy-App", app)
            conn.setRequestProperty("User-Agent", "CrossCopyPaste-Android")
            conn.setRequestProperty("Accept", "application/json")
            if (json != null) {
                val bytes = json.toByteArray(Charsets.UTF_8)
                conn.doOutput = true
                conn.setRequestProperty("Content-Type", "application/json")
                conn.setFixedLengthStreamingMode(bytes.size)
                conn.outputStream.use { it.write(bytes) }
            }
            val code = conn.responseCode
            val stream: InputStream? = if (code >= 400) conn.errorStream else if (code == 204) null else conn.inputStream
            val body = stream?.use { readLimited(it, answerLimit(code, method, clip)) } ?: ByteArray(0)
            return Response(code, body)
        } catch (e: IOException) {
            throw if (timedOut.get()) SocketTimeoutException("no answer within the deadline") else e
        } finally {
            timer.cancel(false)
            conn.disconnect()
        }
    }

    /**
     * Whether a request failed because its connection dropped (reset, closed
     * or cut short), as one reused after it went stale does: then one more try
     * at once can work. Not a timeout, a refused connection or no route.
     */
    private fun dropped(e: IOException): Boolean {
        if (e is SocketTimeoutException || e is ConnectException || e is NoRouteToHostException) return false
        val text = (e.message ?: "").lowercase()
        return e is java.io.EOFException || e is java.net.SocketException ||
            "unexpected end of stream" in text || "connection reset" in text || "broken pipe" in text
    }

    /**
     * How much of an answer this app reads, so that a server can't make it run
     * out of memory: a clip, by the plan's clip size when it's known (its
     * header, tag, base64 and JSON on top, as the server allows for them);
     * anything else is small.
     */
    private fun answerLimit(code: Int, method: String, clip: Boolean): Limit = when {
        code >= 400 -> Limit(64 * 1024) { unexpected(null) }
        !clip || method != "GET" -> Limit(256 * 1024) { unexpected(null) }
        clipBytes > 0 -> Limit(minOf(MAX_RESPONSE.toLong(), (clipBytes + E2e.MAX_HEADER + 16) * 4 / 3 + 4096).toInt()) { clipTooLarge(clipBytes, cloud) }
        else -> Limit(MAX_RESPONSE) { AppException("The clip is larger than this app accepts (16 MB).") }
    }

    /** At most [bytes]; [error] says what a longer answer means. */
    private class Limit(val bytes: Int, val error: () -> AppException)

    private fun json(r: Response): JSONObject = r.json()

    private fun deviceInfo(r: Response): DeviceInfo {
        val o = json(r)
        val account = o.optString("email").takeIf { it.isNotEmpty() }?.let {
            AccountInfo(
                email = it,
                plan = o.optString("plan"),
                limits = CloudApi.limits(o.optJSONObject("limits") ?: JSONObject()),
                deviceCount = o.optInt("deviceCount"),
                premium = o.optJSONObject("premium")?.let(CloudApi::limits),
                passkeys = o.optBoolean("passkeys"),
                passwordChanged = parseTime(o.optString("passwordChanged")),
                emailChange = o.optJSONObject("emailChange")?.let(::emailChange),
                emailChangeAfter = parseTime(o.optString("emailChangeAfter")),
            )
        }
        val clipBytes = o.optJSONObject("limits")?.optLong("clipBytes")?.coerceAtLeast(0) ?: 0
        return DeviceInfo(o.optString("id"), o.optString("name"), o.optString("via"), account, o.optBoolean("reports", true), clipBytes)
    }

    private fun statusError(code: Int, body: ByteArray): AppException {
        if (code == 401) {
            return AppException(
                if (cloud) {
                    "This phone was signed out. It was removed in the web app, or your password was reset. Sign in again to keep using it."
                } else {
                    "This phone was removed. It was revoked in the web UI, or the secret was changed. Set it up again to keep using it."
                },
                AppException.Kind.REVOKED,
            )
        }
        if (code == 426) return tooOld(body)
        if (code == 429) return AppException("Too many tries. Wait a moment, then try again.")
        // Over the plan's clip size: said in words, as the plans are, with the limit the server gives.
        if (code == 413) {
            val limit = runCatching { JSONObject(String(body, Charsets.UTF_8)).optLong("limit") }.getOrDefault(0)
            if (limit > 0) return clipTooLarge(limit, cloud)
        }
        val detail = runCatching { JSONObject(String(body, Charsets.UTF_8)).optString("error") }.getOrNull()?.trim().orEmpty()
        return AppException(
            when {
                detail.isNotEmpty() -> detail.replaceFirstChar { it.uppercase() }.let { if (it.endsWith('.')) it else "$it." }
                code == 404 || code == 405 -> "The server doesn't know this request. Update this app and the server."
                else -> "The server answered with HTTP $code."
            },
        )
    }

    private fun describe(e: IOException): AppException {
        val chain = generateSequence<Throwable>(e) { it.cause }.toList()
        val text = chain.joinToString(" ") { "${it.javaClass.simpleName} ${it.message}" }.lowercase()
        return when {
            e is UnknownHostException || e is SocketTimeoutException || e is ConnectException || e is NoRouteToHostException ->
                AppException("Can't reach $host. Check this phone's internet connection. Send and Receive work again as soon as it's back.", AppException.Kind.UNREACHABLE, e)
            // Before the checks below: the validator's own exceptions, which an expired certificate comes wrapped in, name "pkix" or "certpath".
            chain.any { it is CertificateExpiredException } ->
                AppException("The server's certificate has expired. Restart the server to renew it.", AppException.Kind.UNTRUSTED, e)
            e is SSLPeerUnverifiedException || "hostname" in text || "subject alternative name" in text ->
                AppException("The server's certificate doesn't cover $host. Add it to CCOPY_HOSTS on the server and restart it.", AppException.Kind.UNTRUSTED, e)
            "trust anchor" in text || "pkix" in text || "certpath" in text ->
                AppException(
                    if (settingUp) {
                        "The certificate at $host isn't your server's: something else may be answering there. Nothing was set up."
                    } else {
                        "The server's certificate isn't trusted. Set this phone up again, with a new setup code from the web UI opened at https://$host."
                    },
                    AppException.Kind.UNTRUSTED,
                    e,
                )
            "expired" in text -> AppException("The server's certificate has expired. Restart the server to renew it.", AppException.Kind.UNTRUSTED, e)
            e is SSLException -> AppException("A secure connection to $host failed: ${e.message}", AppException.Kind.UNREACHABLE, e)
            else -> AppException("Couldn't talk to the server: ${e.message ?: e.javaClass.simpleName}", AppException.Kind.UNREACHABLE, e)
        }
    }

    companion object {
        /**
         * How far a clip's time may be from this phone's: clips wait a day at
         * most, on the Cloud or a server of your own. The rest is for clocks
         * that are off.
         */
        private const val MAX_AGE = 25 * 3600_000L

        /**
         * Largest clip this app downloads when it doesn't know the plan's clip
         * size: 16 MB of text, the most a server of your own takes, encrypted
         * and in base64 (24 MiB).
         */
        const val MAX_RESPONSE = 24 shl 20

        /**
         * What this app is, and its version, sent as X-Ccopy-App with every
         * request (docs/protocol.md): the server's "update the app" gate
         * (CCOPY_MIN_APPS) goes by it, and lets an app that gives no version
         * through. Signing in and creating an account too, so an app too old
         * for the server is told before it takes a place on the plan.
         */
        val APP: String = "android/" + BuildConfig.VERSION_NAME

        /** The longest a request may take, start to end ([request]): every request is small and answered at once. A clip gets twice as long (30 s). */
        const val DEADLINE = 15_000L

        /** How long connecting may take, and how long the server may go without sending a byte. */
        const val CONNECT_TIMEOUT = 8_000
        const val QUIET_TIMEOUT = 8_000

        /** Ends requests that run past their deadline. One thread, which only ever closes connections. */
        private val DEADLINES = Executors.newSingleThreadScheduledExecutor { Thread(it, "request deadlines").apply { isDaemon = true } }

        /** An answer that isn't one this app expects (one that's far too large, say). */
        private fun unexpected(cause: Throwable?) = AppException("The server's answer wasn't what this app expects.", cause = cause)

        /** A clip over the plan's clip size ([limit], bytes of text), said in words as the plans are; whose limit it is depends on [cloud]. */
        fun clipTooLarge(limit: Long, cloud: Boolean) = ClipTooLargeException(
            if (cloud) {
                "This clip is too long for your plan, which takes clips of up to ${Words.clipWords(limit)}."
            } else {
                "This clip is too long for your server, which takes clips of up to ${Words.clipWords(limit)}."
            },
            limit,
        )

        /**
         * A clip the content key doesn't open, on the Cloud: there's no secret
         * there to have changed, but a password reset makes a new key.
         */
        fun cloudDecryptError(e: DecryptException) = DecryptException(
            "The clip couldn't be decrypted: it was sent with a different key. If your password was reset, sign in again on the device that sent it.",
            e.cause,
        )

        /**
         * `https://host[:port][/]` → `https://host[:port]`, or null if it isn't
         * one: the host must be a hostname or IP and the port a number.
         */
        fun normalizeUrl(raw: String): String? {
            val u = raw.trim().trimEnd('/')
            if (!u.startsWith("https://", ignoreCase = true) || u.length <= 8) return null
            val uri = try {
                URI("https://" + u.substring(8))
            } catch (e: URISyntaxException) {
                return null
            }
            if (uri.host == null || uri.rawUserInfo != null || uri.rawQuery != null || uri.rawFragment != null) return null
            if (!uri.rawPath.isNullOrEmpty()) return null
            if (uri.port != -1 && uri.port !in 1..65535) return null
            return "https://" + uri.rawAuthority
        }

        /** Reads a CA certificate (PEM or DER), and makes sure it is one. */
        fun parseCa(bytes: ByteArray): X509Certificate {
            val cert = try {
                CertificateFactory.getInstance("X.509").generateCertificate(ByteArrayInputStream(bytes)) as X509Certificate
            } catch (e: CertificateException) {
                throw AppException("The server's certificate can't be read. Set this phone up again.", AppException.Kind.UNTRUSTED, e)
            }
            if (cert.basicConstraints < 0) throw AppException("The server's certificate isn't a CA's. Set this phone up again.", AppException.Kind.UNTRUSTED)
            return cert
        }

        /** What a phone claims a setup code with: HMAC-SHA256 of its token, keyed with the phone's claim key (docs/protocol.md, Devices). */
        fun claimValue(claimKey: ByteArray, setupToken: String): ByteArray =
            Mac.getInstance("HmacSHA256").apply { init(SecretKeySpec(claimKey, "HmacSHA256")) }.doFinal(setupToken.toByteArray(Charsets.UTF_8))

        fun charsLabel(n: Int): String = if (n == 1) "1 character" else "%,d characters".format(n)

        /** A 426 answer: the server needs a newer version of this app, `min` or newer if it says (docs/protocol.md). */
        fun tooOld(body: ByteArray): AppException {
            val min = runCatching { JSONObject(String(body, Charsets.UTF_8)).optString("min") }.getOrNull().orEmpty()
            val needs = if (min.isEmpty()) "" else ", which needs $min or newer"
            return AppException("This version is too old for the server$needs. Update it to keep sending and receiving.", AppException.Kind.TOO_OLD)
        }

        /**
         * This app's entry in a status's "apps", like "0.5.9": absent when the
         * server knows of no release (a build from source), and ignored unless
         * it's a version ([Updates.isVersion]).
         */
        fun newestApp(status: JSONObject): String? =
            status.optJSONObject("apps")?.optString("android")?.takeIf(Updates::isVersion)

        /** "windows/0.2.0" → "Windows app", as the web UI says it. Null for the web UI itself. */
        fun appLabel(app: String?): String? {
            val name = app?.substringBefore('/')?.trim().orEmpty()
            return when (name) {
                "" -> null
                "android" -> "Android app"
                "ios" -> "iPhone app"
                "windows" -> "Windows app"
                "cli" -> "Command line"
                "macos" -> "Mac app"
                else -> name
            }
        }

        private fun readLimited(input: InputStream, limit: Limit): ByteArray {
            val out = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                if (out.size() + n > limit.bytes) throw limit.error()
                out.write(buf, 0, n)
            }
            return out.toByteArray()
        }
    }
}

/**
 * Trusts the system's certificate authorities and also one of the server's own:
 * [ca], or the one with the fingerprint [sha256], which the server sends along
 * with its certificate. Every check is the platform's own; this only says what
 * to check against. (The server's name is checked as usual.)
 */
@android.annotation.SuppressLint("CustomX509TrustManager")
private class OwnCa(private val ca: X509Certificate?, private val sha256: ByteArray?) : X509TrustManager {
    /** [ca], or the one found, once a connection needed it. */
    @Volatile
    var used: X509Certificate? = null
        private set

    private val system = trusting(null)

    override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) = system.checkClientTrusted(chain, authType)

    override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {
        try {
            system.checkServerTrusted(chain, authType)
        } catch (e: CertificateException) {
            val own = ca ?: chain.firstOrNull { sha256 != null && MessageDigest.isEqual(sha256, MessageDigest.getInstance("SHA-256").digest(it.encoded)) } ?: throw e
            if (own.basicConstraints < 0) throw e
            trusting(own).checkServerTrusted(chain, authType)
            used = own
        }
    }

    override fun getAcceptedIssuers(): Array<X509Certificate> = system.acceptedIssuers + listOfNotNull(ca)

    /** The platform's own checks, against [ca] only; the system's authorities for null. */
    private fun trusting(ca: X509Certificate?): X509TrustManager {
        val keys = ca?.let {
            KeyStore.getInstance(KeyStore.getDefaultType()).apply {
                load(null, null)
                setCertificateEntry("crosscopypaste-ca", it)
            }
        }
        return TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(keys) }
            .trustManagers.filterIsInstance<X509TrustManager>().first()
    }
}
