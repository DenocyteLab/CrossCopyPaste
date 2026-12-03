package com.crosscopypaste

import android.view.View
import android.widget.TextView
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

/** The welcome says what the plans give: from the first launch, and as the Cloud last said. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class WelcomeTest {
    @Before
    fun noServer() {
        MainActivity.checkConnection = false
    }

    private fun welcome(): View = Robolectric.buildActivity(MainActivity::class.java).setup().get().findViewById(R.id.welcome_view)

    private fun View.shown(id: Int): String {
        val text = findViewById<TextView>(id)
        assertTrue("not shown", text.isShown)
        return text.text.toString()
    }

    @Test
    fun firstLaunch() {
        val welcome = welcome()
        assertEquals("Free to use on up to 3 devices.", welcome.shown(R.id.welcome_free))
        assertEquals("Up to 24 devices", welcome.shown(R.id.premium_devices))
        assertTrue(welcome.shown(R.id.premium_words).contains("150,000 words"))
    }

    @Test
    fun asTheCloudLastSaid() {
        Settings(RuntimeEnvironment.getApplication()).cloudPlans = Limits(16L shl 10, 5) to Limits(1L shl 20, 30)
        val welcome = welcome()
        assertEquals("Free to use on up to 5 devices.", welcome.shown(R.id.welcome_free))
        assertEquals("Up to 30 devices", welcome.shown(R.id.premium_devices))
    }
}
