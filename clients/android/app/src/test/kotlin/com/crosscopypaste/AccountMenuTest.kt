package com.crosscopypaste

import android.content.Context
import android.view.View
import android.widget.TextView
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** The profile icon and its menu: only on the Cloud, only once set up. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class AccountMenuTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private val free = Limits(16L shl 10, 3)
    private val premium = Limits(1L shl 20, 24)

    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    private fun setUp(url: String) {
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit()
            .putString("server_url", url).putString("device_token", "x").putString("content_key", "x").commit()
    }

    private fun open(account: AccountInfo? = null): MainActivity {
        if (account != null) Settings(app).account = account
        return Robolectric.buildActivity(MainActivity::class.java).setup().get()
    }

    private fun MainActivity.visible(id: Int) = findViewById<View>(id).visibility == View.VISIBLE

    @Test
    fun onlyOnTheCloud() {
        assertFalse(open().visible(R.id.avatar)) // the welcome
        setUp("https://clips.example.com")
        assertFalse(open().visible(R.id.avatar)) // your own server
    }

    @Test
    fun free_showsThePlan_andPremium() {
        setUp(CloudApi.CLOUD_URL)
        val activity = open(AccountInfo("ana@example.com", "free", free, 2, premium))
        assertEquals("A", activity.findViewById<TextView>(R.id.avatar).text.toString())
        assertEquals(true, activity.visible(R.id.account_premium))
        val menu = activity.openAccountMenu()!!.contentView
        assertEquals("ana@example.com", menu.findViewById<TextView>(R.id.account_email).text.toString())
        assertEquals("Free plan · 2 of 3 devices", menu.findViewById<TextView>(R.id.account_plan).text.toString())
        assertEquals("Clips up to about 2,500 words", menu.findViewById<TextView>(R.id.account_clips).text.toString())
    }

    @Test
    fun premium_hasNoPremiumCard() {
        setUp(CloudApi.CLOUD_URL)
        val activity = open(AccountInfo("ana@example.com", "premium", premium, 3, null))
        assertFalse(activity.visible(R.id.account_premium))
        val plan = activity.openAccountMenu()!!.contentView.findViewById<TextView>(R.id.account_plan).text.toString()
        assertEquals("Premium · 3 of 24 devices", plan.trim())
    }

    @Test
    fun rows_closeTheMenu_andDoTheirThing() {
        setUp(CloudApi.CLOUD_URL)
        val activity = open(AccountInfo("ana@example.com", "free", free, 2, premium))
        val menu = activity.openAccountMenu()!!
        // Account opens the app's own page (Delete moved there), then Sign out.
        val rows = (menu.contentView as android.view.ViewGroup).let { m -> (0 until m.childCount).map { m.getChildAt(it).id } }
        assertEquals(listOf(R.id.menu_account, R.id.menu_sign_out), rows.filter { it != View.NO_ID })
        assertNotNull(menu.contentView.findViewById<View>(R.id.menu_sign_out))
        menu.contentView.findViewById<View>(R.id.menu_account).performClick()
        assertFalse(menu.isShowing)
        val page = shadowOf(activity).nextStartedActivity
        assertEquals(AccountActivity::class.java.name, page.component?.className)
        assertEquals(null, page.data)
    }
}
