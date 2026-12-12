package com.crosscopypaste

import android.content.Context
import android.view.View
import android.widget.TextView
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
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
}
