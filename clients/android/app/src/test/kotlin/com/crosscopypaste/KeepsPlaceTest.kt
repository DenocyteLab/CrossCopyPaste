package com.crosscopypaste

import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.os.Bundle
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

/** Screens that Android makes again (dark mode switched on, or while the person reads the emailed code) stay where they were. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class KeepsPlaceTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    private fun cloud(mode: String) = Robolectric.buildActivity(CloudActivity::class.java, Intent(app, CloudActivity::class.java).putExtra(CloudActivity.EXTRA_MODE, mode)).setup()

    private fun CloudActivity.shown(id: Int) = findViewById<View>(id).visibility == View.VISIBLE

    @Test
    fun creatingAnAccount() {
        val c = cloud(CloudActivity.MODE_SIGN_UP)
        c.get().apply {
            email = "ana@example.com"
            code = "4829"
            attempt = "the-newest-attempt"
            show(CloudActivity.Step.CODE)
        }
        val again = c.recreate().get()
        assertTrue(again.shown(R.id.signup_code_view))
        assertEquals("ana@example.com", again.email)
        assertEquals("4829", again.code)
        assertEquals("the-newest-attempt", again.attempt)
        assertTrue(again.findViewById<TextView>(R.id.code_sent_to).text.contains("ana@example.com"))
    }

    @Test
    fun aPasskeyThatCantUnlock() {
        val c = cloud(CloudActivity.MODE_SIGN_IN)
        c.get().apply {
            unlocking = PasskeySignIn.Unlock("ana@example.com", "token", "AQID", "Galaxy S23")
            show(CloudActivity.Step.UNLOCK)
        }
        val again = c.recreate().get()
        assertTrue(again.shown(R.id.unlock_view))
        val u = again.unlocking!!
        assertEquals("ana@example.com|token|AQID|Galaxy S23", listOf(u.email, u.token, u.credentialId, u.name).joinToString("|"))
    }

    @Test
    fun settingUpWithAnOwnServer() {
        val c = Robolectric.buildActivity(MainActivity::class.java).setup()
        c.get().findViewById<View>(R.id.welcome_own_server).performClick()
        val again = c.recreate().get()
        assertEquals(View.VISIBLE, again.findViewById<View>(R.id.setup_view).visibility)
    }

    /** What was shared is sent once. */
    @Test
    fun sharingIsntDoneTwice() {
        val intent = Intent(app, SendActivity::class.java).setAction(Intent.ACTION_SEND).putExtra(Intent.EXTRA_TEXT, "hi")
        val first = Robolectric.buildActivity(SendActivity::class.java, intent).create()
        assertFalse(first.get().isFinishing)
        assertTrue(Robolectric.buildActivity(SendActivity::class.java, intent).create(Bundle()).get().isFinishing)
        assertTrue(Robolectric.buildActivity(ClipboardReceiveActivity::class.java).create(Bundle()).get().isFinishing)
        assertEquals(null, app.getSystemService(ClipboardManager::class.java).primaryClip)
    }

    /** The site's links open this app (checked with assetlinks.json), and only those two. */
    @Test
    fun linksOpenTheApp() {
        val pm = app.packageManager
        fun opens(link: String) = pm.queryIntentActivities(Intent(Intent.ACTION_VIEW, android.net.Uri.parse(link)).addCategory(Intent.CATEGORY_BROWSABLE).addCategory(Intent.CATEGORY_DEFAULT), 0).map { it.activityInfo.name.substringAfterLast('.') }
        assertEquals(listOf("JoinActivity"), opens("https://crosscopypaste.com/join#ccopy2-x"))
        assertEquals(listOf("UnlockActivity"), opens("https://crosscopypaste.com/approve#x"))
        assertEquals(listOf("JoinActivity"), opens("ccopy://setup#ccopy2-x"))
        assertEquals(emptyList<String>(), opens("https://crosscopypaste.com/"))
        assertEquals(emptyList<String>(), opens("https://evil.example/join#ccopy2-x"))
    }
}
