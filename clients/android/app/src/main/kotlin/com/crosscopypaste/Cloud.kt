package com.crosscopypaste

import org.bouncycastle.crypto.digests.SHA256Digest
import org.bouncycastle.crypto.generators.Argon2BytesGenerator
import org.bouncycastle.crypto.generators.HKDFBytesGenerator
import org.bouncycastle.crypto.params.Argon2Parameters
import org.bouncycastle.crypto.params.Ed25519PrivateKeyParameters
import org.bouncycastle.crypto.params.HKDFParameters
import org.bouncycastle.crypto.signers.Ed25519Signer
import org.json.JSONArray
import org.json.JSONObject
import java.security.GeneralSecurityException
import java.security.SecureRandom
import java.text.Normalizer
import javax.crypto.Cipher
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec

/**
 * Cross Copy Paste Cloud's keys (docs/protocol.md, "Keys at a glance"). The
 * password makes the unlock key here, with Argon2id; from it come the sign-in
 * key (Ed25519, whose public half the server keeps) and the wrap key, which
 * opens the content key the server keeps wrapped. The password never leaves
 * the phone. Plain JVM code, so the protocol's test vectors check it.
 */
object CloudKeys {
    private val random = SecureRandom()
    private val HKDF_SALT = "CrossCopyPaste".toByteArray(Charsets.UTF_8)
    private val WRAP_AAD = "ccopy v2 wrap".toByteArray(Charsets.UTF_8)

    /** An account's password hashing: Argon2id with its salt and costs. */
    data class Kdf(val salt: ByteArray, val m: Int, val t: Int, val p: Int) {
        fun toJson(): JSONObject = JSONObject().put("type", "argon2id").put("salt", E2e.b64(salt)).put("m", m).put("t", t).put("p", p)

        override fun equals(other: Any?) = other is Kdf && salt.contentEquals(other.salt) && m == other.m && t == other.t && p == other.p

        override fun hashCode() = salt.contentHashCode() * 31 + m * 7 + t * 3 + p

        companion object {
            /** A new account's: 16 random bytes of salt, 64 MiB, 3 passes, 4 lanes. */
            fun new(): Kdf = Kdf(ByteArray(16).also(random::nextBytes), 65536, 3, 4)

            /**
             * The server's, refused outside the protocol's bounds so a server
             * can't weaken the key or stall the phone.
             */
            fun parse(o: JSONObject): Kdf {
                if (o.optString("type") != "argon2id") throw AppException("This server signs in a way this app doesn't know. Update Cross Copy Paste.")
                val salt = runCatching { E2e.unb64(o.optString("salt")) }.getOrNull()
                val m = o.optInt("m")
                val t = o.optInt("t")
                val p = o.optInt("p")
                if (salt == null || salt.size !in 16..64 || m !in 65536..262144 || t !in 3..4 || p !in 4..16) {
                    throw AppException("The server asked for weaker (or far slower) password hashing than Cross Copy Paste uses, so the app stopped.")
                }
                return Kdf(salt, m, t, p)
            }
        }
    }

    /** Argon2id of the password in Unicode NFC, so any keyboard gives the same key. */
    fun unlockKey(password: String, kdf: Kdf): ByteArray {
        val params = Argon2Parameters.Builder(Argon2Parameters.ARGON2_id)
            .withVersion(Argon2Parameters.ARGON2_VERSION_13)
            .withSalt(kdf.salt)
            .withMemoryAsKB(kdf.m)
            .withIterations(kdf.t)
            .withParallelism(kdf.p)
            .build()
        val out = ByteArray(32)
        try {
            Argon2BytesGenerator().apply { init(params) }
                .generateBytes(Normalizer.normalize(password, Normalizer.Form.NFC).toByteArray(Charsets.UTF_8), out)
        } catch (e: OutOfMemoryError) {
            // The limit is the memory Android gives this app, not what other apps take.
            throw AppException("This phone doesn't give Cross Copy Paste enough memory to check the password.", cause = e)
        }
        return out
    }

    /**
     * A password's keys, as creating an account makes them: a new salt, the
     * sign-in key, and the content key wrapped with the new wrap key. [json]
     * is what the server keeps: {"kdf", "publicKey", "wrappedKey"}.
     */
    class NewKeys(val keys: Keys, val json: JSONObject)

    fun newKeys(password: String, contentKey: ByteArray): NewKeys {
        val kdf = Kdf.new()
        val keys = Keys(unlockKey(password, kdf))
        val json = JSONObject()
            .put("kdf", kdf.toJson())
            .put("publicKey", E2e.b64(keys.publicKey))
            .put("wrappedKey", E2e.b64(wrap(keys.wrapKey, contentKey)))
        return NewKeys(keys, json)
    }

    /** The keys that come from the unlock key. */
    class Keys(unlock: ByteArray) {
        private val signIn = Ed25519PrivateKeyParameters(hkdf(unlock, "ccopy v2 login"), 0)
        val wrapKey: ByteArray = hkdf(unlock, "ccopy v2 wrap")
        val publicKey: ByteArray get() = signIn.generatePublicKey().encoded

        /** Signs a challenge from /api/login/start, for one purpose ([Proof]): "login", "get-key", "delete-account"… */
        fun sign(purpose: String, challenge: String): ByteArray {
            val message = "ccopy v2 $purpose:$challenge".toByteArray(Charsets.UTF_8)
            return Ed25519Signer().run {
                init(true, signIn)
                update(message, 0, message.size)
                generateSignature()
            }
        }

        internal val seed: ByteArray get() = signIn.encoded
    }

    fun hkdf(unlock: ByteArray, info: String): ByteArray {
        val out = ByteArray(32)
        HKDFBytesGenerator(SHA256Digest()).apply { init(HKDFParameters(unlock, HKDF_SALT, info.toByteArray(Charsets.UTF_8))) }.generateBytes(out, 0, out.size)
        return out
    }

    /** The key a passkey's PRF output makes, which unwraps the content key. */
    fun passkeyWrapKey(prf: ByteArray): ByteArray = hkdf(prf, "ccopy v2 passkey")

    /** The content key that comes with the phone's token, opened with the setup code's secret. */
    fun setupKey(secret: ByteArray, wrapped: ByteArray): ByteArray = try {
        unwrap(hkdf(secret, "ccopy v2 setup"), wrapped)
    } catch (e: AppException) {
        throw AppException("The setup code didn't open the key to your clips. Add this phone again in the web UI.", cause = e)
    }

    fun newContentKey(): ByteArray = ByteArray(E2e.KEY_BYTES).also(random::nextBytes)

    /** IV (12 random bytes) ‖ AES-256-GCM(wrap key, content key), "ccopy v2 wrap" as additional data. */
    fun wrap(wrapKey: ByteArray, contentKey: ByteArray, iv: ByteArray = ByteArray(12).also(random::nextBytes)): ByteArray {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, SecretKeySpec(wrapKey, "AES"), GCMParameterSpec(128, iv))
        cipher.updateAAD(WRAP_AAD)
        return iv + cipher.doFinal(contentKey)
    }

    /** The same with a key that can't be read out ([PasskeyKey]), which makes its own IV. */
    fun wrap(wrapKey: SecretKey, contentKey: ByteArray): ByteArray {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, wrapKey)
        cipher.updateAAD(WRAP_AAD)
        return cipher.iv + cipher.doFinal(contentKey)
    }

    fun unwrap(wrapKey: ByteArray, wrapped: ByteArray): ByteArray = unwrap(SecretKeySpec(wrapKey, "AES"), wrapped)

    fun unwrap(wrapKey: SecretKey, wrapped: ByteArray): ByteArray {
        if (wrapped.size != 12 + E2e.KEY_BYTES + 16) throw AppException("The server's wrapped key isn't one.")
        return try {
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, wrapKey, GCMParameterSpec(128, wrapped, 0, 12))
            cipher.updateAAD(WRAP_AAD)
            cipher.doFinal(wrapped, 12, wrapped.size - 12)
        } catch (e: GeneralSecurityException) {
            throw AppException("Your password didn't open the key to your clips. If you just reset it, try again.", cause = e)
        }
    }
}

/** A new password's rules, as on the web: at least 10 characters, an uppercase letter, a lowercase letter and a number. */
object PasswordRules {
    data class Check(val length: Boolean, val upper: Boolean, val lower: Boolean, val digit: Boolean) {
        val met: Int get() = listOf(length, upper, lower, digit).count { it }
        val ok: Boolean get() = met == 4
    }

    fun check(password: String): Check = Check(
        length = password.codePointCount(0, password.length) >= 10,
        upper = password.codePoints().anyMatch(Character::isUpperCase),
        lower = password.codePoints().anyMatch(Character::isLowerCase),
        digit = password.codePoints().anyMatch(Character::isDigit),
    )
}

/**
 * How much text a plan's clip size holds, in words people understand rather
 * than bytes: "about 2,500 words". Round figures, rounded down, as the
 * Cloud's website says it.
 */
object Words {
    fun clipWords(bytes: Long): String = "about %,d words".format(roundDown(bytes / 6.0))

    /** And in pages: "a whole novel", "around 5 pages". */
    fun pages(bytes: Long): String {
        val pages = roundDown(roundDown(bytes / 6.0) / 500.0)
        return when {
            pages >= 600 -> "several novels"
            pages >= 250 -> "a whole novel"
            pages == 1L -> "around 1 page"
            pages > 1 -> "around %,d pages".format(pages)
            else -> "a few paragraphs"
        }
    }

    private fun roundDown(n: Double): Long {
        if (n < 1) return 0
        var mag = 1L
        while (mag * 10 <= n) mag *= 10
        var best = 0L
        for (f in doubleArrayOf(1.0, 1.5, 2.0, 2.5, 3.0, 4.0, 5.0, 6.0, 7.5, 8.0)) {
            val v = (f * mag).toLong()
            if (v <= n && v > best) best = v
        }
        return best
    }
}

/** What a plan gives. */
data class Limits(val clipBytes: Long, val devices: Int)

/** A device on the account, for the "Room for 3 devices" sheet. */
data class AccountDevice(val name: String, val app: String?, val lastSeen: String?)

/** Signing in on a full plan: which plan, how many devices it allows, and which fill it. */
class PlanFullException(val plan: String, val limit: Int, val devices: List<AccountDevice>) :
    AppException("Every place on your plan is taken.")

/** Creating an account failed at a step the person goes back to: the code was wrong, or the address has an account. */
class SignUpException(val step: Int, message: String) : AppException(message) {
    companion object {
        const val EMAIL = 1
        const val CODE = 2
    }
}

/** This phone, signed in to the Cloud as a device: its own token and the content key. */
data class CloudSession(val name: String, val token: String, val contentKey: ByteArray)

/** How signing in with a passkey ended. */
sealed class PasskeySignIn {
    /** Signed in and unlocked. */
    class Done(val session: CloudSession, val email: String) : PasskeySignIn()

    /**
     * This phone is a device now, but the passkey can't unlock the clips (it
     * has no PRF): the password does, only the first time ([PasskeyKey]). The
     * passkey's answer doesn't have the key the password wraps, which would
     * let whoever can use the passkey guess the password offline: this phone
     * proves the password first ([CloudApi.passwordKey]).
     */
    class Unlock(
        val email: String,
        val token: String,
        val credentialId: String,
        internal val name: String,
    ) : PasskeySignIn() {
        fun unlock(password: String, api: CloudApi = CloudApi()): CloudSession = CloudSession(name, token, api.passwordKey(email, password, token))

        /** Signs out again, freeing this phone's place. */
        fun signOut(api: CloudApi = CloudApi()) = api.signOut(token)
    }
}

/**
 * This phone, as it signs in: its name, and which phone it is ([phoneId]), so
 * that it takes its old place if its app was deleted and installed again.
 */
class NewDevice(val name: String, private val install: ByteArray? = null) {
    fun json(): JSONObject = JSONObject().put("name", name).apply { if (install != null) put("install", E2e.b64(install)) }
}

/**
 * Cross Copy Paste Cloud's account API, before this phone has a token:
 * signing in and creating an account. Afterwards it's a device like any
 * other ([ServerClient]). Its requests say this app's version as every
 * other one does ([ServerClient.APP]), so an app too old for the Cloud is
 * told so before it signs in.
 */
class CloudApi(private val http: ServerClient = ServerClient(CLOUD_URL)) {
    /** What the plans give, for the welcome screen; null when the Cloud can't be reached. */
    fun plans(): Pair<Limits, Limits>? = runCatching {
        val o = http.request("GET", "/api/status").json()
        limits(o.getJSONObject("free")) to limits(o.getJSONObject("premium"))
    }.getOrNull()

    /** Signs this phone in as [device]. */
    fun signIn(email: String, password: String, device: NewDevice): CloudSession {
        val (keys, body) = signed(email, password, "login")
        return session(http.request("POST", "/api/login", body.put("device", device.json()).toString()), keys)
    }

    /**
     * The content key, after a passkey that can't unlock ([PasskeySignIn.Unlock]):
     * proves [password] as when signing in, and the server gives this phone
     * (with [token], its own) the key the password wraps.
     */
    fun passwordKey(email: String, password: String, token: String): ByteArray {
        val (keys, body) = signed(email, password, "get-key")
        val r = http.request("POST", "/device/key", body.toString(), bearer = token)
        if (r.code == 401) throw AppException("That isn’t your password.")
        return CloudKeys.unwrap(keys.wrapKey, E2e.unb64(r.ok().json().getString("wrappedKey")))
    }

    /** Step 1 of signing in with a passkey: what to ask Android's passkey window for. */
    fun passkeyRequest(): String =
        PasskeyAnswer.request(http.request("POST", "/api/passkey/login/start", "{}").ok().json().getJSONObject("publicKey"))

    /**
     * Step 2: sends the passkey's answer (never its PRF output), which signs
     * this phone in as a new device. With PRF the passkey unlocks the content
     * key here; without, the key this phone kept does ([phone] is what it
     * called itself then, [unwrap] opens it), and the first time the password.
     */
    fun passkeySignIn(answer: PasskeyAnswer, device: NewDevice, phone: String?, unwrap: (ByteArray) -> ByteArray): PasskeySignIn {
        val body = JSONObject().put("credential", answer.credential).put("device", device.json())
        if (phone != null) body.put("browser", phone)
        val r = http.request("POST", "/api/passkey/login", body.toString())
        return passkeySession(if (r.code == 403) throw planFull(r.json()) else r.ok().json(), answer, unwrap)
    }

    /**
     * Step 1 of creating an account: the server emails a code (or says the
     * address has an account). Returns the attempt the code is tied to, which
     * finishing sends. Asking for a new code sends the [attempt] there is, and
     * the new code joins it, so an email that arrives late still works; the
     * one the server answers is the one to keep.
     */
    fun startSignUp(email: String, attempt: String? = null): String {
        val body = JSONObject().put("email", email)
        if (!attempt.isNullOrEmpty()) body.put("attempt", attempt)
        val got = http.request("POST", "/api/signup", body.toString()).ok().json().optString("attempt")
        if (got.isEmpty()) throw AppException("The server's answer wasn't what this app expects.")
        return got
    }

    /**
     * Step 3: makes the account's salt and content key here, and its keys from
     * [password], and creates the account with the emailed [code]. This phone
     * becomes its first device.
     */
    fun finishSignUp(email: String, attempt: String, code: String, password: String, device: NewDevice): CloudSession {
        val made = CloudKeys.newKeys(password, CloudKeys.newContentKey())
        val body = JSONObject(made.json.toString())
            .put("email", email)
            .put("attempt", attempt)
            .put("code", code)
            .put("device", device.json())
        return session(http.request("POST", "/api/signup/finish", body.toString()), made.keys, signUp = true)
    }

    /**
     * Removes the device that [token] is, freeing its place: a passkey sign-in
     * left before the password unlocked it. Signed out already (401) or gone
     * (404) is as good: there's no place left to free.
     */
    fun signOut(token: String) {
        val r = http.request("DELETE", "/device", bearer = token)
        if (r.code != 401 && r.code != 404) r.ok()
    }

    /**
     * A fresh signature from [password] for [purpose]: "change-password",
     * "change-email", "add-passkey" or "delete-account" ([CloudAccount]).
     */
    fun proof(email: String, password: String, purpose: String): Proof = Proof.signed(signed(email, password, purpose).second)

    /** The keys [password] makes, and a fresh challenge they signed for [purpose] ({"challenge", "signature"}). */
    private fun signed(email: String, password: String, purpose: String): Pair<CloudKeys.Keys, JSONObject> {
        val start = http.request("POST", "/api/login/start", JSONObject().put("email", email).toString()).ok().json()
        val keys = CloudKeys.Keys(CloudKeys.unlockKey(password, CloudKeys.Kdf.parse(start.getJSONObject("kdf"))))
        val challenge = start.getString("challenge")
        return keys to JSONObject().put("challenge", challenge).put("signature", E2e.b64(keys.sign(purpose, challenge)))
    }

    private fun session(r: ServerClient.Response, keys: CloudKeys.Keys, signUp: Boolean = false): CloudSession {
        when (r.code) {
            201 -> {}
            400 -> if (signUp) throw SignUpException(SignUpException.CODE, "That code isn’t right, or it expired. Check the email, or ask for a new one.") else r.ok()
            409 -> if (signUp) throw SignUpException(SignUpException.EMAIL, "This address already has an account. Sign in instead.") else r.ok()
            401 -> throw AppException("Wrong email or password.")
            403 -> throw planFull(r.json())
            else -> r.ok()
        }
        val o = r.json()
        val token = o.optString("token")
        if (token.isEmpty()) throw AppException("The server's answer wasn't what this app expects.")
        return CloudSession(o.optString("name"), token, CloudKeys.unwrap(keys.wrapKey, E2e.unb64(o.getString("wrappedKey"))))
    }

    companion object {
        const val CLOUD_URL = "https://crosscopypaste.com"

        /** The server's answer to a passkey, unlocked with its PRF output or the key this phone kept, if it can be. */
        fun passkeySession(o: JSONObject, answer: PasskeyAnswer, unwrap: (ByteArray) -> ByteArray): PasskeySignIn {
            val token = o.optString("token")
            if (token.isEmpty()) throw AppException("The server's answer wasn't what this app expects.")
            val name = o.optString("name")
            val email = o.optString("email")
            fun open(field: String, unwrap: (ByteArray) -> ByteArray): ByteArray? =
                o.optString(field).takeIf { it.isNotEmpty() }?.let { runCatching { unwrap(E2e.unb64(it)) }.getOrNull() }
            val key = answer.prf?.let { prf -> open("passkeyWrappedKey") { CloudKeys.unwrap(CloudKeys.passkeyWrapKey(prf), it) } }
                ?: open("browserWrappedKey", unwrap)
            if (key != null) return PasskeySignIn.Done(CloudSession(name, token, key), email)
            return PasskeySignIn.Unlock(email, token, answer.credentialId, name)
        }

        fun limits(o: JSONObject) = Limits(o.optLong("clipBytes"), o.optInt("devices"))

        fun planFull(o: JSONObject): AppException {
            val limit = o.optInt("limit")
            if (limit == 0) return AppException(o.optString("error").ifEmpty { "Every place on your plan is taken." })
            val list = o.optJSONArray("devices") ?: JSONArray()
            val devices = (0 until list.length()).map {
                val d = list.getJSONObject(it)
                AccountDevice(d.optString("name"), d.optString("app").ifEmpty { null }, d.optString("lastSeen").ifEmpty { null })
            }
            return PlanFullException(o.optString("plan"), limit, devices)
        }
    }
}
