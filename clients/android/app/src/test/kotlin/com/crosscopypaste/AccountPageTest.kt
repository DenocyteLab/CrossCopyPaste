package com.crosscopypaste

import android.content.Context
import android.view.View
import android.widget.LinearLayout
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
import org.robolectric.shadows.ShadowAlertDialog
import java.time.Instant

/** The Account page's states: the plan, a change of address, the monthly lock, passkeys. Only on the Cloud. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class AccountPageTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val free = Limits(16L shl 10, 3)
    private val premium = Limits(1L shl 20, 24)
    private val now = Instant.parse("2026-12-09T12:00:00Z").toEpochMilli()
    private val day = 24 * 3_600_000L

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    private fun setUp(url: String = CloudApi.CLOUD_URL, account: AccountInfo = AccountInfo("ana@example.com", "free", free, 2, premium)) {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", url).putString("device_token", "x").putString("content_key", "x").commit()
        Settings(app).account = account
    }

    /** The page, showing [account] and [passkeys] as if the Cloud had just said so. */
    private fun open(account: AccountInfo? = null, passkeys: List<AccountPasskey>? = null): AccountActivity {
        val page = Robolectric.buildActivity(AccountActivity::class.java).setup().get()
        page.clock = { now }
        if (account != null) page.account = account
        page.passkeys = passkeys?.let { PasskeyList(it, now) }
        page.render()
        return page
    }

    private fun AccountActivity.text(id: Int) = findViewById<TextView>(id).text.toString()

    private fun AccountActivity.shown(id: Int) = findViewById<View>(id).visibility == View.VISIBLE

    @Test
    fun onlyOnTheCloud() {
        setUp("https://clips.example.com")
        assertTrue(Robolectric.buildActivity(AccountActivity::class.java).setup().get().isFinishing)
    }

    @Test
    fun theFreePlan_offersGoPremium_whichOpensSoon() {
        setUp()
        val page = open()
        assertEquals("ana@example.com", page.text(R.id.account_email))
        assertEquals("A", page.text(R.id.account_letter))
        assertEquals("Free plan · 2 of 3 devices", page.text(R.id.plan_line))
        assertTrue(page.shown(R.id.plan_premium))
        // Never shown before the Cloud says: the address change, the lock, when the password changed, passkeys.
        assertFalse(page.shown(R.id.email_wait) || page.shown(R.id.email_locked) || page.shown(R.id.password_changed_on) || page.shown(R.id.passkeys_section))

        page.findViewById<View>(R.id.plan_premium).performClick()
        val soon = ShadowAlertDialog.getLatestAlertDialog()
        assertEquals(app.getString(R.string.premium_soon), org.robolectric.Shadows.shadowOf(soon).message.toString())
    }

    @Test
    fun premium_hasNoGoPremium() {
        setUp(account = AccountInfo("ana@example.com", "premium", premium, 3, null))
        val page = open()
        assertEquals("Premium · 3 of 24 devices", page.text(R.id.plan_line)) // the row has its own star
        assertFalse(page.shown(R.id.plan_premium))
    }

    @Test
    fun aChangeOfAddress_waits_andThenLocksForAMonth() {
        setUp()
        val base = AccountInfo("ana@example.com", "free", free, 2, premium, passwordChanged = Instant.parse("2026-12-01T10:00:00Z").toEpochMilli())
        var page = open(base.copy(emailChange = EmailChange("ana.new@example.com", now + day)))
        assertTrue(page.shown(R.id.email_wait))
        assertEquals("Waiting for you to confirm ana.new@example.com. Open the link we sent there, within 24 hours.", page.text(R.id.email_wait_text))
        assertTrue(page.findViewById<View>(R.id.change_email_row).isEnabled)
        assertTrue(page.text(R.id.password_changed_on).startsWith("Last changed "))

        page = open(base.copy(email = "ana.new@example.com", emailChangeAfter = now + 31 * day))
        assertFalse(page.shown(R.id.email_wait))
        assertFalse(page.findViewById<View>(R.id.change_email_row).isEnabled)
        assertTrue(page.text(R.id.email_locked).startsWith("You can change your email once a month. Next change: "))
        // A month later it can change again.
        page.clock = { now + 32 * day }
        page.render()
        assertTrue(page.findViewById<View>(R.id.change_email_row).isEnabled)
        assertFalse(page.shown(R.id.email_locked))
    }

    @Test
    fun passkeys_sayWhenTheyWereUsed_andWhichCantUnlock() {
        setUp()
        val keys = listOf(
            AccountPasskey("pk1", "iCloud Keychain", "AQID", true, now - 8 * day, now - 3_600_000),
            AccountPasskey("pk2", "Bitwarden", "BAUG", false, now - 3_600_000, null),
        )
        val page = open(AccountInfo("ana@example.com", "free", free, 2, premium, passkeys = true), keys)
        assertTrue(page.shown(R.id.passkeys_section))
        val list = page.findViewById<LinearLayout>(R.id.passkey_list)
        assertEquals(3, list.childCount) // two passkeys, a line between
        fun row(i: Int) = list.getChildAt(i)
        assertEquals("iCloud Keychain", row(0).findViewById<TextView>(R.id.passkey_name).text.toString())
        assertTrue(row(0).findViewById<TextView>(R.id.passkey_meta).text.endsWith(" · Used today"))
        assertEquals(View.GONE, row(0).findViewById<View>(R.id.passkey_no_unlock).visibility)
        assertTrue(row(2).findViewById<TextView>(R.id.passkey_meta).text.endsWith(" · Not used yet"))
        assertEquals(View.VISIBLE, row(2).findViewById<View>(R.id.passkey_no_unlock).visibility)
        assertEquals("Remove Bitwarden", row(2).findViewById<View>(R.id.passkey_remove).contentDescription)

        // Making a passkey takes Android 14's passkey window: no Add a passkey without it.
        page.passkeysHere = false
        page.render()
        assertFalse(page.shown(R.id.add_passkey_row))
        page.passkeysHere = true
        page.render()
        assertTrue(page.shown(R.id.add_passkey_row))

        // Remove asks first, naming where the passkey is kept.
        row(2).findViewById<View>(R.id.passkey_remove).performClick()
        val dialog = ShadowAlertDialog.getLatestAlertDialog()
        assertEquals(
            "You won’t be able to sign in with the passkey in Bitwarden any more. Your password and your other passkeys still work.",
            dialog.findViewById<TextView>(R.id.remove_text).text.toString(),
        )
    }

    @Test
    fun usePasskeyInstead_onlyWithPasskeysThisPhoneCanUse() {
        setUp()
        val keys = listOf(AccountPasskey("pk1", "Google Password Manager", "AQID", true, now, null))
        val page = open(AccountInfo("ana@example.com", "free", free, 2, premium, passkeys = true), emptyList())
        page.passkeysHere = true
        page.show(AccountActivity.Screen.PASSWORD)
        assertEquals("Change password", page.text(R.id.title))
        assertFalse(page.shown(R.id.password_use_passkey)) // the account has none

        page.passkeys = PasskeyList(keys, now)
        page.show(AccountActivity.Screen.PASSWORD)
        assertTrue(page.shown(R.id.password_use_passkey))
        page.findViewById<View>(R.id.password_use_passkey).performClick()
        assertFalse(page.shown(R.id.current_field))
        assertTrue(page.shown(R.id.current_passkey))
        assertEquals("Use your password instead", page.text(R.id.password_use_passkey))

        // Delete account… offers it too.
        page.show(AccountActivity.Screen.PAGE)
        page.findViewById<View>(R.id.delete_row).performClick()
        assertEquals(View.VISIBLE, ShadowAlertDialog.getLatestAlertDialog().findViewById<View>(R.id.delete_passkey).visibility)
    }

    @Test
    fun changePassword_checksTheRulesAndTheRepeat_beforeAsking() {
        setUp()
        val page = open()
        page.show(AccountActivity.Screen.PASSWORD)
        fun type(id: Int, s: String) = page.findViewById<TextView>(id).setText(s)
        fun go(): String {
            page.findViewById<View>(R.id.password_go).performClick()
            return page.text(R.id.password_error)
        }
        assertEquals("Enter your current password.", go())
        type(R.id.current_password, "Correct horse 7")
        type(R.id.new_password, "correct horse")
        assertEquals("Choose a new password that meets all four rules.", go())
        type(R.id.new_password, "Correct horse 8")
        type(R.id.repeat_password, "Correct horse 9")
        assertEquals("The new passwords don’t match.", go())
        // Its rules are the four, ticked as they're met.
        val ticks = listOf(R.id.change_rule_length, R.id.change_rule_upper, R.id.change_rule_lower, R.id.change_rule_digit)
            .map { page.findViewById<View>(it).findViewById<View>(R.id.rule_tick).visibility }
        assertEquals(List(4) { View.VISIBLE }, ticks)
    }

    @Test
    fun changeEmail_asksForAnAddress_thenConfirmItsYou() {
        setUp()
        val page = open()
        page.passkeysHere = false
        page.findViewById<View>(R.id.change_email_row).performClick()
        assertEquals("Change email", page.text(R.id.title))
        assertEquals("ana@example.com", page.text(R.id.current_email))
        page.findViewById<View>(R.id.email_go).performClick()
        assertEquals("Enter the new email address.", page.text(R.id.email_error))
        page.findViewById<TextView>(R.id.new_email).text = "ana.new@example.com"
        assertFalse(page.shown(R.id.email_error))
        page.findViewById<View>(R.id.email_go).performClick()
        val confirm = ShadowAlertDialog.getLatestAlertDialog()
        assertEquals(app.getString(R.string.confirm_email_intro), confirm.findViewById<TextView>(R.id.confirm_intro).text.toString())
        assertEquals(View.GONE, confirm.findViewById<View>(R.id.confirm_passkey).visibility) // no passkeys
    }

    /** Google Play's rules: the Android app never mentions promo codes, nor buying or prices on the website. */
    @Test
    fun noPromoCodesOrWebsitePrices() {
        for (field in R.string::class.java.fields) {
            val text = app.getString(field.getInt(null))
            assertFalse(field.name, text.contains("promo", ignoreCase = true))
            assertFalse(field.name, Regex("[$€£]\\s?\\d").containsMatchIn(text))
        }
    }
}
