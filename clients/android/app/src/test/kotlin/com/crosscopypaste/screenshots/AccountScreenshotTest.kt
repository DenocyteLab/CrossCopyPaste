package com.crosscopypaste.screenshots

import android.content.Context
import android.view.View
import android.widget.EditText
import android.widget.LinearLayout
import com.crosscopypaste.AccountActivity
import com.crosscopypaste.AccountInfo
import com.crosscopypaste.AccountPasskey
import com.crosscopypaste.CloudApi
import com.crosscopypaste.EmailChange
import com.crosscopypaste.Limits
import com.crosscopypaste.MainActivity
import com.crosscopypaste.PasskeyList
import com.crosscopypaste.R
import com.crosscopypaste.Settings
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
import java.time.Instant

/**
 * The Account page and its steps (the design canvas's "Apps (Cloud)" page,
 * Android row), rendered on the JVM. Record with `./gradlew recordRoborazziDebug`.
 * Dates are British, as on the boards.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "en-rGB-w412dp-h1120dp-night-xxhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AccountScreenshotTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val free = Limits(16L shl 10, 3)
    private val premium = Limits(1L shl 20, 24)
    private fun at(t: String) = Instant.parse(t).toEpochMilli()
    private val now = at("2026-12-09T12:00:00Z")

    private val account = AccountInfo("ana@example.com", "free", free, 2, premium, passkeys = true, passwordChanged = at("2026-12-01T10:00:00Z"))
    private val passkeys = listOf(
        AccountPasskey("pk1", "iCloud Keychain", "AQID", true, at("2026-12-01T09:00:00Z"), now - 3_600_000),
        AccountPasskey("pk2", "Bitwarden", "BAUG", false, at("2026-12-09T09:00:00Z"), now - 1_800_000),
    )

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    @Test
    fun page_dark() = capture("account_page_dark") {}

    @Test
    @Config(qualifiers = "en-rGB-w412dp-h1120dp-notnight-xxhdpi")
    fun page_light() = capture("account_page_light") {}

    @Test
    @Config(qualifiers = "en-rGB-w412dp-h1040dp-night-xxhdpi")
    fun premium_dark() = capture("account_premium_dark", AccountInfo("ana@example.com", "premium", premium, 3, null, passkeys = true)) {}

    /** A new address waiting for its link, with Send again and Cancel the change. */
    @Test
    @Config(qualifiers = "en-rGB-w412dp-h1280dp-night-xxhdpi")
    fun emailWaiting_dark() = capture("account_email_wait_dark", account.copy(emailChange = EmailChange("ana.new@example.com", now + 86_400_000))) {}

    /** Afterwards, shown together: the address locked for a month, the password changed, a passkey added. */
    @Test
    @Config(qualifiers = "en-rGB-w412dp-h1280dp-night-xxhdpi")
    fun after_dark() = capture(
        "account_after_dark",
        account.copy(email = "ana.new@example.com", passwordChanged = now, emailChangeAfter = at("2027-01-09T10:00:00Z")),
        passkeys + AccountPasskey("pk3", "Google Password Manager", "CQoL", true, now, null),
    ) {
        it.note(R.id.password_done)
        it.findViewById<View>(R.id.passkey_done).visibility = View.VISIBLE
    }

    @Test
    @Config(qualifiers = "en-rGB-w412dp-h915dp-night-xxhdpi")
    fun changePassword_dark() = capture("account_change_password_dark") {
        it.show(AccountActivity.Screen.PASSWORD)
        it.findViewById<EditText>(R.id.current_password).setText("Correct horse 7")
        it.findViewById<EditText>(R.id.new_password).setText("Correct horse 8")
        it.findViewById<EditText>(R.id.repeat_password).setText("Correct horse 8")
        it.currentFocus?.clearFocus()
    }

    /** With an address that can't receive email: the server's 400, as a sentence. */
    @Test
    @Config(qualifiers = "en-rGB-w412dp-h915dp-night-xxhdpi")
    fun changeEmail_dark() = capture("account_change_email_dark") {
        it.show(AccountActivity.Screen.EMAIL)
        it.findViewById<EditText>(R.id.new_email).setText("ana.new@exmaple.com")
        it.emailError("That address can't receive email: check it for a typo.")
    }

    /** Before adding a passkey (or changing the address): the password, or a passkey. */
    @Test
    @Config(qualifiers = "en-rGB-w412dp-h915dp-night-xxhdpi")
    fun confirm_dark() = captureDialog("account_confirm_dark") { it.findViewById<View>(R.id.add_passkey_row).performClick() }

    @Test
    @Config(qualifiers = "en-rGB-w412dp-h915dp-night-xxhdpi")
    fun removePasskey_dark() = captureDialog("account_remove_passkey_dark") {
        val list = it.findViewById<LinearLayout>(R.id.passkey_list)
        list.getChildAt(list.childCount - 1).findViewById<View>(R.id.passkey_remove).performClick()
    }

    @Test
    @Config(qualifiers = "en-rGB-w412dp-h915dp-night-xxhdpi")
    fun deleteAccount_dark() = captureDialog("account_delete_dark") { it.findViewById<View>(R.id.delete_row).performClick() }

    /** Signed in to the Cloud. The Keystore-sealed token and key are placeholders (Robolectric has no Keystore). */
    private fun open(shown: AccountInfo, list: List<AccountPasskey>): AccountActivity {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", CloudApi.CLOUD_URL)
            .putString("device_token", "placeholder")
            .putString("content_key", "placeholder")
            .putString("device_name", "Pixel 9")
            .commit()
        Settings(app).account = shown
        val page = Robolectric.buildActivity(AccountActivity::class.java).setup().get()
        page.clock = { now }
        page.passkeysHere = true // a phone with Android 14's passkey window
        page.account = shown
        page.passkeys = PasskeyList(list, now)
        page.render()
        return page
    }

    private fun capture(name: String, shown: AccountInfo = account, list: List<AccountPasskey> = passkeys, prepare: (AccountActivity) -> Unit) {
        val page = open(shown, list)
        prepare(page)
        page.window.decorView.captureRoboImage("src/test/screenshots/$name.png")
    }

    private fun captureDialog(name: String, tap: (AccountActivity) -> Unit) {
        val page = open(account, passkeys)
        tap(page)
        captureScreenRoboImage("src/test/screenshots/$name.png")
    }
}
