package com.crosscopypaste

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

/** The update card: which versions count as newer, when it shows, and where its button goes. */
class UpdatesTest {
    @Test
    fun versionsCompare_asNumbers() {
        assertTrue(Updates.isNewer("0.5.9", "0.5.8"))
        assertTrue("10 after 9, not before it", Updates.isNewer("0.5.10", "0.5.9"))
        assertTrue(Updates.isNewer("0.6.0", "0.5.12"))
        assertTrue(Updates.isNewer("1.0.0", "0.99.99"))
        assertFalse("the same", Updates.isNewer("0.5.8", "0.5.8"))
        assertFalse("older", Updates.isNewer("0.5.7", "0.5.8"))
        assertFalse("older", Updates.isNewer("0.4.20", "0.5.0"))
    }

    /** Only x.y.z, numbers only: anything else offers nothing (and never goes into an address). */
    @Test
    fun notAVersion_isntNewer() {
        for (bad in listOf("", "0.6", "1.0.0.0", "v1.0.0", "1.0.0-beta", "1.0.0 ", "1.0.x", "１.0.0", "1.0.0/../x", "1234567.0.0")) {
            assertFalse(bad, Updates.isVersion(bad))
            assertFalse(bad, Updates.isNewer(bad, "0.5.8"))
            assertFalse(bad, Updates.isNewer("0.5.8", bad))
        }
    }

    @Test
    fun theCard_showsANewerVersion() {
        assertEquals("0.5.9", Updates.offer("0.5.9", "0.5.8", play = false))
        assertEquals("1.0.0", Updates.offer("1.0.0", "0.5.8", play = false))
    }

    /** Google Play updates its copy, and its rules forbid pointing to another download. */
    @Test
    fun theCard_neverShowsInGooglePlaysCopy() {
        assertNull(Updates.offer("0.5.9", "0.5.8", play = true))
        assertNull(Updates.offer("9.9.9", "0.5.8", play = true))
    }

    @Test
    fun theCard_doesntShow_forTheSameOrAnOlderVersion_orNone() {
        assertNull("the same: updated", Updates.offer("0.5.8", "0.5.8", play = false))
        assertNull("older: this is a test build, say", Updates.offer("0.5.7", "0.5.8", play = false))
        assertNull("the server named none", Updates.offer(null, "0.5.8", play = false))
        assertNull(Updates.offer("0.5.9-beta", "0.5.8", play = false))
    }

    /** At most every 6 hours; the first time at once, and again if the clock went back. */
    @Test
    fun theServer_isAskedEvery6Hours() {
        val now = 1_800_000_000_000L
        assertTrue("never asked", Updates.due(0, now))
        assertFalse(Updates.due(now, now))
        assertFalse(Updates.due(now - Updates.EVERY + 1, now))
        assertTrue(Updates.due(now - Updates.EVERY, now))
        assertTrue("the clock went back", Updates.due(now + 60_000, now))
        assertEquals(6 * 3600_000L, Updates.EVERY)
    }

    /** Too old for the server: the version it names, as on the update card; the website's download page while it names none. */
    @Test
    fun tooOld_getsTheVersionTheServerNames() {
        assertEquals(
            "https://github.com/DenocyteLab/CrossCopyPaste/releases/download/v0.6.0/CrossCopyPaste-v0.6.0.apk",
            Updates.tooOldPage("0.6.0", "0.5.8"),
        )
        assertEquals("https://crosscopypaste.com/download", Updates.tooOldPage(null, "0.5.8"))
        assertEquals("not newer", "https://crosscopypaste.com/download", Updates.tooOldPage("0.5.8", "0.5.8"))
        assertEquals("not a version", "https://crosscopypaste.com/download", Updates.tooOldPage("0.6.0/../x", "0.5.8"))
    }

    /** The file is the GitHub release's, its address made from the version. */
    @Test
    fun downloadUpdate_getsTheReleasesApk() {
        assertEquals(
            "https://github.com/DenocyteLab/CrossCopyPaste/releases/download/v0.5.9/CrossCopyPaste-v0.5.9.apk",
            Updates.downloadUrl("0.5.9"),
        )
        assertThrows(IllegalArgumentException::class.java) { Updates.downloadUrl("0.5.9/../../evil") }
    }
}
