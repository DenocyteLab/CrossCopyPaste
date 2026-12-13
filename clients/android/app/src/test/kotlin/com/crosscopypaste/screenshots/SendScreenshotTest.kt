package com.crosscopypaste.screenshots

import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Color
import android.os.Looper
import com.crosscopypaste.AppException
import com.crosscopypaste.Clips
import com.crosscopypaste.CloudApi
import com.crosscopypaste.SendActivity
import com.github.takahirom.roborazzi.captureRoboImage
import org.junit.After
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * The send card, shown over the app the text was shared from. Record with
 * `./gradlew recordRoborazziDebug`; images land in src/test/screenshots.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w412dp-h915dp-xxhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class SendScreenshotTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Before
    fun setUp() {
        SendActivity.animate = false
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit().putString("server_url", CloudApi.CLOUD_URL).commit()
    }

    @After
    fun animateAgain() {
        SendActivity.animate = true
    }

    @Test
    @Config(qualifiers = "+night")
    fun sending_dark() = capture("send_sending_dark", null)

    @Test
    @Config(qualifiers = "+night")
    fun sent_dark() = capture("send_sent_dark", Clips.Outcome(true, "Sent 87 characters"))

    @Test
    fun sent_light() = capture("send_sent_light", Clips.Outcome(true, "Sent 87 characters"))

    @Test
    @Config(qualifiers = "+night")
    fun problem_dark() = capture(
        "send_problem_dark",
        Clips.Outcome(
            false,
            "Can't reach crosscopypaste.com. Check this phone's internet connection. Send and Receive work again as soon as it's back.",
            AppException("", AppException.Kind.UNREACHABLE),
        ),
    )

    /** The card for [outcome] (null: sending). Nothing was shared, so nothing is sent. */
    private fun capture(name: String, outcome: Clips.Outcome?) {
        val send = Robolectric.buildActivity(SendActivity::class.java, Intent(app, SendActivity::class.java)).setup().get()
        send.show(outcome)
        // The app underneath, as the design draws it.
        val night = app.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
        val window = send.window.decorView
        window.setBackgroundColor(if (night) Color.parseColor("#141414") else Color.WHITE)
        // On the bottom edge for the picture: the window's lift above the navigation bar would be left black.
        send.window.attributes = send.window.attributes.apply { y = 0 }
        shadowOf(Looper.getMainLooper()).idle()
        window.captureRoboImage("src/test/screenshots/$name.png")
    }
}
