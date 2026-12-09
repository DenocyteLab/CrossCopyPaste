package com.crosscopypaste

import org.json.JSONObject
import java.net.URLEncoder
import java.time.OffsetDateTime

/**
 * A fresh proof that it's the account's owner asking (docs/protocol.md,
 * Proofs): the password's signature over a new challenge, or the answer of
 * one of the account's passkeys. Each is good for one purpose only.
 */
class Proof private constructor(internal val fields: JSONObject, internal val passkey: Boolean) {
    companion object {
        /** {"challenge", "signature"}, from [CloudApi.proof]. */
        fun signed(o: JSONObject) = Proof(o, false)

        /** {"passkey": the answer}, without its PRF output ([PasskeyAnswer.parse] leaves that out). */
        fun passkey(answer: PasskeyAnswer) = Proof(JSONObject().put("passkey", answer.credential), true)
    }
}

/** The proof didn't prove it: a wrong password, or a passkey the server refused (both 403). Shown where it was asked for. */
class ProofException(message: String) : AppException(message)

/** A new address waiting for its link to be opened, until [expires] (ms). */
data class EmailChange(val email: String, val expires: Long)

/** One of the account's passkeys. [unlocks]: it has PRF, so it opens the clips by itself. Times are ms. */
data class AccountPasskey(val id: String, val name: String, val credentialId: String, val unlocks: Boolean, val created: Long, val lastUsed: Long?)

/** The account's passkeys, and the server's time, for "Used today". */
data class PasskeyList(val passkeys: List<AccountPasskey>, val now: Long)

/**
 * The Cloud account's Account page, from this phone: the same calls as the
 * web's, with the device token (docs/protocol.md, Accounts, "From an app").
 * What changes the password, the address or the passkeys, or deletes the
 * account, takes a fresh [Proof]. Plain JVM code, so it's tested against a
 * stand-in server.
 */
class CloudAccount(
    private val device: ServerClient,
    private val contentKey: ByteArray,
    private val email: String,
    private val api: CloudApi = CloudApi(),
) {
    /** Everything the page shows about the account ([AccountInfo]); null from a server that isn't the Cloud. */
    fun details(): AccountInfo? = device.device().account

    fun passkeys(): PasskeyList = parsePasskeys(device.request("GET", "/device/passkeys").ok().json())

    /** The password's proof for [purpose], with a fresh challenge. */
    fun signed(password: String, purpose: String): Proof = api.proof(email, password, purpose)

    /** What to ask Android's passkey window for, to confirm [purpose] with one of the account's passkeys. */
    fun confirmRequest(purpose: String): String =
        device.request("POST", "/device/passkey/confirm/start", JSONObject().put("purpose", purpose).toString())
            .ok().json().getJSONObject("publicKey").toString()

    /**
     * Makes [next]'s keys exactly as creating an account does, with the same
     * content key wrapped again, then sends them with the [proof] (made after,
     * so its challenge is fresh). Every device stays signed in.
     */
    fun changePassword(next: String, proof: () -> Proof) {
        val keys = CloudKeys.newKeys(next, contentKey)
        val p = proof()
        send("POST", "/device/account/password", merged(p.fields, keys.json), p, "That isn’t your current password.")
    }

    /** Sends a link to [to]; the address changes when it's opened. */
    fun changeEmail(proof: Proof, to: String): EmailChange =
        waiting(send("POST", "/device/account/email", merged(proof.fields, JSONObject().put("email", to)), proof).json())

    /** A new link for the waiting change: the old one stops working. */
    fun resendEmailChange(): EmailChange = waiting(device.request("POST", "/device/account/email/again", "{}").ok().json())

    fun cancelEmailChange() {
        device.request("DELETE", "/device/account/email").ok()
    }

    /** Step 1 of adding a passkey: its creation options, for [NewPasskey.request]. */
    fun addPasskeyStart(proof: Proof): JSONObject = send("POST", "/device/passkeys/start", proof.fields, proof).json().getJSONObject("publicKey")

    /**
     * Step 2: the new passkey. With its PRF output ([prf]) it unlocks too, so
     * the content key goes with it, wrapped with the passkey's wrap key.
     */
    fun addPasskey(made: NewPasskey, prf: ByteArray?): AccountPasskey {
        val body = JSONObject().put("credential", made.credential)
        if (prf != null) body.put("wrappedKey", E2e.b64(CloudKeys.wrap(CloudKeys.passkeyWrapKey(prf), contentKey)))
        return passkey(device.request("POST", "/device/passkeys", body.toString()).ok().json().getJSONObject("passkey"))
    }

    fun removePasskey(id: String) {
        device.request("DELETE", "/device/passkeys/" + URLEncoder.encode(id, "UTF-8").replace("+", "%20")).ok()
    }

    /** Deletes the account, with its devices and passkeys. */
    fun deleteAccount(proof: Proof) {
        send("DELETE", "/device/account", proof.fields, proof)
    }

    /** Sends a [proof] with the rest of [body]; [wrong] is what a wrong password is called. */
    private fun send(method: String, path: String, body: JSONObject, proof: Proof, wrong: String = WRONG_PASSWORD): ServerClient.Response {
        val r = device.request(method, path, body.toString())
        refused(r.code, r.body, proof.passkey, wrong)?.let { throw it }
        return r.ok()
    }

    companion object {
        const val WRONG_PASSWORD = "That isn’t your password."

        /**
         * Whether an answer to a proof says it didn't prove it: a 403 (a
         * suspended account's 403 says so instead). After the password it was
         * the wrong one ([wrong]); after a passkey, the server says why in its
         * own words. A 401 is never this: it means this phone was signed out.
         */
        internal fun refused(code: Int, body: ByteArray, passkey: Boolean, wrong: String = WRONG_PASSWORD): ProofException? {
            if (code != 403) return null
            val o = runCatching { JSONObject(String(body, Charsets.UTF_8)) }.getOrNull()
            if (o?.optBoolean("suspended") == true) return null
            if (!passkey) return ProofException(wrong)
            val error = o?.optString("error").orEmpty()
            return ProofException(if (error.isEmpty()) "The passkey didn’t work. Try again." else sentence(error))
        }

        fun parsePasskeys(o: JSONObject): PasskeyList {
            val list = o.optJSONArray("passkeys")
            val passkeys = (0 until (list?.length() ?: 0)).mapNotNull { list!!.optJSONObject(it)?.let(::passkey) }
            return PasskeyList(passkeys, parseTime(o.optString("now")) ?: System.currentTimeMillis())
        }

        private fun passkey(o: JSONObject) = AccountPasskey(
            id = o.optString("id"),
            name = o.optString("name").ifEmpty { "Passkey" },
            credentialId = o.optString("credentialId"),
            unlocks = o.optBoolean("unlocks"),
            created = parseTime(o.optString("created")) ?: 0,
            lastUsed = parseTime(o.optString("lastUsed")),
        )

        /** The answer's {"emailChange"}. */
        private fun waiting(o: JSONObject): EmailChange =
            o.optJSONObject("emailChange")?.let { emailChange(it) } ?: throw AppException("The server's answer wasn't what this app expects.")

        private fun merged(a: JSONObject, b: JSONObject): JSONObject = JSONObject(a.toString()).apply { b.keys().forEach { put(it, b.get(it)) } }

        /** "that address can't…" → "That address can't…." as the server's other errors read in the app. */
        private fun sentence(s: String) = s.trim().replaceFirstChar { it.uppercase() }.let { if (it.endsWith('.')) it else "$it." }
    }
}

/** {"email", "expires"} as GET /device and the email routes say it; null without an address. */
internal fun emailChange(o: JSONObject): EmailChange? =
    o.optString("email").takeIf { it.isNotEmpty() }?.let { EmailChange(it, parseTime(o.optString("expires")) ?: 0) }

/** An RFC 3339 time, as the server writes them, in ms; null if it isn't one. */
internal fun parseTime(s: String?): Long? =
    s?.takeIf { it.isNotEmpty() }?.let { runCatching { OffsetDateTime.parse(it).toInstant().toEpochMilli() }.getOrNull() }
