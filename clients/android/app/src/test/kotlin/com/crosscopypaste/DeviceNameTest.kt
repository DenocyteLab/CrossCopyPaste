package com.crosscopypaste

import org.junit.Assert.assertEquals
import org.junit.Test

/** Device names: at most 24 characters, cut after that, as the server and the other apps keep them. */
class DeviceNameTest {
    @Test
    fun upTo24_isKeptAsItIs() {
        assertEquals("Pixel 9", DeviceName.cut("Pixel 9"))
        assertEquals("x".repeat(24), DeviceName.cut("x".repeat(24)))
        assertEquals("", DeviceName.cut(""))
    }

    @Test
    fun longer_isCutAfter24() {
        assertEquals("Samsung Galaxy S25 Ultra", DeviceName.cut("Samsung Galaxy S25 Ultra 5G (work)"))
        assertEquals("x".repeat(24), DeviceName.cut("x".repeat(40)))
    }

    /** An emoji is one character, and is never cut in half. */
    @Test
    fun countsCharacters_notHalvesOfThem() {
        assertEquals("📱".repeat(24), DeviceName.cut("📱".repeat(30)))
        val cut = DeviceName.cut("a".repeat(23) + "📱📱")
        assertEquals("a".repeat(23) + "📱", cut)
        assertEquals(24, cut.codePointCount(0, cut.length))
    }

    /** The cut leaves no spaces at the end. */
    @Test
    fun noSpacesLeftAtTheEnd() {
        assertEquals("Ana's phone for work", DeviceName.cut("Ana's phone for work    and play"))
        assertEquals("Pixel", DeviceName.cut("Pixel  "))
    }

    /** What a clip says it's from is cut the same way, after what doesn't show is taken out. */
    @Test
    fun theClipsSender_isCutToo() {
        assertEquals("a".repeat(24), E2e.cleanName("‮" + "a".repeat(30)))
        assertEquals("Ana's phone", E2e.cleanName("Ana's phone\u0007 "))
    }
}
