package com.crosscopypaste

import android.content.Context
import android.content.Intent
import android.os.Looper
import android.view.View
import android.widget.TextView
import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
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
import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/** A setup code can be somebody else's: the phone says where it goes, and asks before it joins. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class JoinTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Before
    fun setUp() {
        FakeKeystore.install()
        MainActivity.checkConnection = false
    }

    private fun code(url: String, seconds: Long = 600, ca: ByteArray? = null, token: String = "token") = "ccopy2-" + E2e.b64(
        JSONObject()
            .put("v", 2)
            .put("u", url)
            .put("t", token)
            .put("k", SECRET)
            .put("n", "My phone")
            .put("e", System.currentTimeMillis() / 1000 + seconds)
            .apply { if (ca != null) put("c", E2e.b64(ca)) }
            .toString()
            .toByteArray(),
    )

    /** Waits for what [Clips.run] was given so far: it runs one thing at a time, in order. */
    private fun drain() {
        val done = CountDownLatch(1)
        Clips.run({}) {
            done.countDown()
            ""
        }
        assertTrue(done.await(20, TimeUnit.SECONDS))
    }

    private fun open(code: String): JoinActivity =
        Robolectric.buildActivity(JoinActivity::class.java, Intent(app, JoinActivity::class.java).putExtra(JoinActivity.EXTRA_CODE, code)).setup().get()

    private fun JoinActivity.text(id: Int) = findViewById<TextView>(id).text.toString()

    private fun JoinActivity.shown(id: Int) = findViewById<View>(id).visibility == View.VISIBLE

    private fun signedIn(url: String, email: String?) = app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
        .putString("server_url", url).putString("device_token", "x").putString("content_key", "x").putString("cloud_email", email).commit()

    private fun pending(url: String, email: String?, ownCa: ByteArray? = null) =
        JoinActivity.Pending(SetupCode.parse(code(url))!!, "t", ByteArray(32), DeviceInfo("id", "My phone", account = email?.let { AccountInfo(it, "free", Limits(1, 3), 1, null) }), ownCa)

    /** The server's own certificate this phone keeps, as setting up saves it; none for null. */
    private fun savedCa(der: ByteArray?) = File(app.filesDir, "ca.crt").let { if (der == null) it.delete() else it.writeBytes(der) }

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

    /**
     * A code for the server this phone is on, with a certificate other than
     * the one it trusts there: whoever answers at that address could have made
     * it. It's asked about, as leaving for another server is.
     */
    @Test
    fun anotherCertificateForTheSameServer_isAsked() {
        val url = "https://192.168.1.10:8443"
        val mine = byteArrayOf(1, 2, 3)
        signedIn(url, null)
        savedCa(mine)
        val activity = open(code(url))
        assertFalse(activity.asksAccount(pending(url, null, mine.copyOf()))) // the one it trusts there
        assertFalse(activity.asksAccount(pending(url, null))) // the usual authorities were enough
        val theirs = pending(url, null, byteArrayOf(9, 9, 9))
        assertTrue(activity.asksAccount(theirs))
        activity.askAccount(theirs)
        assertTrue(activity.shown(R.id.account_view))
        assertEquals("Your own server", activity.text(R.id.join_account_email))
        assertEquals("192.168.1.10:8443", activity.text(R.id.join_account_host))
        // Why it asks, rather than "This phone leaves 192.168.1.10:8443".
        assertEquals("This server's certificate changed. Join only if you set it up again.", activity.text(R.id.join_leaves))
        // It trusted none of its own there: one now is new too.
        savedCa(null)
        assertTrue(activity.asksAccount(pending(url, null, mine)))
    }

    /** Another spelling of the Cloud's address isn't a server of somebody's own: the code isn't taken. */
    @Test
    fun theCloudsNameOnlyAsTheCloud() {
        for (url in listOf("https://www.crosscopypaste.com", "https://crosscopypaste.com:8443")) {
            val activity = open(code(url))
            assertTrue(url, activity.shown(R.id.result_view))
            assertEquals(app.getString(R.string.join_bad), activity.text(R.id.result_detail))
        }
    }

    /** What's kept while the question is up comes back whole. */
    @Test
    fun aPendingJoin_isKeptWhole() {
        val code = SetupCode("https://192.168.1.10:8443", "setup-token", ByteArray(32) { 1 }, "My phone", 1_800_000_000_000L, ByteArray(32) { 2 })
        val account = AccountInfo("ana@example.com", "free", Limits(16384, 3), 2, Limits(1 shl 20, 24))
        val p = JoinActivity.Pending(code, "own-token", ByteArray(32) { 3 }, DeviceInfo("dev1", "Pixel", "local", account, false, 16384), byteArrayOf(4, 5))
        val back = JoinActivity.Pending.from(p.json())!!
        assertEquals(listOf(code.url, code.token, code.name, code.expires), back.code.let { listOf(it.url, it.token, it.name, it.expires) })
        assertArrayEquals(code.secret, back.code.secret)
        assertArrayEquals(code.caSha256, back.code.caSha256)
        assertEquals("own-token", back.token)
        assertArrayEquals(p.key, back.key)
        assertEquals(p.device, back.device)
        assertArrayEquals(p.ownCa, back.ownCa)
        assertNull(JoinActivity.Pending.from("{}"))
    }

    /**
     * Android closed the app while the question was up: the phone is a device
     * there already, and the code is spent. Opening the link again (or the
     * screen being made again) brings the question back, and answering it
     * finishes the setup.
     */
    @Test
    fun theQuestionComesBack_afterTheAppWasClosed() {
        signedIn(CloudApi.CLOUD_URL, "ana@example.com")
        val link = code(CloudApi.CLOUD_URL)
        val account = AccountInfo("sam@example.com", "free", Limits(16384, 3), 1, null)
        val p = JoinActivity.Pending(SetupCode.parse(link)!!, "own-token", ByteArray(32) { 7 }, DeviceInfo("dev1", "My phone", account = account, clipBytes = 16384), null)
        Settings(app).pendingJoin = p.json()

        val activity = open(link)
        assertTrue(activity.shown(R.id.account_view))
        assertEquals("sam@example.com", activity.text(R.id.join_account_email))
        activity.findViewById<View>(R.id.join_account_go).performClick()
        assertTrue(activity.shown(R.id.result_view))
        val settings = Settings(app)
        assertEquals("sam@example.com", settings.account?.email)
        assertEquals(16384L, settings.clipBytes)
        assertNull(settings.pendingJoin) // answered: nothing is left to give up
    }

    /** The app started afresh instead, with a join nobody answered: its place on the account is given up. */
    @Test
    fun aJoinLeftUnanswered_givesItsPlaceUp() {
        FakeServer { 204 to "" }.use { server ->
            val code = SetupCode(server.url, "setup-token", ByteArray(32), "My phone", System.currentTimeMillis() + 600_000, server.caSha256)
            Settings(app).pendingJoin = JoinActivity.Pending(code, "own-token", ByteArray(32), DeviceInfo("dev1", "My phone"), null).json()
            assertNotNull(Settings(app).pendingJoin)
            Robolectric.buildActivity(MainActivity::class.java).setup()
            val until = System.currentTimeMillis() + 10_000
            while (server.requests.isEmpty() && System.currentTimeMillis() < until) Thread.sleep(20)
            val r = server.requests.single()
            assertEquals(listOf("DELETE", "/device", "own-token"), listOf(r.method, r.path, r.bearer))
            assertNull(Settings(app).pendingJoin)
        }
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

    /**
     * Connect was tapped, and the screen closed while it said "Connecting…".
     * The join is given up, even though the server can't be reached to hear
     * it: the same link again starts afresh, and doesn't set the phone up by
     * itself.
     */
    @Test
    fun aJoinLeftWhileConnecting_staysGivenUp() {
        val wrapped = CloudKeys.wrap(CloudKeys.hkdf(E2e.unb64(SECRET), "ccopy v2 setup"), ByteArray(32) { 5 })
        val answering = CountDownLatch(1)
        val server = FakeServer { r ->
            if (r.path == "/device/claim") {
                200 to JSONObject().put("id", "dev1").put("name", "My phone").put("token", "own-token").put("wrappedKey", E2e.b64(wrapped))
            } else {
                answering.await(20, TimeUnit.SECONDS)
                200 to JSONObject().put("id", "dev1").put("name", "My phone")
            }
        }
        try {
            val link = code(server.url, ca = server.caSha256)
            val screen = Robolectric.buildActivity(JoinActivity::class.java, Intent(app, JoinActivity::class.java).putExtra(JoinActivity.EXTRA_CODE, link)).setup()
            screen.get().findViewById<View>(R.id.connect).performClick()
            screen.get().finish()
            screen.pause().stop().destroy()
            answering.countDown()
            drain() // connected: the answer waits for the main thread
            server.close() // and now the server can't be reached
            shadowOf(Looper.getMainLooper()).idle()
            drain()
            assertEquals(listOf("/device/claim", "/device"), server.requests.map { it.path })
            assertNull(Settings(app).pendingJoin)

            val again = open(link)
            assertTrue(again.shown(R.id.confirm_view))
            assertFalse(Settings(app).isSetUp)
        } finally {
            runCatching { server.close() }
        }
    }

    /**
     * A second join screen opens with another code (pasted in the app) while
     * the first one asks its question (from a link, in another task): the
     * first one's place isn't given up under it, and its answer still works.
     */
    @Test
    fun aSecondJoinScreen_leavesTheFirstOnesQuestion() {
        FakeServer { 204 to "" }.use { server ->
            val link = code(server.url, ca = server.caSha256)
            val p = JoinActivity.Pending(SetupCode.parse(link)!!, "own-token", ByteArray(32) { 7 }, DeviceInfo("dev1", "My phone"), server.ca)
            val first = open(link)
            Settings(app).pendingJoin = p.json()
            first.askAccount(p)

            open(code("https://clips.example.com", token = "another-token"))
            drain()
            assertTrue(server.requests.isEmpty())
            assertEquals("own-token", Settings(app).pendingJoin?.let(JoinActivity.Pending::from)?.token)

            first.findViewById<View>(R.id.join_account_go).performClick()
            assertTrue(first.shown(R.id.result_view))
            assertEquals(server.url, Settings(app).serverUrl)
            assertNull(Settings(app).pendingJoin)
        }
    }

    private companion object {
        const val SECRET = "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA"
    }
}
