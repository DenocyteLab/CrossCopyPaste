package com.crosscopypaste

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

/**
 * The Account page's requests (docs/protocol.md, Accounts, "From an app"):
 * their bodies, as a stand-in server ([FakeServer]) gets them, and what the
 * app makes of the answers.
 */
class AccountRequestsTest {
    private fun hex(s: String) = s.chunked(2).map { it.toInt(16).toByte() }.toByteArray()

    // The protocol's test vectors, as in CloudTest.
    private val kdf = CloudKeys.Kdf(hex("101112131415161718191a1b1c1d1e1f"), 65536, 3, 4)
    private val keys = CloudKeys.Keys(hex("0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0"))
    private val password = "correct horse battery stäple"
    private val content = E2e.unb64("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
    private val prf = hex("404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f")

    private fun json(vararg pairs: Pair<String, Any>) = JSONObject().apply { for ((k, v) in pairs) put(k, v) }

    private fun ms(t: String) = Instant.parse(t).toEpochMilli()

    /** This phone's account calls, as device "tok", against [server]. */
    private fun account(server: FakeServer) = CloudAccount(server.client("tok"), content, "ana@example.com", CloudApi(server.client()))

    /** A passkey's answer, as Android gives it (PasskeyAnswer.parse leaves its PRF output out). */
    private val answer = PasskeyAnswer(json("id" to "AQID", "rawId" to "AQID", "type" to "public-key", "response" to json("signature" to "cw")), null)

    /** The password's signature, as the server checks it: over "ccopy v2 <purpose>:<challenge>". */
    private fun signedFor(body: JSONObject, purpose: String) =
        body.optString("signature") == E2e.b64(keys.sign(purpose, body.optString("challenge")))

    @Test
    fun getDevice_givesThePageEverything() {
        FakeServer { r ->
            when (r.path) {
                "/device" -> 200 to json(
                    "id" to "dev1", "name" to "Pixel 9", "plan" to "free",
                    "limits" to json("clipBytes" to 16384, "devices" to 3),
                    "email" to "ana@example.com", "deviceCount" to 2,
                    "premium" to json("clipBytes" to 1048576, "devices" to 24), "price" to "$4.99",
                    "passkeys" to true,
                    "passwordChanged" to "2026-12-01T10:00:00Z",
                    "emailChange" to json("email" to "ana.new@example.com", "expires" to "2026-12-10T10:00:00.123456789Z"),
                    "emailChangeAfter" to "2027-01-09T11:00:00+01:00",
                )
                "/device/passkeys" -> 200 to json(
                    "passkeys" to JSONArray()
                        .put(json("id" to "pk1", "name" to "iCloud Keychain", "credentialId" to "AQID", "unlocks" to true, "created" to "2026-12-01T09:00:00Z", "lastUsed" to "2026-12-09T08:00:00Z"))
                        .put(json("id" to "pk2", "name" to "Bitwarden", "credentialId" to "BAUG", "unlocks" to false, "created" to "2026-12-09T09:00:00Z")),
                    "rpId" to "crosscopypaste.com", "userId" to "YWNjdA", "now" to "2026-12-09T12:00:00Z",
                )
                else -> 404 to json()
            }
        }.use { server ->
            val a = account(server).details()!!
            assertEquals(AccountInfo("ana@example.com", "free", Limits(16384, 3), 2, Limits(1048576, 24), true, ms("2026-12-01T10:00:00Z"), EmailChange("ana.new@example.com", ms("2026-12-10T10:00:00.123Z")), ms("2027-01-09T10:00:00Z")), a)

            val list = account(server).passkeys()
            assertEquals(ms("2026-12-09T12:00:00Z"), list.now)
            assertEquals(
                listOf(
                    AccountPasskey("pk1", "iCloud Keychain", "AQID", true, ms("2026-12-01T09:00:00Z"), ms("2026-12-09T08:00:00Z")),
                    AccountPasskey("pk2", "Bitwarden", "BAUG", false, ms("2026-12-09T09:00:00Z"), null),
                ),
                list.passkeys,
            )
            assertEquals(listOf("tok"), server.requests.map { it.bearer }.distinct())
        }
        // Nothing waiting, never changed, passkeys off: the page leaves those out.
        FakeServer { 200 to json("id" to "dev1", "name" to "Pixel 9", "email" to "ana@example.com", "plan" to "premium", "limits" to json("devices" to 24)) }.use { server ->
            val a = account(server).details()!!
            assertEquals(listOf(false, null, null, null), listOf(a.passkeys, a.passwordChanged, a.emailChange, a.emailChangeAfter))
        }
        // A server of your own has no account.
        FakeServer { 200 to json("id" to "dev1", "name" to "Pixel 9", "via" to "local") }.use { server ->
            assertNull(account(server).details())
        }
    }

    @Test
    fun changingThePassword_sendsNewKeysAndAFreshProof() {
        var challenges = 0
        var suspended = false
        FakeServer { r ->
            when (r.path) {
                "/api/login/start" -> 200 to json("challenge" to "challenge-${++challenges}", "kdf" to kdf.toJson())
                "/device/account/password" -> when {
                    suspended -> 403 to json("error" to "this account is suspended", "suspended" to true)
                    r.body!!.has("passkey") || signedFor(r.body, "change-password") -> 204 to ""
                    else -> 403 to json("error" to "wrong password")
                }
                else -> 404 to json()
            }
        }.use { server ->
            account(server).changePassword("Correct horse 8") { account(server).signed(password, "change-password") }
            assertEquals(listOf("/api/login/start", "/device/account/password"), server.requests.map { it.path })
            assertEquals("ana@example.com", server.requests[0].body!!.getString("email"))
            val sent = server.requests[1]
            assertEquals("POST", sent.method)
            assertEquals("tok", sent.bearer)
            assertEquals(setOf("challenge", "signature", "kdf", "publicKey", "wrappedKey"), sent.body!!.keys().asSequence().toSet())
            assertEquals("challenge-1", sent.body.getString("challenge"))
            // Made exactly as creating an account makes them: a new salt, and the same content key.
            val newKdf = CloudKeys.Kdf.parse(sent.body.getJSONObject("kdf"))
            assertNotEquals(kdf, newKdf)
            val newKeys = CloudKeys.Keys(CloudKeys.unlockKey("Correct horse 8", newKdf))
            assertEquals(E2e.b64(newKeys.publicKey), sent.body.getString("publicKey"))
            assertArrayEquals(content, CloudKeys.unwrap(newKeys.wrapKey, E2e.unb64(sent.body.getString("wrappedKey"))))

            // With a passkey instead of the current password.
            account(server).changePassword("Correct horse 9") { Proof.passkey(answer) }
            val byPasskey = server.requests.last().body!!
            assertEquals(answer.credential.toString(), byPasskey.getJSONObject("passkey").toString())
            assertFalse(byPasskey.has("challenge"))

            // A wrong current password is said as such, not as signed out.
            val wrong = assertThrows(ProofException::class.java) {
                account(server).changePassword("Correct horse 8") { account(server).signed("Wrong password 1", "change-password") }
            }
            assertEquals("That isn’t your current password.", wrong.message)
            // A suspended account's 403 isn't a wrong password.
            suspended = true
            val e = assertThrows(AppException::class.java) { account(server).changePassword("Correct horse 8") { Proof.passkey(answer) } }
            assertFalse(e is ProofException)
            assertEquals("This account is suspended.", e.message)
        }
    }

    @Test
    fun changingTheEmail_sendsTheProofAndTheAddress() {
        var answer409 = false
        FakeServer { r ->
            when {
                r.path == "/api/login/start" -> 200 to json("challenge" to "challenge", "kdf" to kdf.toJson())
                r.path == "/device/account/email" && r.method == "POST" -> when {
                    answer409 -> 409 to json("error" to "you can change your email once a month: next on 9 January 2027", "after" to "2027-01-09T10:00:00Z")
                    r.body!!.getString("email") == "ana.new@exmaple.com" -> 400 to json("error" to "that address can't receive email: check it for a typo")
                    r.body.has("passkey") && r.body.getJSONObject("passkey").getString("id") == "gone" ->
                        403 to json("error" to "that passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password")
                    r.body.has("passkey") || signedFor(r.body, "change-email") ->
                        202 to json("emailChange" to json("email" to r.body.getString("email"), "expires" to "2026-12-10T10:00:00Z"))
                    else -> 403 to json("error" to "wrong password")
                }
                r.path == "/device/account/email/again" -> 202 to json("emailChange" to json("email" to "ana.new@example.com", "expires" to "2026-12-11T10:00:00Z"))
                r.path == "/device/account/email" && r.method == "DELETE" -> 204 to ""
                else -> 404 to json()
            }
        }.use { server ->
            val a = account(server)
            assertEquals(EmailChange("ana.new@example.com", ms("2026-12-10T10:00:00Z")), a.changeEmail(a.signed(password, "change-email"), "ana.new@example.com"))
            val sent = server.requests.last()
            assertEquals(setOf("challenge", "signature", "email"), sent.body!!.keys().asSequence().toSet())
            assertEquals("tok", sent.bearer)

            a.changeEmail(Proof.passkey(answer), "ana.new@example.com")
            assertEquals(setOf("passkey", "email"), server.requests.last().body!!.keys().asSequence().toSet())

            // The server's 400, as a sentence on the page.
            val typo = assertThrows(AppException::class.java) { a.changeEmail(Proof.passkey(answer), "ana.new@exmaple.com") }
            assertFalse(typo is ProofException)
            assertEquals("That address can't receive email: check it for a typo.", typo.message)
            // Once a month.
            answer409 = true
            assertEquals("You can change your email once a month: next on 9 January 2027.", assertThrows(AppException::class.java) { a.changeEmail(Proof.passkey(answer), "ana.new@example.com") }.message)
            answer409 = false
            // A wrong password, and a passkey the Cloud doesn't know: said in Confirm it's you, not as signed out.
            assertEquals("That isn’t your password.", assertThrows(ProofException::class.java) { a.changeEmail(a.signed("Wrong password 1", "change-email"), "ana.new@example.com") }.message)
            val gone = PasskeyAnswer(json("id" to "gone", "rawId" to "gone", "type" to "public-key", "response" to json()), null)
            assertEquals(
                "That passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password.",
                assertThrows(ProofException::class.java) { a.changeEmail(Proof.passkey(gone), "ana.new@example.com") }.message,
            )

            // Send again, and Cancel the change.
            assertEquals(EmailChange("ana.new@example.com", ms("2026-12-11T10:00:00Z")), a.resendEmailChange())
            assertEquals("POST" to "/device/account/email/again", server.requests.last().let { it.method to it.path })
            a.cancelEmailChange()
            assertEquals("DELETE" to "/device/account/email", server.requests.last().let { it.method to it.path })
        }
    }

    /**
     * Which refusals are about the proof, said where it was asked for, and
     * which mean this phone was signed out (a 401, whatever the proof).
     */
    @Test
    fun aRefusedProof_isntTakenForSigningOut() {
        fun body(vararg pairs: Pair<String, Any>) = json(*pairs).toString().toByteArray()
        val wrong = body("error" to "wrong password")
        assertEquals("That isn’t your password.", CloudAccount.refused(403, wrong, passkey = false)!!.message)
        assertEquals("That isn’t your current password.", CloudAccount.refused(403, wrong, passkey = false, "That isn’t your current password.")!!.message)
        assertNull(CloudAccount.refused(403, body("error" to "this account is suspended", "suspended" to true), passkey = false))
        assertNull(CloudAccount.refused(403, body("error" to "this account is suspended", "suspended" to true), passkey = true))
        // A passkey the server refuses: its own words, not "wrong password".
        val gone = body("error" to "that passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password")
        assertEquals(
            "That passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password.",
            CloudAccount.refused(403, gone, passkey = true)!!.message,
        )
        assertEquals("The passkey didn’t work. Try again.", CloudAccount.refused(403, ByteArray(0), passkey = true)!!.message)
        // Signed out: a 401, after a passkey too.
        assertNull(CloudAccount.refused(401, gone, passkey = true))
        assertNull(CloudAccount.refused(401, wrong, passkey = false))
        FakeServer { 401 to json("error" to "this device isn't set up, or was revoked: add it again in the web UI") }.use { server ->
            val e = assertThrows(AppException::class.java) { account(server).changeEmail(Proof.passkey(answer), "ana.new@example.com") }
            assertFalse(e is ProofException)
            assertEquals(AppException.Kind.REVOKED, e.kind)
        }
        for (code in listOf(200, 204, 400, 409, 429)) assertNull(CloudAccount.refused(code, wrong, passkey = true))
    }

    @Test
    fun addingAPasskey_wrapsTheContentKeyWithItsPrf() {
        val options = json(
            "rp" to json("id" to "crosscopypaste.com", "name" to "Cross Copy Paste"),
            "user" to json("id" to "YWNjdA", "name" to "ana@example.com", "displayName" to "ana@example.com"),
            "challenge" to "Y2hhbGxlbmdl",
            "pubKeyCredParams" to JSONArray().put(json("type" to "public-key", "alg" to -7)),
            "excludeCredentials" to JSONArray(),
        )
        FakeServer { r ->
            when (r.path) {
                "/device/passkey/confirm/start" -> 200 to json("publicKey" to json("challenge" to "Y29uZmlybQ", "rpId" to "crosscopypaste.com", "allowCredentials" to JSONArray()))
                "/device/passkeys/start" -> if (signedFor(r.body!!, "add-passkey")) 200 to json("publicKey" to options) else 403 to json("error" to "wrong password")
                "/device/passkeys" -> 201 to json("passkey" to json("id" to "pk3", "name" to "Google Password Manager", "credentialId" to "AQID", "unlocks" to r.body!!.has("wrappedKey"), "created" to "2026-12-09T12:00:00Z"))
                else -> 404 to json()
            }
        }.use { server ->
            val a = account(server)
            // Confirming with a passkey: the account's passkeys, for that purpose.
            assertEquals("Y29uZmlybQ", JSONObject(a.confirmRequest("add-passkey")).getString("challenge"))
            assertEquals(json("purpose" to "add-passkey").toString(), server.requests.last().body.toString())

            val signed = json("challenge" to "c", "signature" to E2e.b64(keys.sign("add-passkey", "c")))
            val got = a.addPasskeyStart(Proof.signed(signed))
            assertEquals(signed.toString(), server.requests.last().body.toString())
            val request = JSONObject(NewPasskey.request(got))
            assertEquals("Y2NvcHkgdjIgcGFzc2tleQ", request.getJSONObject("extensions").getJSONObject("prf").getJSONObject("eval").getString("first"))
            assertEquals(options.getJSONObject("user").toString(), request.getJSONObject("user").toString())

            // Made with PRF: the content key goes with it, wrapped with the passkey's key.
            val made = NewPasskey(json("id" to "AQID", "rawId" to "AQID", "type" to "public-key", "response" to json("attestationObject" to "YQ"), "clientExtensionResults" to json()), prf, true)
            val added = a.addPasskey(made, prf)
            assertEquals(AccountPasskey("pk3", "Google Password Manager", "AQID", true, ms("2026-12-09T12:00:00Z"), null), added)
            val sent = server.requests.last().body!!
            assertEquals(setOf("credential", "wrappedKey"), sent.keys().asSequence().toSet())
            assertEquals("{}", sent.getJSONObject("credential").getJSONObject("clientExtensionResults").toString())
            assertFalse(sent.toString().contains(E2e.b64(prf)))
            assertArrayEquals(content, CloudKeys.unwrap(CloudKeys.passkeyWrapKey(prf), E2e.unb64(sent.getString("wrappedKey"))))

            // Without PRF: it signs in, and the password unlocks.
            assertFalse(a.addPasskey(made, null).unlocks)
            assertFalse(server.requests.last().body!!.has("wrappedKey"))

            assertThrows(ProofException::class.java) { a.addPasskeyStart(Proof.signed(json("challenge" to "c", "signature" to "AAAA"))) }
        }
    }

    @Test
    fun removingAPasskey_andDeletingTheAccount() {
        FakeServer { r ->
            when {
                r.path == "/api/login/start" -> 200 to json("challenge" to "challenge", "kdf" to kdf.toJson())
                r.path.startsWith("/device/passkeys/") && r.method == "DELETE" -> 204 to ""
                r.path == "/device/account" && r.method == "DELETE" ->
                    if (r.body!!.has("passkey") || signedFor(r.body, "delete-account")) 204 to "" else 403 to json("error" to "wrong password")
                else -> 404 to json()
            }
        }.use { server ->
            val a = account(server)
            a.removePasskey("pk1")
            assertEquals("DELETE" to "/device/passkeys/pk1", server.requests.last().let { it.method to it.path })

            assertEquals("That isn’t your password.", assertThrows(ProofException::class.java) { a.deleteAccount(a.signed("Wrong password 1", "delete-account")) }.message)
            a.deleteAccount(a.signed(password, "delete-account"))
            val sent = server.requests.last()
            assertEquals("DELETE" to "/device/account", sent.method to sent.path)
            assertEquals(setOf("challenge", "signature"), sent.body!!.keys().asSequence().toSet())
            a.deleteAccount(Proof.passkey(answer))
            assertEquals(setOf("passkey"), server.requests.last().body!!.keys().asSequence().toSet())
        }
    }
}
