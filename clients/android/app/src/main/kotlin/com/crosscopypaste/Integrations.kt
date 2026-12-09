package com.crosscopypaste

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import android.service.quicksettings.TileService

/**
 * The optional ways into Cross Copy Paste. Each is a manifest component, and
 * switching one off disables it: Android then drops it from the share sheet,
 * the text-selection menu or Quick Settings. The share sheet and selected text
 * start out on; the tiles start off, because turning them on also asks Android
 * to add them to Quick Settings.
 */
enum class Integration(private val onByDefault: Boolean, private vararg val classNames: String) {
    // onByDefault matches android:enabled in AndroidManifest.xml.
    TILES(false, "SendTileService", "ReceiveTileService"),
    SHARE_SHEET(true, "ShareTarget"),
    SELECTED_TEXT(true, "SelectedTextTarget");

    private fun components(context: Context) = classNames.map { ComponentName(context, "$PACKAGE.$it") }

    fun isEnabled(context: Context): Boolean = components(context).all {
        when (context.packageManager.getComponentEnabledSetting(it)) {
            PackageManager.COMPONENT_ENABLED_STATE_ENABLED -> true
            PackageManager.COMPONENT_ENABLED_STATE_DEFAULT -> onByDefault
            else -> false
        }
    }

    fun setEnabled(context: Context, enabled: Boolean) {
        val state = if (enabled) PackageManager.COMPONENT_ENABLED_STATE_ENABLED else PackageManager.COMPONENT_ENABLED_STATE_DISABLED
        components(context).forEach { context.packageManager.setComponentEnabledSetting(it, state, PackageManager.DONT_KILL_APP) }
    }

    private companion object {
        /**
         * Where the manifest's ".Name" components live. Taken from a class the
         * manifest names, which R8 keeps as is; this file's own classes get
         * renamed in release builds (that once sent "j1.ShareTarget" to Android).
         */
        val PACKAGE: String = SendActivity::class.java.name.substringBeforeLast('.')
    }
}

/** The two Quick Settings tiles, as Android's "Add tile?" prompt shows them. */
enum class QuickTile(val service: Class<out TileService>, val label: Int, val icon: Int) {
    SEND(SendTileService::class.java, R.string.tile_send, R.drawable.ic_tile_send),
    RECEIVE(ReceiveTileService::class.java, R.string.tile_receive, R.drawable.ic_tile_receive),
}
