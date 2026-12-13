package com.crosscopypaste

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SetupCodeTest {
    private val key = "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA"

    private fun encode(o: JSONObject) = "ccopy2-" + E2e.b64(o.toString().toByteArray())

    private fun good() = JSONObject()
        .put("v", 2)
        .put("u", "https://clips.example.com")
        .put("t", "tok-ABC_123")
        .put("k", key)
        .put("n", "Ana’s phone 📱")
        .put("e", 1_800_000_000)

    @Test
    fun readsCodesAndLinks() {
        val code = encode(good())
        for (text in listOf(code, "  $code\n", "ccopy://setup#$code", "https://clips.example.com/join#$code")) {
            val c = SetupCode.parse(text)
            assertNotNull(text, c)
            c!!
            assertEquals("https://clips.example.com", c.url)
            assertEquals("clips.example.com", c.host)
            assertEquals("tok-ABC_123", c.token)
            assertEquals("Ana’s phone 📱", c.name)
            assertEquals(1_800_000_000_000L, c.expires)
            assertEquals(32, c.secret.size)
        }
    }

    /** A name over 24 characters is cut, as the server cuts it: the code still works. */
    @Test
    fun aLongName_isCut() {
        assertEquals("Ana’s very long phone na", SetupCode.parse(encode(good().put("n", "Ana’s very long phone name, and more")))!!.name)
        assertEquals("x".repeat(24), SetupCode.parse(encode(good().put("n", "x".repeat(41))))!!.name)
    }

    @Test
    fun carriesTheServersOwnCertificate() {
        assertNull(SetupCode.parse(encode(good()))!!.caSha256)
        assertEquals(key, E2e.b64(SetupCode.parse(encode(good().put("c", key)))!!.caSha256!!))
    }

    /**
     * Only an address exactly as a browser writes it: the same list in every
     * app. Under the Cloud's name, only the Cloud's own address: another port
     * or name there would pass for a server of somebody's own.
     */
    @Test
    fun serverAddresses() {
        for (u in listOf(
            "https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example",
            "https://mycrosscopypaste.com", "https://xcrosscopypaste.com", "https://crosscopypaste.com.example", "https://crosscopypaste.co",
        )) {
            assertTrue(u, SetupCode.isServerUrl(u))
            assertNotNull(u, SetupCode.parse(encode(good().put("u", u))))
        }
        for (u in listOf(
            "https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u00e9.example",
            "https://crosscopypaste.com:8443", "https://www.crosscopypaste.com", "https://www.crosscopypaste.com:8443", "https://clips.crosscopypaste.com:8443", "https://a.b.crosscopypaste.com",
        )) {
            assertFalse(u, SetupCode.isServerUrl(u))
        }
    }

    /** A link to one server with a code for another: somebody put it together. */
    @Test
    fun linksAreForTheirOwnServer() {
        val code = encode(good())
        for (link in listOf("https://crosscopypaste.com/join#", "https://clips.example.com/other#", "https://clips.example.com.evil.example/join#", "HTTPS://evil.example/join#")) {
            assertNull(link, SetupCode.parse(link + code))
        }
    }

    @Test
    fun rejectsEverythingElse() {
        for (bad in listOf(
            null,
            "",
            "hello",
            "ccopy2-",
            "ccopy2-not json!",
            "ccopy1-" + encode(good()).removePrefix("ccopy2-"),
            encode(good().put("v", 1)),
            encode(good().put("u", "http://insecure.example")),
            encode(good().put("u", "https://h/path")),
            encode(good().put("k", "c2hvcnQ")),
            encode(good().put("e", "soon")),
            encode(good().put("t", "")),
            encode(good().apply { remove("n") }),
            encode(good().put("c", "c2hvcnQ")),
            encode(good().put("e", 1e30)),
            encode(good().put("e", -1)),
            encode(good().put("n", "a\u202eb")),
            encode(good().put("u", CloudApi.CLOUD_URL).put("c", key)), // the Cloud's certificate is a public one
            // Another spelling of the Cloud's address, with a certificate of its own or not.
            encode(good().put("u", "https://www.crosscopypaste.com")),
            encode(good().put("u", "https://crosscopypaste.com:8443")),
            encode(good().put("u", "https://crosscopypaste.com:8443").put("c", key)),
            "https://www.crosscopypaste.com/join#" + encode(good().put("u", "https://www.crosscopypaste.com")),
        )) {
            assertNull(bad, SetupCode.parse(bad))
        }
    }
}
