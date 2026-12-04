package com.crosscopypaste

import android.content.Context
import android.content.Intent
import android.os.Looper
import android.view.View
import android.widget.TextView
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** A setup code can be somebody else's: the phone says where it goes, and asks before it joins. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class JoinTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    private fun code(url: String, seconds: Long = 600) = "ccopy2-" + E2e.b64(
        JSONObject()
            .put("v", 2)
            .put("u", url)
            .put("t", "token")
            .put("k", "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
            .put("n", "My phone")
            .put("e", System.currentTimeMillis() / 1000 + seconds)
            .toString()
            .toByteArray(),
    )

    private fun open(code: String): JoinActivity =
        Robolectric.buildActivity(JoinActivity::class.java, Intent(app, JoinActivity::class.java).putExtra(JoinActivity.EXTRA_CODE, code)).setup().get()

    private fun JoinActivity.text(id: Int) = findViewById<TextView>(id).text.toString()

    private fun JoinActivity.shown(id: Int) = findViewById<View>(id).visibility == View.VISIBLE

    private fun signedIn(url: String, email: String?) = app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
        .putString("server_url", url).putString("device_token", "x").putString("content_key", "x").putString("cloud_email", email).commit()

    private fun pending(url: String, email: String?) =
        JoinActivity.Pending(SetupCode.parse(code(url))!!, "t", ByteArray(32), DeviceInfo("id", "My phone", account = email?.let { AccountInfo(it, "free", Limits(1, 3), 1, null) }), null)

    @Test
    fun showsTheWholeAddress() {
        val long = "crosscopypaste.com.account-security-check.example-of-a-long-name.net"
        val activity = open(code("https://$long"))
        assertTrue(activity.shown(R.id.confirm_view))
        assertEquals(long, activity.text(R.id.join_host))
        assertEquals("My phone", activity.text(R.id.join_name))
        assertEquals(null, activity.findViewById<TextView>(R.id.join_host).ellipsize)
    }

    @Test
    fun asksWhoseAccountItIs() {
        signedIn(CloudApi.CLOUD_URL, "ana@example.com")
        val activity = open(code(CloudApi.CLOUD_URL))
        assertTrue(activity.asksAccount(pending(CloudApi.CLOUD_URL, "sam@example.com")))
        assertFalse(activity.asksAccount(pending(CloudApi.CLOUD_URL, "ana@example.com"))) // the account it's on
        assertTrue(activity.asksAccount(pending("https://clips.example.com", null))) // leaves the Cloud

        activity.askAccount(pending(CloudApi.CLOUD_URL, "sam@example.com"))
        assertTrue(activity.shown(R.id.account_view))
        assertFalse(activity.shown(R.id.confirm_view))
        assertEquals("sam@example.com", activity.text(R.id.join_account_email))
        assertEquals("This phone leaves ana@example.com.", activity.text(R.id.join_leaves))
        // Nothing has changed yet.
        assertEquals("ana@example.com", Settings(app).account?.email)
        activity.findViewById<View>(R.id.join_account_cancel).performClick()
        assertTrue(activity.isFinishing)
        assertEquals("ana@example.com", Settings(app).account?.email)
    }

    @Test
    fun anotherServerCantNameAnAccount() {
        signedIn("https://old.example.com", null)
        val activity = open(code("https://clips.example.com"))
        val p = pending("https://clips.example.com", "ana@example.com")
        assertTrue(activity.asksAccount(p))
        activity.askAccount(p)
        assertEquals("Your own server", activity.text(R.id.join_account_email))
        assertEquals("clips.example.com", activity.text(R.id.join_account_host))
        assertEquals("This phone leaves old.example.com.", activity.text(R.id.join_leaves))
    }

    @Test
    fun aNewPhoneOnAnOwnServerIsntAskedTwice() {
        val activity = open(code("https://clips.example.com"))
        assertFalse(activity.asksAccount(pending("https://clips.example.com", null)))
        assertTrue(activity.asksAccount(pending(CloudApi.CLOUD_URL, "sam@example.com")))
    }

    @Test
    fun aCodeThatExpiresOnScreenDoesntConnect() {
        val activity = open(code("https://clips.example.com", seconds = 2))
        assertTrue(activity.shown(R.id.confirm_view))
        Thread.sleep(2100)
        activity.findViewById<View>(R.id.connect).performClick()
        shadowOf(Looper.getMainLooper()).idle()
        assertTrue(activity.shown(R.id.result_view))
        assertEquals(app.getString(R.string.join_expired), activity.text(R.id.result_detail))
    }

    /** The screen is made again while the question is up (dark mode switched on, say): it stays. */
    @Test
    fun theQuestionStays() {
        signedIn(CloudApi.CLOUD_URL, "ana@example.com")
        val c = Robolectric.buildActivity(JoinActivity::class.java, Intent(app, JoinActivity::class.java).putExtra(JoinActivity.EXTRA_CODE, code(CloudApi.CLOUD_URL))).setup()
        c.get().askAccount(pending(CloudApi.CLOUD_URL, "sam@example.com"))
        val again = c.recreate().get()
        assertTrue(again.shown(R.id.account_view))
        assertEquals("sam@example.com", again.text(R.id.join_account_email))
    }
}
