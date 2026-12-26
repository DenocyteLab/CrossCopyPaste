package com.crosscopypaste

import android.content.Context
import android.content.Intent
import android.os.Looper
import android.view.View
import android.widget.Button
import android.widget.EditText
import android.widget.TextView
import org.json.JSONObject
import org.junit.After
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
import java.util.concurrent.CountDownLatch
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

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

    @After
    fun theCloudAgain() {
        CloudActivity.api = { CloudApi() }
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
            shadowOf(Looper.getMainLooper()).idle()
            Thread.sleep(20)
        }
    }

    /** Waits until [Clips]' one worker has done everything asked of it before now. */
    private fun drainWorker() {
        val idle = CountDownLatch(1)
        Clips.run({}) {
            idle.countDown()
            ""
        }
        assertTrue("the worker is stuck", idle.await(10, TimeUnit.SECONDS))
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
        assertEquals(listOf("waiting-token"), Settings(app).pendingUnlocks)
        assertEquals("https://clips.example.com", Settings(app).serverUrl)
    }

    /** The app was closed while it waited: at the next start, its place on the account is given up. */
    @Test
    fun aPasskeyLeftWaiting_givesItsPlaceUp() {
        FakeServer { 204 to "" }.use { server ->
            Settings(app).keepPendingUnlock("waiting-token")
            CloudActivity.releaseLeftOver(app, CloudApi(server.client()))
            drainWorker()
            val r = server.requests.single()
            assertEquals(listOf("DELETE", "/device", "waiting-token"), listOf(r.method, r.path, r.bearer))
            assertTrue(Settings(app).pendingUnlocks.isEmpty())
        }
    }

    /**
     * Unlocked: saved, and no longer left waiting, in the same write, so the
     * next start never signs it out. Another left waiting (its sign-out
     * failed) stays, to be given up then.
     */
    @Test
    fun unlocked_isNoLongerLeftWaiting() {
        val settings = Settings(app)
        settings.keepPendingUnlock("unlocked-token")
        settings.saveCloud(CloudSession("Pixel", "unlocked-token", ByteArray(32)), "ana@example.com")
        assertTrue(settings.pendingUnlocks.isEmpty())
        assertTrue(settings.isOwnToken("unlocked-token"))

        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit().clear().commit()
        settings.keepPendingUnlock("older-token")
        settings.saveCloud(CloudSession("Pixel", "cloud-token", ByteArray(32)), "ana@example.com")
        assertEquals(listOf("older-token"), settings.pendingUnlocks)
    }

    /** Left waiting, yet this phone's own device by now (killed as it unlocked, say): never signed out at the next start. */
    @Test
    fun aPasskeyLeftWaiting_thatThisPhoneIsNow_staysSignedIn() {
        FakeServer { 204 to "" }.use { server ->
            val settings = Settings(app)
            settings.saveCloud(CloudSession("Pixel", "cloud-token", ByteArray(32)), "ana@example.com")
            settings.keepPendingUnlock("cloud-token")
            CloudActivity.releaseLeftOver(app, CloudApi(server.client()))
            drainWorker()
            assertTrue(server.requests.isEmpty())
            assertTrue(settings.pendingUnlocks.isEmpty())
            assertTrue(settings.isOwnToken("cloud-token"))
        }
    }

    /**
     * Back while "Unlocking…" does nothing, and closing the screen then
     * doesn't sign out what the unlock may save (had it worked, this phone
     * would have had neither setup). Only once it failed is the place given up.
     */
    @Test
    fun backWhileUnlocking_doesNothing() {
        val answer = CountDownLatch(1)
        FakeServer { r ->
            if (r.path == "/device") return@FakeServer 204 to ""
            answer.await(10, TimeUnit.SECONDS)
            500 to JSONObject().put("error", "not now")
        }.use { server ->
            CloudActivity.api = { CloudApi(server.client()) }
            setUpWith("https://clips.example.com")
            val screen = Robolectric.buildActivity(CloudActivity::class.java, Intent(app, CloudActivity::class.java).putExtra(CloudActivity.EXTRA_MODE, CloudActivity.MODE_SIGN_IN)).setup()
            val signIn = screen.get()
            signIn.unlocking = PasskeySignIn.Unlock("ana@example.com", "unlocking-token", "AQID", "Pixel")
            signIn.show(CloudActivity.Step.UNLOCK)
            signIn.findViewById<EditText>(R.id.unlock_password).setText("Correct horse 7")
            signIn.findViewById<View>(R.id.unlock_go).performClick()
            waitFor { server.requests.isNotEmpty() }
            assertEquals("Unlocking…", signIn.findViewById<Button>(R.id.unlock_go).text.toString())

            @Suppress("DEPRECATION")
            signIn.onBackPressed()
            signIn.findViewById<View>(R.id.back).performClick()
            assertFalse(signIn.isFinishing)
            assertTrue(signIn.findViewById<View>(R.id.unlock_view).isShown)
            assertEquals("unlocking-token", signIn.unlocking?.token)

            // Closed all the same (from Recents, say): nothing is signed out behind the unlock.
            signIn.finish()
            screen.pause().stop().destroy()
            var behindIt: List<String>? = null
            Clips.run({}) {
                behindIt = server.requests.map { it.path }
                ""
            }
            answer.countDown()
            waitFor { behindIt != null }
            assertEquals(listOf("/api/login/start"), behindIt)

            // It failed: now its place is given up, and the setup this phone had stays.
            waitFor { Settings(app).pendingUnlocks.isEmpty() }
            val r = server.requests.last()
            assertEquals(listOf("DELETE", "/device", "unlocking-token"), listOf(r.method, r.path, r.bearer))
            assertEquals("https://clips.example.com", Settings(app).serverUrl)
        }
    }

    /**
     * Left: kept as left waiting until the Cloud has signed it out, or says
     * it's gone (401), so that a sign-out cut short is tried again at the next
     * start. The screen is back to signing in at once.
     */
    @Test
    fun leavingTheUnlock_forgetsItOnlyOnceSignedOut() {
        val answers = LinkedBlockingQueue(listOf(500, 401))
        FakeServer { answers.take() to JSONObject() }.use { server ->
            CloudActivity.api = { CloudApi(server.client()) }
            val signIn = signIn()
            signIn.unlocking = PasskeySignIn.Unlock("ana@example.com", "left-token", "AQID", "Pixel")
            signIn.show(CloudActivity.Step.UNLOCK)
            @Suppress("DEPRECATION")
            signIn.onBackPressed()
            assertNull(signIn.unlocking)
            assertFalse(signIn.findViewById<View>(R.id.unlock_view).isShown)
            drainWorker()
            assertEquals("the Cloud couldn't: kept", listOf("left-token"), Settings(app).pendingUnlocks)

            CloudActivity.releaseLeftOver(app)
            drainWorker()
            assertTrue(Settings(app).pendingUnlocks.isEmpty())
            assertEquals(listOf("left-token", "left-token"), server.requests.map { it.bearer })
        }
    }

    /**
     * A passkey's sign-in left, and its sign-out failed; then another waits
     * for the password. Both are kept: the first is given up at the next
     * start, and the second stays while the screen asks for it.
     */
    @Test
    fun aSecondPasskeyWaiting_keepsTheFirstToGiveUp() {
        val answers = LinkedBlockingQueue(listOf(500, 204))
        FakeServer { answers.take() to "" }.use { server ->
            CloudActivity.api = { CloudApi(server.client()) }
            val signIn = signIn()
            signIn.unlocking = PasskeySignIn.Unlock("ana@example.com", "first-token", "AQID", "Pixel")
            signIn.show(CloudActivity.Step.UNLOCK)
            @Suppress("DEPRECATION")
            signIn.onBackPressed()
            drainWorker()
            assertEquals(listOf("first-token"), Settings(app).pendingUnlocks)

            signIn.unlocking = PasskeySignIn.Unlock("ana@example.com", "second-token", "AQID", "Pixel")
            signIn.show(CloudActivity.Step.UNLOCK)
            assertEquals(listOf("first-token", "second-token"), Settings(app).pendingUnlocks)

            CloudActivity.releaseLeftOver(app)
            drainWorker()
            assertEquals(listOf("second-token"), Settings(app).pendingUnlocks)
            assertEquals(listOf("first-token", "first-token"), server.requests.map { it.bearer })
        }
    }

    /**
     * A passkey's sign-in that wants the password, answered after its screen
     * closed: kept until it's signed out, so that a failed sign-out is tried
     * again at the next start.
     */
    @Test
    fun aPasskeyAnsweredAfterItsScreenClosed_isKeptUntilSignedOut() {
        val answers = LinkedBlockingQueue(listOf(500, 204))
        FakeServer { answers.take() to "" }.use { server ->
            CloudActivity.api = { CloudApi(server.client()) }
            val screen = Robolectric.buildActivity(CloudActivity::class.java, Intent(app, CloudActivity::class.java).putExtra(CloudActivity.EXTRA_MODE, CloudActivity.MODE_SIGN_IN)).setup()
            screen.get().finish()
            screen.pause().stop().destroy()
            CloudActivity.askForPassword(Settings(app), PasskeySignIn.Unlock("ana@example.com", "late-token", "AQID", "Pixel"))
            drainWorker()
            assertEquals("the Cloud couldn't: kept", listOf("late-token"), Settings(app).pendingUnlocks)

            CloudActivity.releaseLeftOver(app)
            drainWorker()
            assertTrue(Settings(app).pendingUnlocks.isEmpty())
            assertEquals(listOf("late-token", "late-token"), server.requests.map { it.bearer })
        }
    }
}
