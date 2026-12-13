package com.crosscopypaste.screenshots

import android.content.Context
import android.content.Intent
import android.widget.EditText
import com.crosscopypaste.AccountDevice
import com.crosscopypaste.AccountInfo
import com.crosscopypaste.CloudActivity
import com.crosscopypaste.CloudApi
import com.crosscopypaste.CloudKeys
import com.crosscopypaste.Integration
import com.crosscopypaste.LastClip
import com.crosscopypaste.Limits
import com.crosscopypaste.MainActivity
import com.crosscopypaste.PasskeySignIn
import com.crosscopypaste.PlanFullException
import com.crosscopypaste.R
import com.crosscopypaste.Settings
import com.github.takahirom.roborazzi.ExperimentalRoborazziApi
import com.github.takahirom.roborazzi.captureRoboImage
import com.github.takahirom.roborazzi.captureScreenRoboImage
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * Cross Copy Paste Cloud's screens (the design canvas's "Apps (Cloud)" page),
 * rendered on the JVM. Record with `./gradlew recordRoborazziDebug`.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w412dp-h915dp-night-xxhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@OptIn(ExperimentalRoborazziApi::class)
class CloudScreenshotTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val free = Limits(16L shl 10, 3)
    private val premium = Limits(1L shl 20, 24)

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
        Settings(app).cloudPlans = free to premium
    }

    @Test
    fun welcome_dark() = captureMain("cloud_welcome_dark")

    @Test
    @Config(qualifiers = "w412dp-h915dp-notnight-xxhdpi")
    fun welcome_light() = captureMain("cloud_welcome_light")

    @Test
    @Config(qualifiers = "w412dp-h1900dp-night-xxhdpi")
    fun home_dark() {
        signedIn()
        captureMain("cloud_home_dark")
    }

    @Test
    @Config(qualifiers = "w412dp-h1900dp-notnight-xxhdpi")
    fun home_light() {
        signedIn()
        captureMain("cloud_home_light")
    }

    /** The profile icon's menu. */
    @Test
    fun accountMenu_dark() = captureMenu("cloud_account_menu_dark")

    @Test
    @Config(qualifiers = "w412dp-h915dp-notnight-xxhdpi")
    fun accountMenu_light() = captureMenu("cloud_account_menu_light")

    @Test
    @Config(qualifiers = "w360dp-h740dp-night-xhdpi")
    fun accountMenu_premium() = captureMenu("cloud_account_menu_premium_dark", AccountInfo("ana@example.com", "premium", premium, 3, null))

    @Test
    fun signIn_dark() = captureCloud("cloud_sign_in_dark", CloudActivity.MODE_SIGN_IN) {
        it.findViewById<EditText>(R.id.signin_email).setText("ana@example.com")
        it.findViewById<EditText>(R.id.signin_password).setText("Correct horse 7")
    }

    /** From the home screen of a phone set up with its own server: what signing in leaves, in place of "Use your own server". */
    @Test
    fun signInFromOwnServer_dark() {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", "https://clips.example.com")
            .putString("device_token", "placeholder")
            .putString("content_key", "placeholder")
            .commit()
        captureCloud("cloud_sign_in_from_own_dark", CloudActivity.MODE_SIGN_IN) {
            it.findViewById<EditText>(R.id.signin_email).setText("ana@example.com")
            it.findViewById<EditText>(R.id.signin_password).setText("Correct horse 7")
            it.showPasskeyButton()
        }
    }

    /** A phone that can use passkeys in apps (the button is hidden on others, like Robolectric's). */
    @Test
    fun signInPasskey_dark() = captureCloud("cloud_sign_in_passkey_dark", CloudActivity.MODE_SIGN_IN) { it.showPasskeyButton() }

    @Test
    @Config(qualifiers = "w412dp-h915dp-notnight-xxhdpi")
    fun signInPasskey_light() = captureCloud("cloud_sign_in_passkey_light", CloudActivity.MODE_SIGN_IN) { it.showPasskeyButton() }

    @Test
    fun unlock_dark() = captureCloud("cloud_unlock_dark", CloudActivity.MODE_SIGN_IN) {
        it.unlocking = PasskeySignIn.Unlock("ana@example.com", "placeholder", "AQID", "Galaxy S23")
        it.show(CloudActivity.Step.UNLOCK)
    }

    @Test
    fun signUpEmail_dark() = captureCloud("cloud_sign_up_email_dark", CloudActivity.MODE_SIGN_UP) {
        it.findViewById<EditText>(R.id.signup_email).setText("ana@example.com")
    }

    @Test
    fun signUpCode_dark() = captureCloud("cloud_sign_up_code_dark", CloudActivity.MODE_SIGN_UP) {
        it.email = "ana@example.com"
        it.code = "48291"
        it.show(CloudActivity.Step.CODE)
    }

    @Test
    fun signUpPassword_dark() = captureCloud("cloud_sign_up_password_dark", CloudActivity.MODE_SIGN_UP) {
        it.email = "ana@example.com"
        it.show(CloudActivity.Step.PASSWORD)
        it.findViewById<EditText>(R.id.signup_password).setText("Correct horse 7")
    }

    @Test
    fun planFull_dark() = captureCloud("cloud_plan_full_dark", CloudActivity.MODE_SIGN_IN) {
        val now = System.currentTimeMillis()
        fun ago(ms: Long) = java.time.Instant.ofEpochMilli(now - ms).toString()
        it.showSheet(
            PlanFullException(
                "free",
                3,
                listOf(
                    AccountDevice("Pixel 9", "android/0.3.0", ago(2 * 60_000)),
                    AccountDevice("Windows desktop", "windows/0.3.0", ago(12 * 60_000)),
                    AccountDevice("MacBook Air", "macos/0.3.0", ago(26 * 3_600_000)),
                ),
            ),
        )
        it.findViewById<android.view.View>(R.id.sheet).translationY = 0f
    }

    /** Signed in to the Cloud. The Keystore-sealed token and key are placeholders (Robolectric has no Keystore). */
    private fun signedIn() {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", CloudApi.CLOUD_URL)
            .putString("device_token", "placeholder")
            .putString("content_key", "placeholder")
            .putString("device_name", "Pixel 9")
            .putString("via", "web")
            .commit()
        Settings(app).apply {
            account = AccountInfo("ana@example.com", "free", free, 2, premium)
            lastClip = LastClip(sent = false, from = "Windows desktop", fromApp = "windows/0.3.0", chars = 87, at = System.currentTimeMillis() - 2 * 60_000)
            hidePreviews = false
        }
        Integration.TILES.setEnabled(app, true)
        Integration.SELECTED_TEXT.setEnabled(app, false)
    }

    private fun captureMain(name: String) {
        val activity = Robolectric.buildActivity(MainActivity::class.java).setup().get()
        activity.window.decorView.captureRoboImage("src/test/screenshots/$name.png")
    }

    private fun captureMenu(name: String, account: AccountInfo? = null) {
        signedIn()
        if (account != null) Settings(app).account = account
        val activity = Robolectric.buildActivity(MainActivity::class.java).setup().get()
        activity.findViewById<android.view.View>(R.id.avatar).performClick()
        captureScreenRoboImage("src/test/screenshots/$name.png")
    }

    private fun captureCloud(name: String, mode: String, prepare: (CloudActivity) -> Unit) {
        val intent = Intent(app, CloudActivity::class.java).putExtra(CloudActivity.EXTRA_MODE, mode)
        val activity = Robolectric.buildActivity(CloudActivity::class.java, intent).setup().get()
        prepare(activity)
        activity.window.decorView.captureRoboImage("src/test/screenshots/$name.png")
    }
}
