package com.crosscopypaste

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class IntegrationTest {
    private val app: Context get() = RuntimeEnvironment.getApplication()

    private fun handlers(intent: Intent): List<String> =
        app.packageManager.queryIntentActivities(intent.setPackage(app.packageName), 0).map { it.activityInfo.name.substringAfterLast('.') }

    private val share get() = Intent(Intent.ACTION_SEND).setType("text/plain")
    private val selectedText get() = Intent(Intent.ACTION_PROCESS_TEXT).setType("text/plain")

    @Test
    fun defaults() {
        assertTrue(Integration.SHARE_SHEET.isEnabled(app))
        assertTrue(Integration.SELECTED_TEXT.isEnabled(app))
        // Off until the user turns them on (which also asks to add them).
        assertFalse(Integration.TILES.isEnabled(app))
        for (tile in QuickTile.entries) {
            val info = app.packageManager.getServiceInfo(ComponentName(app, tile.service), PackageManager.MATCH_DISABLED_COMPONENTS)
            assertFalse("manifest default for ${tile.name}", info.enabled)
        }
        assertEquals(listOf("ShareTarget"), handlers(share))
        assertEquals(listOf("SelectedTextTarget"), handlers(selectedText))
    }

    @Test
    fun eachSwitchesOffAlone() {
        Integration.SHARE_SHEET.setEnabled(app, false)
        assertFalse(Integration.SHARE_SHEET.isEnabled(app))
        assertEquals(emptyList<String>(), handlers(share))
        assertEquals(listOf("SelectedTextTarget"), handlers(selectedText))

        Integration.SHARE_SHEET.setEnabled(app, true)
        assertEquals(listOf("ShareTarget"), handlers(share))
    }

    @Test
    fun tilesSwitchBothServices() {
        fun states() = QuickTile.entries.map { app.packageManager.getComponentEnabledSetting(ComponentName(app, it.service)) }
        Integration.TILES.setEnabled(app, true)
        assertTrue(Integration.TILES.isEnabled(app))
        assertEquals(List(2) { PackageManager.COMPONENT_ENABLED_STATE_ENABLED }, states())
        Integration.TILES.setEnabled(app, false)
        assertFalse(Integration.TILES.isEnabled(app))
        assertEquals(List(2) { PackageManager.COMPONENT_ENABLED_STATE_DISABLED }, states())
    }

    @Test
    fun asksForLocalNetworkAccess() {
        val requested = app.packageManager.getPackageInfo(app.packageName, PackageManager.GET_PERMISSIONS).requestedPermissions.orEmpty()
        assertTrue(LocalNetwork.PERMISSION in requested)
    }

    @Test
    fun tileActivitiesAreNotExported() {
        // Other apps mustn't be able to make us send the clipboard or overwrite it.
        for (activity in listOf(ClipboardSendActivity::class.java, ClipboardReceiveActivity::class.java)) {
            assertFalse(activity.simpleName, app.packageManager.getActivityInfo(ComponentName(app, activity), 0).exported)
        }
    }

    @Test
    fun sendActivityItselfIsNotExported() {
        val info = app.packageManager.getActivityInfo(ComponentName(app, SendActivity::class.java), 0)
        assertFalse(info.exported)
    }
}
