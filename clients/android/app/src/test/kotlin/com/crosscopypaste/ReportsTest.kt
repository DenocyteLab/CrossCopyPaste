package com.crosscopypaste

import android.content.Context
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class ReportsTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()
    private fun last(kind: String) = app.getSharedPreferences("reports", Context.MODE_PRIVATE).getLong("last_$kind", 0)

    @Test
    fun atMostOneOfEachKindEveryTenMinutes() {
        Reports.problem(app, "decrypt-failed")
        val first = last("decrypt-failed")
        assertNotEquals(0L, first)
        Thread.sleep(5)
        Reports.problem(app, "decrypt-failed")
        assertEquals("sent again within 10 minutes", first, last("decrypt-failed"))
    }

    @Test
    fun nothingWhenTheAccountTurnedThemOff() {
        Reports.allowed(app, false)
        Reports.problem(app, "clipboard-failed")
        assertEquals(0L, last("clipboard-failed"))
        Reports.allowed(app, true)
        Reports.problem(app, "clipboard-failed")
        assertNotEquals(0L, last("clipboard-failed"))
    }

    @Test
    fun offlineIsReportedOnceItsBack() {
        Reports.reached(app, false)
        Reports.reached(app, false)
        assertEquals("not while it's away", 0L, last("offline"))
        Reports.reached(app, true)
        assertNotEquals(0L, last("offline"))
        val first = last("offline")
        Reports.reached(app, true)
        assertEquals("only once", first, last("offline"))
    }
}
