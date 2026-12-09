package com.crosscopypaste

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

/** The protocol's test vectors (docs/protocol.md), as the server and web UI check them too. */
class E2eTest {
    private val key = E2e.unb64("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")

    private val text = "Hello, 世界 👋"
    private val header = E2e.Header(1_796_000_000_000, "Pixel 9", "android/0.3.0")
    private val minute = 60_000L

    @Test
    fun decryptsTheVectorClip() {
        assertEquals(E2e.Opened(header, text), E2e.open(key, "AAECAwQFBgcICQoL", "aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw", header.at, minute))
    }

    @Test
    fun sealsClipsThatOpenAgain() {
        val a = E2e.seal(key, text, header)
        val b = E2e.seal(key, text, header)
        assertNotEquals("the IV must be fresh every time", a.iv, b.iv)
        assertEquals(12, E2e.unb64(a.iv).size)
        assertEquals(11, a.chars)
        assertEquals(E2e.Opened(header, text), E2e.open(key, a.iv, a.data, header.at, minute))
    }

    @Test
    fun anotherKeyOrTamperedData_isRefused() {
        val sealed = E2e.seal(key, "not for you", header)
        val other = ByteArray(32) { 1 }
        // Reported as a problem (Reports): a DecryptException.
        assertEquals(AppException.Kind.DECRYPT, assertThrows(DecryptException::class.java) { E2e.open(other, sealed.iv, sealed.data, header.at, minute) }.kind)
        val data = E2e.unb64(sealed.data).also { it[0] = (it[0].toInt() xor 1).toByte() }
        assertThrows(AppException::class.java) { E2e.open(key, sealed.iv, E2e.b64(data), header.at, minute) }
        assertThrows(AppException::class.java) { E2e.open(key, "!!", sealed.data, header.at, minute) }
    }

    /** The server may have kept a clip: it's only opened for a while. */
    @Test
    fun oldClips_areRefused() {
        val sealed = E2e.seal(key, text, header)
        for (after in listOf(0, minute, -minute)) assertEquals(text, E2e.open(key, sealed.iv, sealed.data, header.at + after, minute).text)
        for (after in listOf(minute + 1, -minute - 1)) {
            val e = assertThrows(AppException::class.java) { E2e.open(key, sealed.iv, sealed.data, header.at + after, minute) }
            assertTrue(e.message, e.message!!.contains("too old"))
            assertFalse("a clock that's off isn't a decrypt problem", e is DecryptException)
        }
    }

    @Test
    fun theHeader_isChecked() {
        fun open(plain: String): E2e.Opened {
            val iv = ByteArray(12)
            val cipher = javax.crypto.Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(javax.crypto.Cipher.ENCRYPT_MODE, javax.crypto.spec.SecretKeySpec(key, "AES"), javax.crypto.spec.GCMParameterSpec(128, iv))
            cipher.updateAAD("ccopy v2 clip".toByteArray())
            return E2e.open(key, E2e.b64(iv), E2e.b64(cipher.doFinal(plain.toByteArray())), 1, minute)
        }
        for (bad in listOf("hi", "\nhi", "{}\nhi", "{\"at\":\"1\",\"from\":\"x\",\"app\":\"\"}\nhi", "{\"at\":1.5,\"from\":\"x\",\"app\":\"\"}\nhi", " ".repeat(300) + "{\"at\":1,\"from\":\"x\",\"app\":\"\"}\nhi")) {
            assertThrows(bad, AppException::class.java) { open(bad) }
        }
        val got = open("{\"at\":1,\"from\":\"a\\u202eb\\u0007${"c".repeat(60)}\",\"app\":\"Bad App\"}\nline 1\nline 2")
        assertEquals(E2e.Opened(E2e.Header(1, "ab" + "c".repeat(38), ""), "line 1\nline 2"), got)
    }

    @Test
    fun base64urlWithAndWithoutPadding() {
        assertEquals("AAEC", E2e.b64(byteArrayOf(0, 1, 2)))
        assertEquals(listOf<Byte>(0, 1), E2e.unb64("AAE").toList())
        assertEquals(listOf<Byte>(0, 1), E2e.unb64("AAE=").toList())
    }
}
