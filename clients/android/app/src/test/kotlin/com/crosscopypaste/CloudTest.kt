package com.crosscopypaste

import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import javax.crypto.KeyGenerator

/** The protocol's Cloud test vectors (docs/protocol.md), as every app checks them. */
class CloudTest {
    private fun hex(s: String) = s.chunked(2).map { it.toInt(16).toByte() }.toByteArray()

    private fun hexOf(b: ByteArray) = b.joinToString("") { "%02x".format(it) }

    private val kdf = CloudKeys.Kdf(hex("101112131415161718191a1b1c1d1e1f"), 65536, 3, 4)
    private val unlock = "0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0"

    @Test
    fun unlockKey_isArgon2idOfTheNfcPassword() {
        // "ä" typed as one character, or as "a" and a combining diaeresis.
        for (password in listOf("correct horse battery stäple", "correct horse battery stäple")) {
            assertEquals(password, unlock, hexOf(CloudKeys.unlockKey(password, kdf)))
        }
    }

    @Test
    fun keys_comeFromTheUnlockKey() {
        val keys = CloudKeys.Keys(hex(unlock))
        assertEquals("f2f0004abb5ef0a97d85c1438ecc3db4fb301023ab090ba10f0ebd940290dcd7", hexOf(keys.seed))
        assertEquals("3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY", E2e.b64(keys.publicKey))
        assertEquals(
            "qk3yyxih2QtS_dNLU_zXgM23V5s1ocpSGCjzkpgautOjI29pqKDr-6wUtyHjLjBmqOCPTk7v9Dhl4JRX8fqFBw",
            E2e.b64(keys.sign("login", "test-challenge")),
        )
        assertEquals("2cc0a8282b7cb7a9dbd0493900e80fcca8a7710b9042f68765348f7443a58cc4", hexOf(keys.wrapKey))
    }

    @Test
    fun theContentKey_unwrapsAndWrapsAgain() {
        val keys = CloudKeys.Keys(hex(unlock))
        val wrapped = E2e.unb64("AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY")
        val content = CloudKeys.unwrap(keys.wrapKey, wrapped)
        assertEquals("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", E2e.b64(content))
        assertArrayEquals(wrapped, CloudKeys.wrap(keys.wrapKey, content, wrapped.copyOf(12)))
        assertThrows(AppException::class.java) { CloudKeys.unwrap(ByteArray(32), wrapped) }
    }

    @Test
    fun theSelfHostedVector_unwrapsToo() {
        // The secret is the unlock key there; the same derivations follow.
        val keys = CloudKeys.Keys(hex("000102030405060708090a0b0c0d0e"))
        assertEquals("cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg", E2e.b64(keys.publicKey))
        val content = CloudKeys.unwrap(keys.wrapKey, E2e.unb64("AAECAwQFBgcICQoL4x1L8IdFce-Vt-YInNICE46gw3KzvCY_2Nn_4K49wqyUi66idaiicix9Wsv4qai0"))
        assertEquals("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", E2e.b64(content))
    }

    @Test
    fun aSetupCodesSecret_opensTheContentKey() {
        val secret = ByteArray(32) { (0x60 + it).toByte() }
        val wrapped = E2e.unb64("AAECAwQFBgcICQoLm554W_ilCxLpsgT8u_T6HJ9vw8a1p-3A6Is1qtdm9nxkvI-y-ts5ZZu3FRVtqVNy")
        assertEquals("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", E2e.b64(CloudKeys.setupKey(secret, wrapped)))
        val e = assertThrows(AppException::class.java) { CloudKeys.setupKey(ByteArray(32), wrapped) }
        assertTrue(e.message!!.contains("setup code"))
        assertThrows(AppException::class.java) { CloudKeys.setupKey(secret, ByteArray(0)) }
    }

    private val prf = hex("404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f")
    private val passkeyWrapped = "AAECAwQFBgcICQoLgTBHnuIyMAqqObX804zHxd9UYrmhBySz7wDKUHwKDkNROifiglfECAubR92mZRIg"

    /** A passkey's answer with that PRF output. */
    private fun answer(prf: ByteArray?) = PasskeyAnswer(JSONObject().put("id", "AQID"), prf)

    private val noKey: (ByteArray) -> ByteArray = { throw AppException("no key here") }

    /** The server's answer to a passkey: never the password's wrapped key, nor its KDF. */
    private fun signedIn(passkey: String?) = JSONObject()
        .put("name", "Galaxy S23").put("token", "tok").put("email", "ana@example.com")
        .apply { if (passkey != null) put("passkeyWrappedKey", passkey) }

    @Test
    fun aPasskeyWithPrf_unlocks() {
        assertEquals("b07aace778cb44012bb2a93c94b3f9cbb1bf732bde227af19841e03e8a029ad4", hexOf(CloudKeys.passkeyWrapKey(prf)))
        val s = CloudApi.passkeySession(signedIn(passkeyWrapped), answer(prf), noKey) as PasskeySignIn.Done
        assertEquals("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", E2e.b64(s.session.contentKey))
        assertEquals(listOf("Galaxy S23", "tok", "ana@example.com"), listOf(s.session.name, s.session.token, s.email))
    }

    /** And the password proves itself for the key (CloudRequestsTest). */
    @Test
    fun aPasskeyThatCannotUnlock_leavesItToThePassword() {
        // No PRF, no copy of the key for this passkey, or a PRF output that doesn't fit it.
        for ((wrapped, output) in listOf(passkeyWrapped to null, null to prf, passkeyWrapped to ByteArray(32))) {
            val s = CloudApi.passkeySession(signedIn(wrapped), answer(output), noKey) as PasskeySignIn.Unlock
            assertEquals(listOf("ana@example.com", "tok", "AQID", "Galaxy S23"), listOf(s.email, s.token, s.credentialId, s.name))
        }
        assertThrows(AppException::class.java) { CloudApi.passkeySession(JSONObject().put("email", "x"), answer(prf), noKey) }
    }

    @Test
    fun aPhoneThatKeptAKey_isNotAskedForThePasswordAgain() {
        // Like the Keystore's: it can't be read out, and makes its own IV.
        val key = KeyGenerator.getInstance("AES").apply { init(256) }.generateKey()
        val content = E2e.unb64("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
        val wrapped = CloudKeys.wrap(key, content)
        assertEquals(60, wrapped.size)
        val o = signedIn(null).put("browserWrappedKey", E2e.b64(wrapped))
        val s = CloudApi.passkeySession(o, answer(null)) { CloudKeys.unwrap(key, it) } as PasskeySignIn.Done
        assertEquals(E2e.b64(content), E2e.b64(s.session.contentKey))

        // The key is gone (the phone was reset), or another one's: the password, and which passkey to keep it for.
        val other = KeyGenerator.getInstance("AES").apply { init(256) }.generateKey()
        for (unwrap in listOf(noKey, { w: ByteArray -> CloudKeys.unwrap(other, w) })) {
            assertEquals("AQID", (CloudApi.passkeySession(o, answer(null), unwrap) as PasskeySignIn.Unlock).credentialId)
        }
    }

    @Test
    fun aPasskeyRequest_asksForPrf() {
        val options = JSONObject("""{"challenge":"abc","rpId":"crosscopypaste.com","timeout":120000,"userVerification":"required","allowCredentials":[]}""")
        val o = JSONObject(PasskeyAnswer.request(options))
        assertEquals("Y2NvcHkgdjIgcGFzc2tleQ", o.getJSONObject("extensions").getJSONObject("prf").getJSONObject("eval").getString("first"))
        for (k in listOf("challenge", "rpId", "userVerification")) assertEquals(options.getString(k), o.getString(k))
        assertFalse(options.has("extensions"))
    }

    @Test
    fun aPasskeyAnswer_neverTakesThePrfOutputToTheServer() {
        val json = """{"id":"AQID","rawId":"AQID","type":"public-key","authenticatorAttachment":"platform",
            "response":{"clientDataJSON":"Yw","authenticatorData":"YQ","signature":"cw","userHandle":"dQ"},
            "clientExtensionResults":{"prf":{"results":{"first":"${E2e.b64(prf)}"}}}}"""
        val a = PasskeyAnswer.parse(json)
        assertArrayEquals(prf, a.prf)
        assertFalse(a.credential.toString().contains(E2e.b64(prf)) || a.credential.has("clientExtensionResults"))
        assertEquals("dQ", a.credential.getJSONObject("response").getString("userHandle"))
        assertEquals("platform", a.credential.getString("authenticatorAttachment"))

        val bare = PasskeyAnswer.parse("""{"id":"AQID","type":"public-key","authenticatorAttachment":null,"response":{"clientDataJSON":"Yw","authenticatorData":"YQ","signature":"cw","userHandle":null}}""")
        assertEquals(null, bare.prf)
        assertEquals("AQID", bare.credential.getString("rawId"))
        assertFalse(bare.credential.has("authenticatorAttachment") || bare.credential.getJSONObject("response").has("userHandle"))
        for (bad in listOf("", "{}", """{"id":"AQID"}""")) assertThrows(AppException::class.java) { PasskeyAnswer.parse(bad) }
    }

    private val browserPublic = "BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q"
    private val phonePublic = "BB8UAUa_sbJR-E9N2-DUzc_Xev2YSpUg41eUAh-DErue7JlaCLH6dwTfPcwLUKlmUmP7dxH5X5-KRJxQluR8iSs"

    private fun unlockPrivate(first: Int) = java.security.KeyFactory.getInstance("EC").generatePrivate(
        java.security.spec.ECPrivateKeySpec(java.math.BigInteger(1, ByteArray(32) { (first + it).toByte() }), PhoneUnlock.curve),
    )

    @Test
    fun unlockingABrowser_makesTheVectorKeyOnBothSides() {
        val b = E2e.unb64(browserPublic)
        val p = E2e.unb64(phonePublic)
        val want = "5229f6ecde8964967004fbe1f67dae5d56e3b981d684a910ef36888c78805ce3"
        assertEquals(want, hexOf(PhoneUnlock.wrapKey(unlockPrivate(33), b, b, p)))
        assertEquals(want, hexOf(PhoneUnlock.wrapKey(unlockPrivate(1), p, b, p)))
        val wrapped = E2e.unb64("AAECAwQFBgcICQoLCIFXn4YxGH3heyrfu4-mdeO8rwYjGgvGQKOii_uU4j1NfL1q8XeSsbuQPDfhMZeu")
        assertEquals("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", E2e.b64(CloudKeys.unwrap(hex(want), wrapped)))
    }

    @Test
    fun unlockingABrowser_onlyThatBrowserOpensTheAnswer() {
        val content = ByteArray(32) { it.toByte() }
        val unlock = PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.$browserPublic")!!
        assertEquals("AAAAAAAAAAAAAAAAAAAAAA", unlock.id)
        val a = unlock.answer(content)
        val b = E2e.unb64(browserPublic)
        assertArrayEquals(content, CloudKeys.unwrap(PhoneUnlock.wrapKey(unlockPrivate(1), a.publicKey, b, a.publicKey), a.wrappedKey))
        assertThrows(AppException::class.java) { CloudKeys.unwrap(PhoneUnlock.wrapKey(unlockPrivate(2), a.publicKey, b, a.publicKey), a.wrappedKey) }

        // A point that isn't on the curve is refused, and so are links that aren't codes.
        assertEquals("614 742", PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.$browserPublic")!!.number)
        val off = E2e.b64(E2e.unb64(browserPublic).also { it[64] = (it[64] + 1).toByte() })
        assertThrows(AppException::class.java) { PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.$off")!!.answer(content) }
        assertEquals("614 742", PhoneUnlock.parse("https://crosscopypaste.com/approve#AAAAAAAAAAAAAAAAAAAAAA.$browserPublic")!!.number)
        for (bad in listOf(null, "", "ccopy://setup#x", "https://evil.example/approve#AAAAAAAAAAAAAAAAAAAAAA.$browserPublic", "https://evil.example/?https://crosscopypaste.com/approve#AAAAAAAAAAAAAAAAAAAAAA.$browserPublic", "ccopy://unlock#", "ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA", "ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.${browserPublic}x")) {
            assertEquals(null, PhoneUnlock.parse(bad))
        }
    }

    @Test
    fun unsafeKdfParameters_areRefused() {
        val salt = "EBESExQVFhcYGRobHB0eHw"
        fun kdf(m: Int, t: Int, p: Int, s: String = salt, type: String = "argon2id") =
            JSONObject().put("type", type).put("salt", s).put("m", m).put("t", t).put("p", p)
        assertEquals(kdf, CloudKeys.Kdf.parse(kdf(65536, 3, 4)))
        for (bad in listOf(kdf(32768, 3, 4), kdf(65536, 2, 4), kdf(65536, 3, 1), kdf(262_145, 3, 4), kdf(65536, 5, 4), kdf(65536, 3, 17), kdf(65536, 3, 4, "c2hvcnQ"), kdf(65536, 3, 4, type = "secret"))) {
            assertThrows(bad.toString(), AppException::class.java) { CloudKeys.Kdf.parse(bad) }
        }
    }

    @Test
    fun newKdf_isTheProtocolsDefault() {
        val k = CloudKeys.Kdf.new()
        assertEquals(listOf(16, 65536, 3, 4), listOf(k.salt.size, k.m, k.t, k.p))
        assertEquals(k, CloudKeys.Kdf.parse(k.toJson()))
    }

    @Test
    fun passwordRules_matchTheWeb() {
        assertTrue(PasswordRules.check("Correct horse 7").ok)
        assertFalse(PasswordRules.check("Short 7a").length)
        assertFalse(PasswordRules.check("correct horse 7").upper)
        assertFalse(PasswordRules.check("CORRECT HORSE 7").lower)
        assertFalse(PasswordRules.check("Correct horse battery").digit)
        assertEquals(2, PasswordRules.check("correct horse").met)
        // Characters as people count them: ten emoji are ten characters.
        assertTrue(PasswordRules.check("👋".repeat(10)).length)
    }

    @Test
    fun clipSizes_inWords() {
        assertEquals("about 2,500 words", Words.clipWords(16L shl 10))
        assertEquals("about 150,000 words", Words.clipWords(1L shl 20))
        assertEquals("a whole novel", Words.pages(1L shl 20))
        assertEquals("around 5 pages", Words.pages(16L shl 10))
    }

    @Test
    fun aFullPlan_saysWhichDevicesFillIt() {
        val e = CloudApi.planFull(
            JSONObject("""{"error":"x","plan":"free","limit":3,"devices":[{"name":"Pixel 9","app":"android/0.3.0","lastSeen":"2026-12-01T12:00:00Z"},{"name":"Laptop"}]}"""),
        )
        assertTrue(e is PlanFullException)
        e as PlanFullException
        assertEquals("free", e.plan)
        assertEquals(3, e.limit)
        assertEquals(listOf("Pixel 9", "Laptop"), e.devices.map { it.name })
        assertEquals("android/0.3.0", e.devices[0].app)
        assertEquals(null, e.devices[1].lastSeen)
    }

    @Test
    fun aNewPasskey_asksForPrf_andNeverSendsItsOutput() {
        val options = JSONObject("""{"rp":{"id":"crosscopypaste.com","name":"Cross Copy Paste"},"user":{"id":"YWNjdA","name":"ana@example.com","displayName":"ana@example.com"},"challenge":"abc","excludeCredentials":[]}""")
        val request = JSONObject(NewPasskey.request(options))
        assertEquals("Y2NvcHkgdjIgcGFzc2tleQ", request.getJSONObject("extensions").getJSONObject("prf").getJSONObject("eval").getString("first"))
        assertEquals("abc", request.getString("challenge"))
        assertFalse(options.has("extensions"))

        // Android's RegistrationResponseJSON, with PRF output: it stays here.
        val json = """{"id":"AQID","rawId":"AQID","type":"public-key","authenticatorAttachment":"platform",
            "response":{"clientDataJSON":"Yw","attestationObject":"YQ","transports":["internal","hybrid"],"authenticatorData":"ZA","publicKey":"cGs","publicKeyAlgorithm":-7},
            "clientExtensionResults":{"credProps":{"rk":true},"prf":{"enabled":true,"results":{"first":"${E2e.b64(prf)}"}}}}"""
        val made = NewPasskey.parse(json)
        assertArrayEquals(prf, made.prf)
        assertTrue(made.prfEnabled)
        assertEquals("AQID", made.rawId)
        assertFalse(made.credential.toString().contains(E2e.b64(prf)))
        // Empty, as the server wants it: it refuses PRF results.
        assertEquals("{}", made.credential.getJSONObject("clientExtensionResults").toString())
        val response = made.credential.getJSONObject("response")
        assertEquals(setOf("clientDataJSON", "attestationObject", "transports"), response.keys().asSequence().toSet())
        assertEquals("platform", made.credential.getString("authenticatorAttachment"))
        assertEquals("public-key", made.credential.getString("type"))

        // PRF on, but no output yet: ask the new passkey once more.
        val later = NewPasskey.parse(json.replace(""","results":{"first":"${E2e.b64(prf)}"}""", ""))
        assertEquals(null, later.prf)
        assertTrue(later.prfEnabled)
        val again = JSONObject(NewPasskey.prfRequest("crosscopypaste.com", later.rawId))
        assertEquals("crosscopypaste.com", again.getString("rpId"))
        assertEquals("AQID", again.getJSONArray("allowCredentials").getJSONObject(0).getString("id"))
        assertEquals("required", again.getString("userVerification"))
        assertEquals(32, E2e.unb64(again.getString("challenge")).size)
        assertEquals("Y2NvcHkgdjIgcGFzc2tleQ", again.getJSONObject("extensions").getJSONObject("prf").getJSONObject("eval").getString("first"))

        // No PRF at all: it signs in, and the password unlocks.
        val none = NewPasskey.parse("""{"id":"AQID","type":"public-key","response":{"clientDataJSON":"Yw","attestationObject":"YQ"}}""")
        assertEquals(listOf(null, false), listOf(none.prf, none.prfEnabled))
        assertEquals("AQID", none.credential.getString("rawId"))
        for (bad in listOf("", "{}", """{"id":"AQID","response":{"clientDataJSON":"Yw"}}""")) assertThrows(AppException::class.java) { NewPasskey.parse(bad) }
    }

    @Test
    fun passwordRules_neverAskForASymbol() {
        assertTrue(PasswordRules.check("Correcthorse7").ok)
        // A symbol doesn't stand in for any of the four.
        assertFalse(PasswordRules.check("Correct horse!").ok)
        assertFalse(PasswordRules.check("correct-horse-7!").ok)
        assertTrue(PasswordRules.check("Correct-horse-7!").ok)
    }

    @Test
    fun whenAPasskeyWasUsed_inWords() {
        val now = java.time.Instant.parse("2026-12-09T12:00:00Z").toEpochMilli()
        val hour = 3_600_000L
        val zone = java.util.TimeZone.getDefault()
        java.util.TimeZone.setDefault(java.util.TimeZone.getTimeZone("UTC"))
        try {
            assertEquals("today", Format.usedOn(now - hour, now))
            assertEquals("yesterday", Format.usedOn(now - 24 * hour, now))
            assertEquals("3 days ago", Format.usedOn(now - 72 * hour, now))
            assertTrue(Format.usedOn(now - 30 * 24 * hour, now).startsWith("on "))
        } finally {
            java.util.TimeZone.setDefault(zone)
        }
    }
}
