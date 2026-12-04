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
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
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
        OTHER,
    }
}

/** A clip that couldn't be decrypted: sealed with a different key. (Not one that's only too old.) */
class DecryptException(message: String, cause: Throwable?) : AppException(message, AppException.Kind.DECRYPT, cause)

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
)

/** A Cloud account, as a device sees it: for the home screen's Account section. */
data class AccountInfo(val email: String, val plan: String, val limits: Limits, val deviceCount: Int, val premium: Limits?)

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
    /** Sent as X-Ccopy-App, like "android/0.2.0", for the web UI's device list. */
    private val app: String = "android",
    caSha256: ByteArray? = null,
    /** This phone's name, for the clips it sends. */
    private val name: String = "",
    /** Hears whether each request reached the server, for [Reports]. */
    private val onReach: ((Boolean) -> Unit)? = null,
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
     * [install] is which phone this is ([phoneId]).
     */
    fun claim(install: ByteArray? = null): Claimed {
        val body = JSONObject().apply { if (install != null) put("install", E2e.b64(install)) }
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

    /** Removes this device: signing out of the Cloud, which frees its place on the plan. */
    fun signOut() {
        call("DELETE", "/device")
    }

    /** Deletes the whole Cloud account, with a fresh signature from the password ([CloudApi.signedToDelete]). */
    fun deleteAccount(signed: JSONObject) {
        val r = request("DELETE", "/device/account", signed.toString())
        if (r.code == 403) throw AppException("That isn’t your password.")
        r.ok()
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

    /** Encrypts [text] and sends it. */
    fun send(text: String): E2e.Sealed {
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
            E2e.open(key, o.getString("iv"), o.getString("data"), System.currentTimeMillis(), if (cloud) MAX_AGE_CLOUD else MAX_AGE)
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
            throw AppException("The server's answer wasn't what this app expects.", cause = e)
        }
    }

    private fun call(method: String, path: String, json: String? = null): Response = request(method, path, json).ok()

    /** Sends a request and returns the answer, whatever its status; a [AppException] if it couldn't. */
    fun request(method: String, path: String, json: String? = null): Response {
        val conn = URI(base + path).toURL().openConnection(Proxy.NO_PROXY) as HttpsURLConnection
        try {
            sockets?.let { conn.sslSocketFactory = it }
            conn.connectTimeout = 8_000
            conn.readTimeout = 20_000
            conn.instanceFollowRedirects = false
            conn.useCaches = false
            conn.requestMethod = method
            if (token.isNotEmpty()) conn.setRequestProperty("Authorization", "Bearer $token")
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
            onReach?.invoke(true)
            val stream: InputStream? = if (code >= 400) conn.errorStream else if (code == 204) null else conn.inputStream
            val body = stream?.use { readLimited(it, if (code >= 400) 64 * 1024 else MAX_RESPONSE) } ?: ByteArray(0)
            return Response(code, body)
        } catch (e: IOException) {
            val err = describe(e)
            if (err.kind == AppException.Kind.UNREACHABLE) onReach?.invoke(false)
            throw err
        } finally {
            conn.disconnect()
        }
    }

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
            )
        }
        return DeviceInfo(o.optString("id"), o.optString("name"), o.optString("via"), account, o.optBoolean("reports", true))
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
        if (code == 429) return AppException("Too many tries. Wait a moment, then try again.")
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
         * How far a clip's time may be from this phone's: clips wait 10 minutes on
         * the Cloud, and a day at most on a server of your own. The rest is for
         * clocks that are off.
         */
        private const val MAX_AGE_CLOUD = 30 * 60_000L
        private const val MAX_AGE = 25 * 3600_000L

        /** Largest answer this app downloads (an encrypted 16 MB clip, in base64). */
        const val MAX_RESPONSE = 24 shl 20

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

        fun charsLabel(n: Int): String = if (n == 1) "1 character" else "%,d characters".format(n)

        /** "windows/0.2.0" → "Windows app", as the web UI says it. Null for the web UI itself. */
        fun appLabel(app: String?): String? {
            val name = app?.substringBefore('/')?.trim().orEmpty()
            return when (name) {
                "" -> null
                "android" -> "Android app"
                "ios" -> "iPhone app"
                "windows" -> "Windows app"
                "ccopy", "linux" -> "Linux app"
                "macos" -> "Mac app"
                else -> name
            }
        }

        private fun readLimited(input: InputStream, limit: Int): ByteArray {
            val out = ByteArrayOutputStream()
            val buf = ByteArray(8192)
            while (true) {
                val n = input.read(buf)
                if (n < 0) break
                if (out.size() + n > limit) throw AppException("The clip is larger than this app accepts (16 MB).")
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
