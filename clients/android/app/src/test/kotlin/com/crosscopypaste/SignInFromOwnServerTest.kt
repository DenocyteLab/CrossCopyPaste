package com.crosscopypaste

import android.content.Context
import android.content.Intent
import android.view.View
import android.widget.TextView
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/**
 * A phone set up with its own server signs in to Cross Copy Paste Cloud
 * instead: offered on the home screen, and the setup it has stays until the
 * sign-in is done, when its server is told.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class SignInFromOwnServerTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Before
    fun setUp() {
        FakeKeystore.install()
        MainActivity.checkConnection = false
    }

    /** Set up with [url]; the token and key are placeholders (nothing here asks the server). */
    private fun setUpWith(url: String) {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", url)
            .putString("device_token", "placeholder")
            .putString("content_key", "placeholder")
            .putString("device_name", "Android phone")
            .commit()
    }

    private fun signIn(): CloudActivity =
        Robolectric.buildActivity(CloudActivity::class.java, Intent(app, CloudActivity::class.java).putExtra(CloudActivity.EXTRA_MODE, CloudActivity.MODE_SIGN_IN)).setup().get()

    private fun waitFor(done: () -> Boolean) {
        val until = System.currentTimeMillis() + 10_000
        while (!done()) {
            if (System.currentTimeMillis() > until) throw AssertionError("timed out")
            Thread.sleep(20)
        }
    }

    @Test
    fun home_offersTheCloud_onYourOwnServerOnly() {
        setUpWith("https://clips.example.com")
        val home = Robolectric.buildActivity(MainActivity::class.java).setup().get()
        assertTrue(home.findViewById<View>(R.id.cloud_instead_row).isShown)
        home.findViewById<View>(R.id.cloud_sign_in).performClick()
        val opened = shadowOf(home).nextStartedActivity
        assertEquals(CloudActivity::class.java.name, opened.component?.className)
        assertEquals(CloudActivity.MODE_SIGN_IN, opened.getStringExtra(CloudActivity.EXTRA_MODE))

        setUpWith(CloudApi.CLOUD_URL)
        assertFalse(Robolectric.buildActivity(MainActivity::class.java).setup().get().findViewById<View>(R.id.cloud_instead_row).isShown)
    }

    /** It says which server the phone leaves, in place of "Use your own server"; Back goes home with the setup as it was. */
    @Test
    fun signIn_saysWhatThePhoneLeaves_andBackKeepsTheSetup() {
        setUpWith("https://clips.example.com")
        val signIn = signIn()
        assertFalse(signIn.findViewById<View>(R.id.own_server).isShown)
        val line = signIn.findViewById<TextView>(R.id.leaves_server)
        assertTrue(line.isShown)
        assertEquals("This phone leaves clips.example.com.", line.text.toString())
        assertTrue(signIn.findViewById<View>(R.id.signin_to_signup).isShown)
        @Suppress("DEPRECATION")
        signIn.onBackPressed()
        assertTrue(signIn.isFinishing)
        assertEquals("https://clips.example.com", Settings(app).serverUrl)
        assertTrue(Settings(app).isSetUp)
    }

    /** Not set up yet (from the welcome): your own server is offered as before. */
    @Test
    fun signIn_fromTheWelcome_offersYourOwnServer() {
        val signIn = signIn()
        assertTrue(signIn.findViewById<View>(R.id.own_server).isShown)
        assertFalse(signIn.findViewById<View>(R.id.leaves_server).isShown)
    }

    /** Signed in: the server it was set up with is told (its device removed, with its own token), and its certificate is forgotten. */
    @Test
    fun signedIn_theOldServerIsTold() {
        FakeServer { 204 to "" }.use { server ->
            val settings = Settings(app)
            val code = SetupCode(server.url, "setup-token", ByteArray(32), "Pixel", System.currentTimeMillis() + 600_000)
            settings.saveSetup(code, "own-token", ByteArray(32), DeviceInfo("dev1", "Pixel"), server.ca)
            assertTrue(settings.trustsAlready(server.ca))
            settings.saveCloud(CloudSession("Pixel", "cloud-token", ByteArray(32)), "ana@example.com")
            waitFor { server.requests.isNotEmpty() }
            val r = server.requests.single()
            assertEquals(listOf("DELETE", "/device", "own-token"), listOf(r.method, r.path, r.bearer))
            assertTrue(settings.isCloud)
            assertFalse("the certificate kept for it is gone", settings.trustsAlready(server.ca))
        }
    }

    /** A passkey's sign-in waiting for the password leaves the setup as it is, and is kept, so it can be given up. */
    @Test
    fun aPasskeyWaitingForThePassword_keepsTheSetup() {
        setUpWith("https://clips.example.com")
        val signIn = signIn()
        signIn.unlocking = PasskeySignIn.Unlock("ana@example.com", "waiting-token", "AQID", "Pixel")
        signIn.show(CloudActivity.Step.UNLOCK)
        assertEquals("waiting-token", Settings(app).pendingUnlock)
        assertEquals("https://clips.example.com", Settings(app).serverUrl)
    }

    /** The app was closed while it waited: at the next start, its place on the account is given up. */
    @Test
    fun aPasskeyLeftWaiting_givesItsPlaceUp() {
        FakeServer { 204 to "" }.use { server ->
            Settings(app).pendingUnlock = "waiting-token"
            CloudActivity.releaseLeftOver(app, CloudApi(server.client()))
            assertNull(Settings(app).pendingUnlock)
            waitFor { server.requests.isNotEmpty() }
            val r = server.requests.single()
            assertEquals(listOf("DELETE", "/device", "waiting-token"), listOf(r.method, r.path, r.bearer))
        }
    }
}
