package com.crosscopypaste

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.os.Looper
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.view.accessibility.AccessibilityNodeInfo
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
import org.robolectric.shadows.ShadowToast
import java.time.Duration
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/** The send card: Sending…, then how it went, then back to the app the text came from. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class SendCardTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val loop get() = shadowOf(Looper.getMainLooper())

    @Before
    fun setUp() {
        FakeKeystore.install()
        SendActivity.animate = false
    }

    @After
    fun animateAgain() {
        SendActivity.animate = true
    }

    /** This phone, set up with [server]. */
    private fun setUpWith(server: FakeServer) {
        val code = SetupCode(server.url, "setup-token", ByteArray(32), "Pixel", System.currentTimeMillis() + 600_000)
        Settings(app).saveSetup(code, "tok", ByteArray(32), DeviceInfo("dev1", "Pixel"), server.ca)
    }

    /** [text] shared from another app, or selected in one ([Intent.ACTION_PROCESS_TEXT]). */
    private fun share(text: String?, action: String = Intent.ACTION_SEND): SendActivity {
        val intent = Intent(action).setClass(app, SendActivity::class.java).setType("text/plain")
        if (text != null) intent.putExtra(if (action == Intent.ACTION_SEND) Intent.EXTRA_TEXT else Intent.EXTRA_PROCESS_TEXT, text)
        return Robolectric.buildActivity(SendActivity::class.java, intent).setup().get()
    }

    private val SendActivity.cardTitle: String get() = findViewById<TextView>(R.id.send_title).text.toString()
    private val SendActivity.detail: TextView get() = findViewById(R.id.send_detail)

    private fun SendActivity.shows(id: Int): Boolean = findViewById<View>(id).isShown

    /** Waits for the send to end, in real time. Android's clock, which the card closes by, stands still meanwhile. */
    private fun waitFor(done: () -> Boolean) {
        val until = System.currentTimeMillis() + 10_000
        while (!done()) {
            if (System.currentTimeMillis() > until) throw AssertionError("timed out")
            loop.idle()
            Thread.sleep(10)
        }
    }

    @Test
    fun sent_closesAfter1_5Seconds() {
        val answer = CountDownLatch(1)
        FakeServer {
            answer.await(10, TimeUnit.SECONDS)
            200 to JSONObject()
        }.use { server ->
            setUpWith(server)
            val send = share("Hello, world")
            assertEquals("Sending…", send.cardTitle)
            assertTrue(send.shows(R.id.send_spinner))
            answer.countDown()
            waitFor { send.cardTitle != "Sending…" }
            assertEquals("Sent 12 characters", send.cardTitle)
            assertTrue(send.shows(R.id.send_check))
            assertFalse(send.shows(R.id.send_spinner))
            assertFalse(send.detail.isShown)
            loop.idleFor(Duration.ofMillis(1499))
            assertFalse(send.isFinishing)
            loop.idleFor(Duration.ofMillis(1))
            assertTrue(send.isFinishing)
            assertEquals(listOf("/clip"), server.requests.map { it.path })
        }
    }

    /** A problem stays longer, worded as on the home screen: what's wrong, then what to do. */
    @Test
    fun aProblem_staysFor4Seconds() {
        val answer = CountDownLatch(1)
        FakeServer {
            answer.await(10, TimeUnit.SECONDS)
            401 to JSONObject().put("error", "unauthorized")
        }.use { server ->
            setUpWith(server)
            val send = share("Hello")
            answer.countDown()
            waitFor { send.cardTitle != "Sending…" }
            assertEquals("This phone was removed", send.cardTitle)
            assertEquals("It was revoked in the web UI, or the secret was changed. Set it up again to keep using it.", send.detail.text.toString())
            assertTrue(send.shows(R.id.send_alert))
            assertFalse(send.shows(R.id.send_check))
            loop.idleFor(Duration.ofMillis(3999))
            assertFalse(send.isFinishing)
            loop.idleFor(Duration.ofMillis(1))
            assertTrue(send.isFinishing)
        }
    }

    /**
     * Back while sending hides the card, but it stays in front until the send
     * ends, so that how it went shows as a toast: a failure too, which Android
     * would drop once the app is in the background. Then it closes.
     */
    @Test
    fun backWhileSending_hidesTheCard_untilItsDone() {
        val answer = CountDownLatch(1)
        FakeServer {
            answer.await(10, TimeUnit.SECONDS)
            401 to JSONObject().put("error", "unauthorized")
        }.use { server ->
            setUpWith(server)
            val send = share("Hello")
            @Suppress("DEPRECATION")
            send.onBackPressed()
            assertFalse(send.isFinishing)
            assertFalse(send.shows(R.id.send_root))
            answer.countDown()
            waitFor { send.isFinishing }
            assertEquals(
                "This phone was removed. It was revoked in the web UI, or the secret was changed. Set it up again to keep using it.",
                ShadowToast.getTextOfLatestToast(),
            )
        }
    }

    /** Back again while it's hidden closes it at once: the send goes on, and how it went shows as a toast, best effort. */
    @Test
    fun backTwice_closesAtOnce() {
        val answer = CountDownLatch(1)
        FakeServer {
            answer.await(10, TimeUnit.SECONDS)
            200 to JSONObject()
        }.use { server ->
            setUpWith(server)
            val send = share("Hello")
            @Suppress("DEPRECATION")
            send.onBackPressed()
            assertFalse(send.isFinishing)
            @Suppress("DEPRECATION")
            send.onBackPressed()
            assertTrue(send.isFinishing)
            answer.countDown()
            waitFor { ShadowToast.getTextOfLatestToast() != null }
            assertEquals("Sent 5 characters", ShadowToast.getTextOfLatestToast())
            assertEquals(listOf("/clip"), server.requests.map { it.path })
        }
    }

    /** With no send under way (it's done, or there was nothing to send), Back closes it as before. */
    @Test
    fun backWithNoSendUnderWay_closesIt() {
        val nothing = share(null)
        @Suppress("DEPRECATION")
        nothing.onBackPressed()
        assertTrue(nothing.isFinishing)
        FakeServer { 200 to JSONObject() }.use { server ->
            setUpWith(server)
            val send = share("Hello")
            waitFor { send.cardTitle != "Sending…" }
            @Suppress("DEPRECATION")
            send.onBackPressed()
            assertTrue(send.isFinishing)
        }
    }

    /**
     * A tap on the card opens the app in its own task and closes the card at
     * once; the send goes on, and how it went shows as a toast. TalkBack says
     * what the tap does.
     */
    @Test
    fun aTap_opensTheApp() {
        val answer = CountDownLatch(1)
        FakeServer {
            answer.await(10, TimeUnit.SECONDS)
            200 to JSONObject()
        }.use { server ->
            setUpWith(server)
            val send = share("Hello")
            val card = send.findViewById<View>(R.id.send_card)
            val tap = card.createAccessibilityNodeInfo().actionList.single { it.id == AccessibilityNodeInfo.ACTION_CLICK }
            assertEquals("Open Cross Copy Paste", tap.label)
            assertEquals("Sending…", send.cardTitle)
            card.performClick()
            assertTrue(send.isFinishing)
            val opened = shadowOf(send).nextStartedActivity
            assertEquals(MainActivity::class.java.name, opened.component?.className)
            assertTrue(opened.flags and Intent.FLAG_ACTIVITY_NEW_TASK != 0)
            answer.countDown()
            waitFor { ShadowToast.getTextOfLatestToast() != null }
            assertEquals("Sent 5 characters", ShadowToast.getTextOfLatestToast())
        }
    }

    /** Text selection gets "cancelled" back: the selected text stays as it is. */
    @Test
    fun selectedText_staysAsItIs() {
        FakeServer { 200 to JSONObject() }.use { server ->
            setUpWith(server)
            val send = share("Hello", Intent.ACTION_PROCESS_TEXT)
            waitFor { send.cardTitle != "Sending…" }
            assertEquals("Sent 5 characters", send.cardTitle)
            loop.idleFor(Duration.ofMillis(SendActivity.SENT_MS.toLong()))
            assertTrue(send.isFinishing)
            assertEquals(Activity.RESULT_CANCELED, shadowOf(send).resultCode)
            assertNull(shadowOf(send).resultIntent)
        }
    }

    /**
     * Nothing shared: said on the card, as the toast said it. The window is
     * only as tall as the card, at the bottom, and lets taps elsewhere through.
     */
    @Test
    fun nothingToSend_andTheWindow() {
        val send = share(null)
        assertEquals("Nothing to send", send.cardTitle)
        assertTrue(send.shows(R.id.send_alert))
        assertFalse(send.detail.isShown)
        val window = send.window.attributes
        assertEquals(ViewGroup.LayoutParams.WRAP_CONTENT, window.height)
        assertEquals(Gravity.BOTTOM, window.gravity)
        assertTrue(window.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL != 0)
        assertTrue("an app's own window, not an overlay", window.type < WindowManager.LayoutParams.FIRST_SYSTEM_WINDOW)
    }
}
