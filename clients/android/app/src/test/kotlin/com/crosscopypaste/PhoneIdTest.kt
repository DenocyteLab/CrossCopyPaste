package com.crosscopypaste

import android.content.Context
import android.provider.Settings.Secure
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

/** Which phone this is: the same every time, and never Android's own number. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class PhoneIdTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    private fun android(id: String?) = Secure.putString(app.contentResolver, Secure.ANDROID_ID, id)

    @Test
    fun staysTheSame_andIsScrambled() {
        android("0123456789abcdef")
        val id = phoneId(app)!!
        assertEquals(32, id.size)
        assertArrayEquals(id, phoneId(app))
        assertFalse(NewDevice("Pixel", id).json().toString().contains("0123456789abcdef"))
        android("fedcba9876543210")
        assertFalse(id.contentEquals(phoneId(app)))
    }

    @Test
    fun withoutOne_saysNothing() {
        android(null)
        assertNull(phoneId(app))
        assertFalse(NewDevice("Pixel", phoneId(app)).json().has("install"))
    }
}
