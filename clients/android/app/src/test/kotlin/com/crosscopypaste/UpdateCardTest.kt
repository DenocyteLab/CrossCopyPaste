package com.crosscopypaste

import android.content.Context
import android.os.Looper
import android.view.View
import android.widget.TextView
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** The update card on the home screen: from what the server last said, and never over a problem. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class UpdateCardTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val server = "https://clips.example.com"

    @Before
    fun setUp() {
        MainActivity.checkConnection = false
        // A set-up phone; the token and key are sealed by the Keystore on a phone, which Robolectric lacks.
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", server)
            .putString("device_token", "placeholder")
            .putString("content_key", "placeholder")
            .putString("device_name", "Android phone")
            .commit()
    }

    private fun home(): MainActivity = Robolectric.buildActivity(MainActivity::class.java).setup().get()

    private val MainActivity.card: View get() = findViewById(R.id.update_card)

    @Test
    fun aNewerVersion_showsAtOnce() {
        Settings(app).keepNewest(server, "999.0.0", System.currentTimeMillis())
        val home = home()
        assertTrue(home.card.isShown)
        assertEquals(
            "Version 999.0.0 is available · You have ${BuildConfig.VERSION_NAME}",
            home.findViewById<TextView>(R.id.update_title).text.toString().replace(' ', ' '),
        )
    }

    @Test
    fun theSameVersion_orNone_showsNothing() {
        Settings(app).keepNewest(server, BuildConfig.VERSION_NAME, System.currentTimeMillis())
        assertFalse(home().card.isShown)
        Settings(app).keepNewest(server, null, System.currentTimeMillis())
        assertFalse(home().card.isShown)
    }

    /** What another server said isn't this one's: set up again elsewhere, the phone starts afresh. */
    @Test
    fun anotherServersAnswer_showsNothing() {
        Settings(app).keepNewest("https://other.example.com", "999.0.0", System.currentTimeMillis())
        assertFalse(home().card.isShown)
        assertEquals(0L, Settings(app).newestAsked)
    }

    /** A problem comes first: the card waits until the status is Ready again. */
    @Test
    fun aProblem_hidesIt_untilReady() {
        Settings(app).keepNewest(server, "999.0.0", System.currentTimeMillis())
        val home = home()
        home.showProblem(Clips.Outcome(false, "Can't reach clips.example.com. Check this phone's internet connection.", AppException("", AppException.Kind.UNREACHABLE)))
        assertFalse(home.card.isShown)
        home.showProblem(Clips.Outcome(false, "This version is too old for the server.", AppException("", AppException.Kind.TOO_OLD)))
        assertFalse(home.card.isShown)
        home.showOutcome(Clips.Outcome(true, "Sent 87 characters"), animate = false)
        assertTrue(home.card.isShown)
    }

    /** Too old for the server: Download update gets the version the server names, as the card would. */
    @Test
    fun tooOld_getsTheVersionTheServerNames() {
        assertEquals(Updates.downloadUrl("999.0.0"), tooOldDownload(JSONObject().put("android", "999.0.0")))
    }

    /** A server that names none (a build from source): the website's download page, as before. */
    @Test
    fun tooOld_withNoVersionNamed_getsTheWebsitesPage() {
        assertEquals("https://crosscopypaste.com/download", tooOldDownload(null))
    }

    /**
     * Opens the home screen on a server that finds this version too old but
     * still answers its status with [apps], and taps Download update: the
     * address it opens. The status is asked at once, and once.
     */
    private fun tooOldDownload(apps: JSONObject?): String {
        FakeKeystore.install()
        MainActivity.checkConnection = true
        try {
            FakeServer { r ->
                when (r.path) {
                    "/api/status" -> 200 to JSONObject().put("mode", "self-hosted").apply { if (apps != null) put("apps", apps) }
                    else -> 426 to JSONObject().put("error", "too old").put("update", true).put("min", "999.0.0")
                }
            }.use { server ->
                val code = SetupCode(server.url, "setup-token", ByteArray(32), "Pixel", System.currentTimeMillis() + 600_000)
                Settings(app).saveSetup(code, "tok", ByteArray(32), DeviceInfo("dev1", "Pixel"), server.ca)
                // Asked a minute ago: the 6 hours don't hold back a phone that's too old.
                Settings(app).keepNewest(server.url, null, System.currentTimeMillis() - 60_000)
                val home = Robolectric.buildActivity(MainActivity::class.java).setup().get()
                waitFor { server.requests.any { it.path == "/api/status" } }
                settle()
                assertEquals(listOf("/device", "/api/status"), server.requests.map { it.path })
                assertEquals("Update Cross Copy Paste", home.findViewById<TextView>(R.id.status_title).text.toString())
                assertFalse("the problem comes first", home.card.isShown)

                // Too old again, before anything went through: not asked again.
                home.showProblem(Clips.Outcome(false, "This version is too old for the server.", AppException("", AppException.Kind.TOO_OLD)))
                settle()
                assertEquals(1, server.requests.count { it.path == "/api/status" })

                home.findViewById<View>(R.id.status_action).performClick()
                return shadowOf(home).nextStartedActivity.dataString!!
            }
        } finally {
            MainActivity.checkConnection = false
        }
    }

    private fun waitFor(done: () -> Boolean) {
        val until = System.currentTimeMillis() + 10_000
        while (!done()) {
            if (System.currentTimeMillis() > until) throw AssertionError("timed out")
            shadowOf(Looper.getMainLooper()).idle()
            Thread.sleep(10)
        }
    }

    /** Waits until what the app is doing in the background is done: Clips does one thing at a time. */
    private fun settle() {
        var done = false
        Clips.run({ done = true }) { "" }
        waitFor { done }
        shadowOf(Looper.getMainLooper()).idle()
    }
}
