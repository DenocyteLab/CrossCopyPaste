package com.crosscopypaste

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.json.JSONObject
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.util.Calendar

class ServerClientTest {
    private fun resource(name: String): ByteArray = javaClass.classLoader!!.getResourceAsStream(name)!!.readBytes()

    @Test
    fun normalizesServerUrls() {
        assertEquals("https://h:8443", ServerClient.normalizeUrl(" https://h:8443/ "))
        assertNull(ServerClient.normalizeUrl("http://h:8443"))
        assertNull(ServerClient.normalizeUrl("192.168.1.10:8443"))
        assertNull(ServerClient.normalizeUrl("https://"))
        assertEquals("https://[fd00::1]:8443", ServerClient.normalizeUrl("https://[fd00::1]:8443/"))
        assertEquals("https://clips.example.com", ServerClient.normalizeUrl("https://clips.example.com"))
        for (bad in listOf("https://127.0.0.1:99999", "https://user@tower.local:8443", "https://tower.local:8443/other", "https://tower.local:8443?x=1")) {
            assertNull(bad, ServerClient.normalizeUrl(bad))
        }
    }

    @Test
    fun labels() {
        assertEquals("1 character", ServerClient.charsLabel(1))
        assertEquals("1,204 characters", ServerClient.charsLabel(1204))
        assertEquals("Windows app", ServerClient.appLabel("windows/0.3.0"))
        assertEquals("Android app", ServerClient.appLabel("android"))
        assertEquals("iPhone app", ServerClient.appLabel("ios/1.0"))
        assertEquals("Command line", ServerClient.appLabel("cli/0.2.0"))
        assertEquals("Mac app", ServerClient.appLabel("macos/0.2.0"))
        assertNull("the web UI", ServerClient.appLabel(null))
        assertEquals(11, E2e.chars("Hello, 世界 👋"))
    }

    /** A server that finds this app too old says which version it needs. */
    @Test
    fun tooOldForTheServer() {
        val client = ServerClient("https://clips.example.com", "t")
        val e = assertThrows(AppException::class.java) { client.Response(426, """{"error": "too old", "update": true, "min": "9.9.9"}""".toByteArray()).ok() }
        assertEquals(AppException.Kind.TOO_OLD, e.kind)
        assertEquals("This version is too old for the server, which needs 9.9.9 or newer. Update it to keep sending and receiving.", e.message)
        assertEquals("This version is too old for the server. Update it to keep sending and receiving.", ServerClient.tooOld(ByteArray(0)).message)
    }

    /**
     * The update card's version: this app's entry in the status's "apps".
     * The status goes without the device's token, and says which app asks
     * as every request does.
     */
    @Test
    fun readsTheNewestVersion_fromTheStatus() {
        var status = JSONObject("""{"mode":"self-hosted","version":"0.5.9","apps":{"android":"0.5.9","macos":"0.5.9","windows":"0.5.9","cli":"0.5.9"}}""")
        FakeServer { r -> if (r.path == "/api/status" && r.method == "GET") 200 to status else 404 to JSONObject() }.use { server ->
            assertEquals("0.5.9", server.client("tok", app = "android/0.5.8").newestApp())
            assertEquals(listOf("/api/status"), server.requests.map { it.path })
            assertNull("no token", server.requests[0].bearer)
            assertEquals("android/0.5.8", server.requests[0].app)
            // A build from source names none.
            status = JSONObject("""{"mode":"self-hosted","version":"dev"}""")
            assertNull(server.client().newestApp())
        }
        assertNull("another app's only", ServerClient.newestApp(JSONObject("""{"apps":{"windows":"0.5.9"}}""")))
        assertNull(ServerClient.newestApp(JSONObject("""{"apps":"0.5.9"}""")))
        for (bad in listOf("\"0.5.9-beta\"", "\"../../x\"", "\"\"", "null", "59", "{}")) {
            assertNull(bad, ServerClient.newestApp(JSONObject("""{"apps":{"android":$bad}}""")))
        }
        // A server that fails says so, as any request does: the app keeps quiet about it.
        FakeServer { 500 to JSONObject().put("error", "broken") }.use { server ->
            assertThrows(AppException::class.java) { server.client().newestApp() }
        }
    }

    /** A server that keeps a request waiting can't hold up the others: every request has a deadline. */
    @Test
    fun aStuckRequest_endsAtItsDeadline() {
        FakeServer {
            Thread.sleep(3_000)
            200 to JSONObject().put("id", "dev1").put("name", "Pixel")
        }.use { server ->
            val started = System.currentTimeMillis()
            val e = assertThrows(AppException::class.java) { server.client("tok", deadline = 300).device() }
            assertTrue("took ${System.currentTimeMillis() - started} ms", System.currentTimeMillis() - started < 2_500)
            assertEquals(AppException.Kind.UNREACHABLE, e.kind)
        }
    }

    /** The plan's clip size, on a server of your own as on the Cloud. */
    @Test
    fun keepsThePlansClipSize() {
        FakeServer { JSONObject("""{"id":"dev1","name":"Pixel","via":"local","plan":"self-hosted","limits":{"clipBytes":1048576,"devices":24}}""").let { 200 to it } }.use { server ->
            val me = server.client("tok").device()
            assertEquals(1_048_576L, me.clipBytes)
            assertNull(me.account)
        }
    }

    /** A clip over the plan's size doesn't leave the phone, and the limit is said in words, as the plans are. */
    @Test
    fun aClipOverThePlansSize_isntSent() {
        FakeServer { r ->
            if (r.body!!.getString("data").length > 300) 413 to JSONObject().put("error", "the clip is too large (max 16384 bytes)").put("limit", 16384) else 200 to JSONObject()
        }.use { server ->
            val client = server.client("tok", key = ByteArray(32), clipBytes = 8)
            val e = assertThrows(ClipTooLargeException::class.java) { client.send("ünïcödé") } // 7 characters, 11 bytes
            assertEquals(8L, e.limit)
            assertTrue(server.requests.isEmpty())
            client.send("12345678")
            assertEquals(listOf("/clip"), server.requests.map { it.path })
            // The server's own 413, as when this phone didn't know the limit: the same words.
            val refused = assertThrows(ClipTooLargeException::class.java) { server.client("tok", key = ByteArray(32)).send("x".repeat(200)) }
            assertEquals("This clip is too long for your server, which takes clips of up to about 2,500 words.", refused.message)
            assertEquals(16_384L, refused.limit)
        }
        assertEquals("This clip is too long for your plan, which takes clips of up to about 2,500 words.", ServerClient.clipTooLarge(16_384, cloud = true).message)
        assertEquals("This clip is too long for your server, which takes clips of up to about 150,000 words.", ServerClient.clipTooLarge(1L shl 20, cloud = false).message)
    }

    /** On the Cloud there's no secret: a clip the key doesn't open points at a password reset instead. */
    @Test
    fun aClipThatDoesntOpen_saysWhyForTheCloud() {
        val own = assertThrows(DecryptException::class.java) { E2e.open(ByteArray(32), "AAAAAAAAAAAAAAAA", "AAAAAAAAAAAAAAAAAAAAAAAA", 0, 1) }
        assertTrue(own.message!!.contains("different secret"))
        val cloud = ServerClient.cloudDecryptError(own)
        assertEquals("The clip couldn't be decrypted: it was sent with a different key. If your password was reset, sign in again on the device that sent it.", cloud.message)
        assertEquals(AppException.Kind.DECRYPT, cloud.kind)
    }

    /** What's read is about what the plan allows a clip, and little for anything else, so a server can't make the app run out of memory. */
    @Test
    fun answersAreCapped() {
        val big = "x".repeat(300_000)
        FakeServer { r ->
            when (r.path) {
                "/clip" -> 200 to JSONObject().put("iv", "AAAAAAAAAAAAAAAA").put("data", big)
                "/device" -> 200 to JSONObject().put("id", big)
                else -> 400 to JSONObject().put("error", big)
            }
        }.use { server ->
            assertEquals(16_384L, assertThrows(ClipTooLargeException::class.java) { server.client("tok", key = ByteArray(32), clipBytes = 16_384).receive() }.limit)
            // A plan that big takes it: it's only not a clip.
            assertEquals(AppException.Kind.DECRYPT, assertThrows(AppException::class.java) { server.client("tok", key = ByteArray(32), clipBytes = 1 shl 20).receive() }.kind)
            val unexpected = "The server's answer wasn't what this app expects."
            assertEquals(unexpected, assertThrows(AppException::class.java) { server.client("tok").device() }.message)
            assertEquals(unexpected, assertThrows(AppException::class.java) { server.client("tok").rememberPasskey("id", "phone", ByteArray(60)) }.message)
        }
    }

    @Test
    fun acceptsCaButNotServerCertificate() {
        val ca = ServerClient.parseCa(resource("ca.pem"))
        assertEquals(ca, ServerClient.parseCa(ca.encoded)) // DER, as it's kept
        assertThrows(AppException::class.java) { ServerClient.parseCa(resource("leaf.pem")) }
        assertThrows(AppException::class.java) { ServerClient.parseCa("hello".toByteArray()) }
    }

    @Test
    fun rejectsBadUrlUpFront() {
        assertThrows(AppException::class.java) { ServerClient("http://h:1", "t", ByteArray(32)) }
    }

    @Test
    fun knowsLocalServers() {
        for (local in listOf("https://192.168.1.10:8443", "https://10.0.0.2", "https://tower.local:8443", "https://nas", "https://[fd00::1]:8443", "https://100.101.102.103", "https://box.home.arpa")) {
            assertTrue(local, LocalNetwork.isLocal(local))
        }
        for (public in listOf("https://clips.example.com", "https://1.1.1.1", "https://[2606:4700::1111]")) {
            assertFalse(public, LocalNetwork.isLocal(public))
        }
    }

    @Test
    fun formatsTimes() {
        val now = Calendar.getInstance().apply { set(2026, Calendar.NOVEMBER, 30, 14, 32, 0) }.timeInMillis
        val min = 60_000L
        assertEquals("Just now", Format.ago(now - 20_000, now))
        assertEquals("2 min ago", Format.ago(now - 2 * min, now))
        assertEquals("3 h ago", Format.ago(now - 180 * min, now))
        assertEquals("Yesterday", Format.ago(now - 20 * 60 * min, now))
        assertEquals("3 days ago", Format.ago(now - 3 * 24 * 60 * min, now))
        assertEquals("45 s", Format.left(45_000))
        assertEquals("8 min", Format.left(8 * min))
        assertEquals("1 h 20 min", Format.left(80 * min))
        assertEquals("0 s", Format.left(-5))
    }

    /**
     * Talks to a real server when CCOPY_IT_SETUP_CODE (a fresh code for a new
     * device) is set. Its own CA is trusted by the fingerprint in the code.
     */
    @Test
    fun liveServerRoundTrip() {
        val code = SetupCode.parse(System.getenv("CCOPY_IT_SETUP_CODE"))
        assumeTrue("live server not configured", code != null)
        val claimKey = ByteArray(32).also(java.security.SecureRandom()::nextBytes)
        if (code!!.caSha256 != null) {
            val other = ServerClient(code.url, code.token, caSha256 = ByteArray(32))
            val e = assertThrows(AppException::class.java) { other.claim(claimKey) }
            assertEquals(AppException.Kind.UNTRUSTED, e.kind)
            assertTrue(e.message!!.contains("isn't your server's"))
        }
        val setup = ServerClient(code.url, code.token, app = "android/test", caSha256 = code.caSha256)
        val claimed = setup.claim(claimKey)
        val ca = setup.ownCa
        assertEquals(code.caSha256 != null, ca != null)
        assertEquals(code.name, claimed.device.name)
        val key = CloudKeys.setupKey(code.secret, claimed.wrappedKey)
        val c = ServerClient(code.url, claimed.token, key, ca, "android/test", name = "Test phone")

        assertEquals(code.name, c.device().name)
        assertTrue(c.device().via in setOf("local", "web"))
        // Used once: the setup code is dead.
        assertEquals(AppException.Kind.REVOKED, assertThrows(AppException::class.java) { setup.claim(claimKey) }.kind)
        assertEquals("Test phone", c.rename("  Test   phone ").name)

        val text = "from android\nünïcödé 🎉\n"
        assertEquals(E2e.chars(text), c.send(text).chars)
        val got = c.receive() as Received.Clip
        assertEquals(text, got.text)
        assertEquals("Test phone", got.from)
        assertEquals("android/test", got.fromApp)

        val other = ServerClient(code.url, claimed.token, ByteArray(32) { 1 }, ca)
        assertEquals(AppException.Kind.DECRYPT, assertThrows(AppException::class.java) { other.receive() }.kind)

        val revoked = ServerClient(code.url, "not-a-token", key, ca)
        assertEquals(AppException.Kind.REVOKED, assertThrows(AppException::class.java) { revoked.device() }.kind)

        if (ca != null) {
            val untrusted = ServerClient(code.url, claimed.token, key, null)
            assertEquals(AppException.Kind.UNTRUSTED, assertThrows(AppException::class.java) { untrusted.device() }.kind)
        }
    }
}
