package com.crosscopypaste

import android.content.Context
import android.content.Intent
import android.graphics.Insets
import android.graphics.Rect
import android.os.SystemClock
import android.view.MotionEvent
import android.view.View
import android.view.WindowInsets
import android.widget.ScrollView
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.android.controller.ActivityController
import org.robolectric.annotation.Config

/** Renaming this phone: above the keyboard, and over as soon as something else is tapped. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w360dp-h640dp")
class RenameTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val loop get() = shadowOf(android.os.Looper.getMainLooper())
    private lateinit var controller: ActivityController<MainActivity>
    private val activity get() = controller.get()
    private val scroller get() = activity.findViewById<ScrollView>(R.id.root)

    @Before
    fun signedIn() {
        MainActivity.checkConnection = false
        signIn()
        controller = Robolectric.buildActivity(MainActivity::class.java).setup()
        loop.idle()
        activity.findViewById<View>(R.id.rename).performClick()
        loop.idle()
        assertEditing(true)
    }

    private fun signIn() {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", CloudApi.CLOUD_URL).putString("device_token", "x").putString("content_key", "x").commit()
        Settings(app).account = AccountInfo("ana@example.com", "free", Limits(16L shl 10, 3), 2, null)
    }

    private fun assertEditing(on: Boolean) {
        assertEquals(on, activity.findViewById<View>(R.id.name_edit).visibility == View.VISIBLE)
        assertEquals(!on, activity.findViewById<View>(R.id.name_row).visibility == View.VISIBLE)
    }

    private fun place(id: Int) = Rect().also { assertTrue("not on the screen", activity.findViewById<View>(id).getGlobalVisibleRect(it)) }

    private fun touch(x: Float, y: Float, vararg steps: Pair<Int, Float>) {
        val t = SystemClock.uptimeMillis()
        for ((action, dy) in steps) activity.dispatchTouchEvent(MotionEvent.obtain(t, SystemClock.uptimeMillis(), action, x, y + dy, 0))
        loop.idle()
    }

    private fun tap(id: Int) = place(id).let { touch(it.exactCenterX(), it.exactCenterY(), MotionEvent.ACTION_DOWN to 0f, MotionEvent.ACTION_UP to 0f) }

    private fun keyboard(height: Int) {
        scroller.dispatchApplyWindowInsets(WindowInsets.Builder().setInsets(WindowInsets.Type.ime(), Insets.of(0, 0, 0, height)).build())
        loop.idle()
        Robolectric.flushForegroundThreadScheduler()
    }

    @Test
    fun keyboard_leavesTheBoxAndItsButtonsInView() {
        keyboard(320)
        val bottom = scroller.height - 320
        val save = place(R.id.rename_save)
        val input = place(R.id.name_input)
        assertTrue("Save ends at ${save.bottom}, the keyboard starts at $bottom", save.bottom <= bottom && save.height() > 20)
        assertTrue("the box starts at ${input.top}", input.top >= 0 && input.bottom <= bottom)
    }

    @Test
    fun tappingSomethingElse_endsIt() {
        scroller.scrollTo(0, 0)
        tap(R.id.avatar)
        assertEditing(false)
    }

    @Test
    fun tappingTheBox_doesNot() {
        keyboard(320)
        tap(R.id.name_input)
        assertEditing(true)
        tap(R.id.rename_cancel) // its own button
        assertEditing(false)
    }

    @Test
    fun scrolling_doesNot() {
        touch(40f, 100f, MotionEvent.ACTION_DOWN to 0f, MotionEvent.ACTION_MOVE to -60f, MotionEvent.ACTION_UP to -60f)
        assertEditing(true)
    }

    @Test
    fun signingOutAndIn_endsIt() {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit().clear().commit()
        controller.pause().resume()
        loop.idle()
        signIn()
        controller.pause().newIntent(Intent(app, MainActivity::class.java).putExtra(MainActivity.EXTRA_JUST_SET_UP, true)).resume()
        loop.idle()
        assertEditing(false)
    }
}
