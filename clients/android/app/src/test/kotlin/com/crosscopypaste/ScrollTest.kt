package com.crosscopypaste

import android.content.Context
import android.content.Intent
import android.view.View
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
import org.robolectric.annotation.Config

/** The welcome and the home screen share a scroller: each starts at its top. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w360dp-h480dp")
class ScrollTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val loop get() = shadowOf(android.os.Looper.getMainLooper())

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    private fun cloud(signedIn: Boolean) = app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit().apply {
        if (signedIn) {
            putString("server_url", CloudApi.CLOUD_URL).putString("device_token", "x").putString("content_key", "x").putString("cloud_email", "ana@example.com")
        } else {
            clear()
        }
    }.commit()

    private fun scrollDown(activity: MainActivity): ScrollView {
        val scroller = activity.findViewById<ScrollView>(R.id.root)
        loop.idle()
        scroller.scrollTo(0, 300)
        assertTrue("there's nothing to scroll", scroller.scrollY > 0)
        return scroller
    }

    @Test
    fun signingInAndOut_startAtTheTop() {
        val controller = Robolectric.buildActivity(MainActivity::class.java).setup()
        val activity = controller.get()
        val scroller = scrollDown(activity)

        cloud(signedIn = true)
        controller.pause().newIntent(Intent(app, MainActivity::class.java).putExtra(MainActivity.EXTRA_JUST_SET_UP, true)).resume()
        loop.idle()
        assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.home_view).visibility)
        assertEquals(0, scroller.scrollY)

        // Coming back to the same screen keeps its place.
        scrollDown(activity)
        val at = scroller.scrollY
        controller.pause().resume()
        loop.idle()
        assertEquals(at, scroller.scrollY)

        cloud(signedIn = false)
        controller.pause().resume()
        loop.idle()
        assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.welcome_view).visibility)
        assertEquals(0, scroller.scrollY)
    }
}
