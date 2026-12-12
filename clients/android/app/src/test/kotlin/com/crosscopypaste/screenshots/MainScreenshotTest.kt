package com.crosscopypaste.screenshots

import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Path
import com.github.takahirom.roborazzi.captureRoboImage
import com.github.takahirom.roborazzi.captureScreenRoboImage
import com.crosscopypaste.AccountInfo
import com.crosscopypaste.AppException
import com.crosscopypaste.BuildConfig
import com.crosscopypaste.Clips
import com.crosscopypaste.CloudApi
import com.crosscopypaste.DeviceInfo
import com.crosscopypaste.E2e
import com.crosscopypaste.Integration
import com.crosscopypaste.JoinActivity
import com.crosscopypaste.LastClip
import com.crosscopypaste.Limits
import com.crosscopypaste.MainActivity
import com.crosscopypaste.PhoneUnlock
import com.crosscopypaste.R
import com.crosscopypaste.Settings
import com.crosscopypaste.SetupCode
import com.crosscopypaste.UnlockActivity
import org.json.JSONObject
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.Shadows.shadowOf
import org.robolectric.shadows.ShadowAlertDialog

/**
 * The app's screens, rendered on the JVM. Record with
 * `./gradlew recordRoborazziDebug`; images land in src/test/screenshots.
 * Robolectric draws the AOSP version of the system theme, so colours differ a
 * little from a phone with Material You.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w412dp-h1800dp-xxhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MainScreenshotTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    /** "Use your own server" from the welcome: the setup steps. */
    @Test
    fun firstRun_light() = capture("main_first_run_light", ownServer = true)

    @Test
    @Config(qualifiers = "+night")
    fun firstRun_dark() = capture("main_first_run_dark", ownServer = true)

    @Test
    fun home_light() {
        setUp(via = "local") // set up at the server's home address
        capture("main_home_light")
    }

    @Test
    @Config(qualifiers = "+night")
    fun home_dark() {
        setUp()
        capture("main_home_dark")
    }

    /** A newer version is out (the copy from the website): a card under the status. */
    @Test
    @Config(qualifiers = "+night")
    fun update_dark() {
        setUp()
        newerVersion()
        capture("main_update_dark")
    }

    @Test
    fun update_light() {
        setUp()
        newerVersion()
        capture("main_update_light")
    }

    /** The server names the version after this one, as it would the day it's released. */
    private fun newerVersion() {
        val (x, y, z) = BuildConfig.VERSION_NAME.split('.')
        Settings(app).keepNewest("https://clips.example.com", "$x.$y.${z.toInt() + 1}", System.currentTimeMillis())
    }

    /** Sending: a spinner on the Send tile; the status line stays as it is. */
    @Test
    @Config(qualifiers = "+night")
    fun sending_dark() {
        setUp()
        capture("main_sending_dark") { it.setBusy(MainActivity.Busy.SEND, animate = false) }
    }

    /** Sent: a snackbar for a few seconds, and Last clip says this phone sent it. */
    @Test
    @Config(qualifiers = "+night")
    fun sent_dark() {
        setUp()
        Settings(app).lastClip = LastClip(sent = true, from = null, fromApp = null, chars = 87, at = System.currentTimeMillis())
        capture("main_sent_dark") { it.showOutcome(Clips.Outcome(true, "Sent 87 characters"), animate = false) }
    }

    /** The light theme's snackbar: dark, the inverse of the screen. */
    @Test
    fun received_light() {
        setUp()
        capture("main_received_light") { it.showOutcome(Clips.Outcome(true, "Received 87 characters from Windows desktop"), animate = false) }
    }

    /** Revoked in the web UI: say so, and offer to set it up again. */
    @Test
    @Config(qualifiers = "+night")
    fun removed_dark() {
        setUp()
        capture("main_removed_dark") { activity ->
            activity.showProblem(
                Clips.Outcome(false, "This phone was removed. It was revoked in the web UI, or the secret was changed. Set it up again to keep using it.", AppException("", AppException.Kind.REVOKED)),
            )
        }
    }

    /** After scanning the QR code: confirm before connecting. */
    @Test
    @Config(qualifiers = "w412dp-h915dp-night-xxhdpi")
    fun join_dark() {
        join().window.decorView.captureRoboImage("src/test/screenshots/join_dark.png")
    }

    /** Then: whose account it is, before the phone joins it. */
    @Test
    @Config(qualifiers = "w412dp-h915dp-night-xxhdpi")
    fun join_account_dark() {
        setUp()
        val account = AccountInfo("sam@example.com", "free", Limits(16L shl 10, 3), 2, null)
        val activity = join()
        activity.askAccount(JoinActivity.Pending(SetupCode.parse(joinCode(CloudApi.CLOUD_URL))!!, "token", ByteArray(32), DeviceInfo("id", "Android phone", account = account), null))
        activity.window.decorView.captureRoboImage("src/test/screenshots/join_account_dark.png")
    }

    /** A browser asks this phone to unlock it: both show the same number. */
    @Test
    @Config(qualifiers = "w412dp-h915dp-night-xxhdpi")
    fun unlock_browser_dark() {
        val unlock = PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q")!!
        shadowOf(app.getSystemService(android.app.KeyguardManager::class.java)).setIsDeviceSecure(true)
        val activity = Robolectric.buildActivity(UnlockActivity::class.java, Intent(app, UnlockActivity::class.java)).setup().get()
        ShadowAlertDialog.getLatestAlertDialog().hide() // there was no code in the link
        activity.ask(unlock, "Chrome on Windows", 5)
        captureScreenRoboImage("src/test/screenshots/unlock_browser_dark.png")
    }

    private fun join(): JoinActivity =
        Robolectric.buildActivity(JoinActivity::class.java, Intent(app, JoinActivity::class.java).putExtra(JoinActivity.EXTRA_CODE, joinCode("https://clips.example.com"))).setup().get()

    private fun joinCode(url: String): String {
        val code = JSONObject()
            .put("v", 2)
            .put("u", url)
            .put("t", "token")
            .put("k", "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
            .put("n", "Android phone")
            .put("e", System.currentTimeMillis() / 1000 + 8 * 60 + 30)
        return "ccopy2-" + E2e.b64(code.toString().toByteArray())
    }

    /** The launcher icon as a home screen draws it (masked adaptive icon), plus the themed-icon layer. */
    @Test
    fun launcherIcon() {
        val size = 432
        val bitmap = Bitmap.createBitmap(size * 2 + 48, size, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        app.getDrawable(R.mipmap.ic_launcher)!!.apply { setBounds(0, 0, size, size) }.draw(canvas)
        canvas.save()
        canvas.translate((size + 48).toFloat(), 0f)
        val circle = Path().apply { addCircle(size / 2f, size / 2f, size / 2f, Path.Direction.CW) }
        canvas.clipPath(circle)
        canvas.drawColor(Color.parseColor("#FFE8EDF7"))
        app.getDrawable(R.drawable.ic_launcher_monochrome)!!.apply {
            setBounds(0, 0, size, size)
            setTint(Color.parseColor("#FF2B4C7E"))
        }.draw(canvas)
        canvas.restore()
        bitmap.captureRoboImage("src/test/screenshots/launcher_icon.png")
    }

    /**
     * A set-up phone. The token and key are normally sealed by the Android
     * Keystore, which Robolectric lacks; placeholders are enough to show it.
     */
    private fun setUp(via: String = "web") {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", if (via == "local") "https://192.168.1.10:8443" else "https://clips.example.com")
            .putString("device_token", "placeholder")
            .putString("content_key", "placeholder")
            .putString("device_name", "Android phone")
            .putString("via", via)
            .commit()
        Settings(app).lastClip = LastClip(sent = false, from = "Windows desktop", fromApp = "windows/0.3.0", chars = 87, at = System.currentTimeMillis() - 2 * 60_000)
        Settings(app).hidePreviews = false
        // Shortcuts as someone might have them: tiles on, selected text off.
        Integration.TILES.setEnabled(app, true)
        Integration.SELECTED_TEXT.setEnabled(app, false)
    }

    private fun capture(name: String, ownServer: Boolean = false, prepare: (MainActivity) -> Unit = {}) {
        val intent = Intent(app, MainActivity::class.java).putExtra(MainActivity.EXTRA_OWN_SERVER, ownServer)
        val activity = Robolectric.buildActivity(MainActivity::class.java, intent).setup().get()
        prepare(activity)
        activity.window.decorView.captureRoboImage("src/test/screenshots/$name.png")
    }
}
