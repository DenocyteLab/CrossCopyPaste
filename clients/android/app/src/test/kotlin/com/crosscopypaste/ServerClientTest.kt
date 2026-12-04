package com.crosscopypaste

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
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
        assertEquals("Linux app", ServerClient.appLabel("ccopy/0.2.0"))
        assertEquals("Mac app", ServerClient.appLabel("macos/0.2.0"))
        assertNull("the web UI", ServerClient.appLabel(null))
        assertEquals(11, E2e.chars("Hello, 世界 👋"))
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
        if (code!!.caSha256 != null) {
            val other = ServerClient(code.url, code.token, caSha256 = ByteArray(32))
            val e = assertThrows(AppException::class.java) { other.claim() }
            assertEquals(AppException.Kind.UNTRUSTED, e.kind)
            assertTrue(e.message!!.contains("isn't your server's"))
        }
        val setup = ServerClient(code.url, code.token, app = "android/test", caSha256 = code.caSha256)
        val claimed = setup.claim()
        val ca = setup.ownCa
        assertEquals(code.caSha256 != null, ca != null)
        assertEquals(code.name, claimed.device.name)
        val key = CloudKeys.setupKey(code.secret, claimed.wrappedKey)
        val c = ServerClient(code.url, claimed.token, key, ca, "android/test", name = "Test phone")

        assertEquals(code.name, c.device().name)
        assertTrue(c.device().via in setOf("local", "web"))
        // Used once: the setup code is dead.
        assertEquals(AppException.Kind.REVOKED, assertThrows(AppException::class.java) { setup.claim() }.kind)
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
