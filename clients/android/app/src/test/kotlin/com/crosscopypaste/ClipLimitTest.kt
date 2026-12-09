package com.crosscopypaste

import android.content.Context
import android.os.Looper
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** Sending checks the plan's clip size first; one the plan has outgrown is asked about again, not taken at its word. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class ClipLimitTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    @Before
    fun keystore() = FakeKeystore.install()

    /** Sends [text] as the app does, and waits for what it says. */
    private fun send(text: String): Clips.Outcome {
        var got: Clips.Outcome? = null
        Clips.send(app, text) { got = it }
        val until = System.currentTimeMillis() + 10_000
        while (got == null && System.currentTimeMillis() < until) {
            shadowOf(Looper.getMainLooper()).idle()
            Thread.sleep(10)
        }
        return got ?: throw AssertionError("no answer")
    }

    @Test
    fun aClipOverThePlansSize_isCheckedAgainFirst() {
        var plan = 100L
        FakeServer { r ->
            when (r.path) {
                "/device" -> 200 to JSONObject().put("id", "dev1").put("name", "Pixel").put("limits", JSONObject().put("clipBytes", plan).put("devices", 3))
                else -> 200 to JSONObject()
            }
        }.use { server ->
            val code = SetupCode(server.url, "setup-token", ByteArray(32), "Pixel", System.currentTimeMillis() + 600_000)
            val settings = Settings(app)
            settings.saveSetup(code, "tok", ByteArray(32), DeviceInfo("dev1", "Pixel", clipBytes = 8), server.ca)
            assertEquals(8L, settings.clipBytes)

            // The plan grew since this phone last heard: it asks, then sends.
            assertTrue(send("x".repeat(50)).ok)
            assertEquals(100L, settings.clipBytes)
            assertEquals(listOf("/device", "/clip"), server.requests.map { it.path })

            // Too large for the plan as it is: nothing leaves the phone.
            server.requests.clear()
            val refused = send("x".repeat(101))
            assertFalse(refused.ok)
            assertEquals("This clip is too long for your server, which takes clips of up to about 15 words.", refused.message)
            assertEquals(listOf("/device"), server.requests.map { it.path })
        }
    }
}
