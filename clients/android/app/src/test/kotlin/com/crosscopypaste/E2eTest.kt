package com.crosscopypaste

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertThrows
import org.junit.Test

/** The protocol's test vectors (docs/protocol.md), as the server and web UI check them too. */
class E2eTest {
    private val key = E2e.unb64("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")

    @Test
    fun decryptsTheVectorClip() {
        assertEquals("Hello, 世界 👋", E2e.open(key, "AAECAwQFBgcICQoL", "WeCzm3KL6ov-kAiKK2slOmgyniQACCDvJXfkxio2yWov9A"))
    }

    @Test
    fun sealsClipsThatOpenAgain() {
        val a = E2e.seal(key, "Hello, 世界 👋")
        val b = E2e.seal(key, "Hello, 世界 👋")
        assertNotEquals("a fresh IV every time", a.iv, b.iv)
        assertEquals(12, E2e.unb64(a.iv).size)
        assertEquals(11, a.chars)
        assertEquals("Hello, 世界 👋", E2e.open(key, a.iv, a.data))
    }

    @Test
    fun refusesOtherKeysAndTampering() {
        val sealed = E2e.seal(key, "not for you")
        val other = ByteArray(32) { 7 }
        assertEquals(AppException.Kind.DECRYPT, assertThrows(AppException::class.java) { E2e.open(other, sealed.iv, sealed.data) }.kind)
        val data = E2e.unb64(sealed.data).also { it[0] = (it[0].toInt() xor 1).toByte() }
        assertThrows(AppException::class.java) { E2e.open(key, sealed.iv, E2e.b64(data)) }
        assertThrows(AppException::class.java) { E2e.open(key, "!!", sealed.data) }
    }

    @Test
    fun base64urlWithAndWithoutPadding() {
        assertEquals("AAEC", E2e.b64(byteArrayOf(0, 1, 2)))
        assertEquals(listOf<Byte>(0, 1), E2e.unb64("AAE").toList())
        assertEquals(listOf<Byte>(0, 1), E2e.unb64("AAE=").toList())
    }
}
