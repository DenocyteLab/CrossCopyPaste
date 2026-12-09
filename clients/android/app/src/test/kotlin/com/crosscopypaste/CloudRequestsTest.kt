package com.crosscopypaste

import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

/** What the app asks the server, and what it makes of the answers, against a stand-in ([FakeServer]). */
class CloudRequestsTest {
    private fun hex(s: String) = s.chunked(2).map { it.toInt(16).toByte() }.toByteArray()

    // The protocol's test vectors, as in CloudTest.
    private val kdf = CloudKeys.Kdf(hex("101112131415161718191a1b1c1d1e1f"), 65536, 3, 4)
    private val keys = CloudKeys.Keys(hex("0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0"))
    private val password = "correct horse battery stäple"
    private val passwordWrapped = "AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY"
    private val content = "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA"

    private fun json(vararg pairs: Pair<String, Any>) = JSONObject().apply { for ((k, v) in pairs) put(k, v) }

    /**
     * Signing in and creating an account say this app's version, as every
     * other request does: a server that needs a newer app says so before this
     * phone takes a place on the plan, not after.
     */
    @Test
    fun everyRequest_saysTheAppsVersion() {
        assertTrue(ServerClient.APP, Regex("android/[0-9]+\\.[0-9]+\\.[0-9]+").matches(ServerClient.APP))
        var tooOld = false
        FakeServer { r ->
            when {
                tooOld -> 426 to json("error" to "too old", "update" to true, "min" to "9.9.9")
                r.path == "/api/login/start" -> 200 to json("challenge" to "challenge", "kdf" to kdf.toJson())
                r.path == "/api/login" -> 401 to json("error" to "wrong email or password")
                r.path == "/api/passkey/login/start" -> 200 to json("publicKey" to json("challenge" to "AQID", "rpId" to "crosscopypaste.com"))
                r.path == "/api/signup" -> 200 to json("attempt" to "attempt-1")
                r.path == "/api/status" -> 200 to json("free" to json("clipBytes" to 16384, "devices" to 3), "premium" to json("clipBytes" to 1048576, "devices" to 24))
                r.path == "/device" && r.method == "DELETE" -> 204 to ""
                else -> 404 to json()
            }
        }.use { server ->
            // As CloudApi() makes it for the Cloud: no label given, so the app's own.
            val api = CloudApi(ServerClient(server.url, caBytes = server.ca))
            assertThrows(AppException::class.java) { api.signIn("ana@example.com", password, NewDevice("Pixel 9")) }
            api.passkeyRequest()
            api.startSignUp("ana@example.com")
            api.plans()
            api.proof("ana@example.com", password, "delete-account")
            PasskeySignIn.Unlock("ana@example.com", "tok", "AQID", "Pixel 9").signOut(api)
            assertEquals(
                listOf("/api/login/start", "/api/login", "/api/passkey/login/start", "/api/signup", "/api/status", "/api/login/start", "/device"),
                server.requests.map { it.path },
            )
            assertEquals(listOf(ServerClient.APP), server.requests.map { it.app }.distinct())

            // A server that finds it too old says so at the first step.
            tooOld = true
            val e = assertThrows(AppException::class.java) { api.signIn("ana@example.com", password, NewDevice("Pixel 9")) }
            assertEquals(AppException.Kind.TOO_OLD, e.kind)
            assertEquals(AppException.Kind.TOO_OLD, assertThrows(AppException::class.java) { api.startSignUp("ana@example.com") }.kind)
        }
    }

    @Test
    fun creatingAnAccount_sendsTheCodesAttempt() {
        var asked = 0
        FakeServer { r ->
            when (r.path) {
                // A new code joins the attempt sent with it; without one, a new attempt.
                "/api/signup" -> 200 to json("attempt" to (r.body!!.optString("attempt").ifEmpty { null } ?: "attempt-${++asked}"))
                // The account's content key comes back as sent, wrapped by the password.
                "/api/signup/finish" -> 201 to json("name" to "Pixel 9", "token" to "tok", "wrappedKey" to r.body!!.getString("wrappedKey"))
                else -> 404 to json()
            }
        }.use { server ->
            val api = CloudApi(server.client())
            val first = api.startSignUp("ana@example.com")
            assertEquals("attempt-1", first)
            assertFalse(server.requests[0].body!!.has("attempt"))
            // Asked again: the attempt goes with it, and what comes back is kept.
            val again = api.startSignUp("ana@example.com", first)
            assertEquals("attempt-1", server.requests[1].body!!.getString("attempt"))
            assertEquals("attempt-1", again)
            assertEquals("attempt-2", api.startSignUp("sam@example.com")) // another address: a first request
            val s = api.finishSignUp("ana@example.com", again, "482913", "Correct horse 7", NewDevice("Pixel 9"))
            assertEquals("tok", s.token)
            val finish = server.requests.last()
            assertEquals("/api/signup/finish", finish.path)
            assertEquals("attempt-1", finish.body!!.getString("attempt"))
            assertEquals("482913", finish.body.getString("code"))
            assertEquals("ana@example.com", server.requests[0].body!!.getString("email"))
        }
        // An answer without one isn't the server's.
        FakeServer { 200 to json() }.use { server ->
            assertThrows(AppException::class.java) { CloudApi(server.client()).startSignUp("ana@example.com") }
        }
    }

    @Test
    fun aPasskeyThatCantUnlock_provesThePasswordForTheKey() {
        // The passkey's answer has no password-wrapped key and no KDF any more.
        val answer = json("name" to "Galaxy S23", "token" to "tok", "email" to "ana@example.com", "id" to "dev1")
        val signedIn = CloudApi.passkeySession(answer, PasskeyAnswer(json("id" to "AQID"), null)) { throw AppException("no key here") }
        val u = signedIn as PasskeySignIn.Unlock

        var challenges = 0
        var busy = false
        FakeServer { r ->
            when (r.path) {
                "/api/login/start" -> 200 to json("challenge" to "challenge-${++challenges}", "kdf" to kdf.toJson())
                "/device/key" -> when {
                    busy -> 429 to json("error" to "too many tries")
                    r.bearer != "tok" -> 401 to json("error" to "not this device")
                    r.body!!.getString("signature") != E2e.b64(keys.sign("get-key", r.body.getString("challenge"))) -> 401 to json("error" to "wrong email or password")
                    else -> 200 to json("wrappedKey" to passwordWrapped)
                }
                else -> 404 to json()
            }
        }.use { server ->
            val api = CloudApi(server.client())
            val session = u.unlock(password, api)
            assertEquals(content, E2e.b64(session.contentKey))
            assertEquals(listOf("Galaxy S23", "tok"), listOf(session.name, session.token))
            assertEquals(listOf("/api/login/start", "/device/key"), server.requests.map { it.path })
            assertEquals("ana@example.com", server.requests[0].body!!.getString("email"))
            assertEquals(null, server.requests[0].bearer)
            assertEquals(setOf("challenge", "signature"), server.requests[1].body!!.keys().asSequence().toSet())
            assertEquals("challenge-1", server.requests[1].body!!.getString("challenge"))

            // A wrong password: what the unlock step always said.
            assertEquals("That isn’t your password.", assertThrows(AppException::class.java) { u.unlock("wrong", api) }.message)
            // Waiting after it, as everywhere.
            busy = true
            assertEquals("Too many tries. Wait a moment, then try again.", assertThrows(AppException::class.java) { u.unlock(password, api) }.message)
        }
    }

    @Test
    fun aClaim_isTheSameEachTime_andOnlyThisPhoneCanMakeIt() {
        val key = ByteArray(32) { it.toByte() }
        // HMAC-SHA256(key, "setup-token"), as the other apps make it.
        assertEquals("_Zf2Sp55_2ODQLwnYQuQhiEMJXb5onhiBpH08EaHyWk", E2e.b64(ServerClient.claimValue(key, "setup-token")))
        assertFalse(ServerClient.claimValue(key, "setup-token").contentEquals(ServerClient.claimValue(ByteArray(32) { 1 }, "setup-token")))
        assertFalse(ServerClient.claimValue(key, "setup-token").contentEquals(ServerClient.claimValue(key, "another-token")))

        var first: String? = null
        FakeServer { r ->
            val claim = r.body!!.getString("claim")
            if (first == null) first = claim
            if (claim != first) {
                409 to json("error" to "this setup code was already used by another app: if that wasn't you, remove that device and change your password or secret")
            } else {
                200 to json("id" to "dev1", "name" to "Pixel 9", "token" to "own-token", "wrappedKey" to passwordWrapped)
            }
        }.use { server ->
            val setup = server.client("setup-token")
            val install = ByteArray(32) { 9 }
            val claimed = setup.claim(key, install)
            assertEquals("own-token", claimed.token)
            assertArrayEquals(E2e.unb64(passwordWrapped), claimed.wrappedKey)
            // The answer got lost: the same claim again.
            setup.claim(key, install)
            assertEquals(listOf("_Zf2Sp55_2ODQLwnYQuQhiEMJXb5onhiBpH08EaHyWk"), server.requests.map { it.body!!.getString("claim") }.distinct())
            assertEquals(listOf("setup-token"), server.requests.map { it.bearer }.distinct())
            assertEquals(E2e.b64(install), server.requests[0].body!!.getString("install"))
            assertFalse(server.client("setup-token").let { it.claim(key); server.requests.last().body!!.has("install") })

            // Another phone with a copy of the code: the server's own words.
            val e = assertThrows(AppException::class.java) { setup.claim(ByteArray(32) { 1 }) }
            assertEquals("This setup code was already used by another app: if that wasn't you, remove that device and change your password or secret.", e.message)
        }
    }
}
