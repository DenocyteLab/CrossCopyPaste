package com.crosscopypaste

import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.widget.CompoundButton
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class HidePreviewsTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Test
    fun switchAppliesWithoutSaving() {
        assertTrue("on by default", Settings(app).hidePreviews)
        MainActivity.checkConnection = false
        val activity = Robolectric.buildActivity(MainActivity::class.java).setup().get()
        activity.findViewById<CompoundButton>(R.id.hide_previews).isChecked = false
        assertFalse(Settings(app).hidePreviews)
        activity.findViewById<CompoundButton>(R.id.hide_previews).isChecked = true
        assertTrue(Settings(app).hidePreviews)
    }

    @Test
    fun onlySensitiveClipsAreMarked() {
        fun marked(): Boolean =
            app.getSystemService(ClipboardManager::class.java).primaryClip!!.description.extras?.getBoolean(ClipDescription.EXTRA_IS_SENSITIVE) == true
        Clips.write(app, "secret", sensitive = true)
        assertTrue(marked())
        Clips.write(app, "plain", sensitive = false)
        assertFalse(marked())
        assertEquals("plain", Clips.read(app))
    }
}
