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

/** Which phone this is: the same every time, another for each server, and never Android's own number. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class PhoneIdTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    private fun android(id: String?) = Secure.putString(app.contentResolver, Secure.ANDROID_ID, id)

    @Test
    fun staysTheSame_andIsScrambled() {
        android("0123456789abcdef")
        val id = phoneId(app, CloudApi.CLOUD_URL)!!
        assertEquals(32, id.size)
        assertArrayEquals(id, phoneId(app, CloudApi.CLOUD_URL))
        assertFalse(NewDevice("Pixel", id).json().toString().contains("0123456789abcdef"))
        android("fedcba9876543210")
        assertFalse(id.contentEquals(phoneId(app, CloudApi.CLOUD_URL)))
    }

    /** Two servers can't tell they have the same phone. */
    @Test
    fun eachServerGetsItsOwn() {
        android("0123456789abcdef")
        val cloud = phoneId(app, CloudApi.CLOUD_URL)!!
        val own = phoneId(app, "https://clips.example.com")!!
        assertFalse(cloud.contentEquals(own))
        assertFalse(own.contentEquals(phoneId(app, "https://clips.example.com:8443")))
        assertArrayEquals(own, phoneId(app, "https://clips.example.com"))
    }

    /** What it claims setup codes with: kept, so a claim sent again is the same; another installation's differs. */
    @Test
    fun claimKey_isKept_andEachInstallationsOwn() {
        val key = Settings(app).claimKey()
        assertEquals(32, key.size)
        assertArrayEquals(key, Settings(app).claimKey())
        // Signing out or setting up again keeps it.
        Settings(app).forget()
        assertArrayEquals(key, Settings(app).claimKey())
        // Another installation (or this one's data cleared) makes its own.
        app.getSharedPreferences("settings", Context.MODE_PRIVATE).edit().clear().commit()
        val other = Settings(app).claimKey()
        assertFalse(key.contentEquals(other))
        assertFalse(ServerClient.claimValue(key, "setup-token").contentEquals(ServerClient.claimValue(other, "setup-token")))
    }

    @Test
    fun withoutOne_saysNothing() {
        android(null)
        assertNull(phoneId(app, CloudApi.CLOUD_URL))
        assertFalse(NewDevice("Pixel", phoneId(app, CloudApi.CLOUD_URL)).json().has("install"))
    }
}
