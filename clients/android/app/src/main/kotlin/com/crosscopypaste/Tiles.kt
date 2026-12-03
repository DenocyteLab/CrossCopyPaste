package com.crosscopypaste

import android.app.PendingIntent
import android.content.Intent
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService

/** Quick Settings tile: send the clipboard. Opens [ClipboardSendActivity], which can read it. */
class SendTileService : TileService() {
    override fun onStartListening() = idle(qsTile)

    override fun onClick() {
        if (isSecure && isLocked) unlockAndRun { open(ClipboardSendActivity::class.java) } else open(ClipboardSendActivity::class.java)
    }
}

/**
 * Quick Settings tile: put the waiting clip on the clipboard. Opens
 * [ClipboardReceiveActivity], so its "Received 42 characters" can be seen.
 */
class ReceiveTileService : TileService() {
    override fun onStartListening() = idle(qsTile)

    override fun onClick() {
        if (isSecure && isLocked) unlockAndRun { open(ClipboardReceiveActivity::class.java) } else open(ClipboardReceiveActivity::class.java)
    }
}

/** Closes the shade and opens one of our invisible activities. */
private fun TileService.open(activity: Class<*>) {
    val intent = Intent(this, activity).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
        startActivityAndCollapse(PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
    } else {
        @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
        startActivityAndCollapse(intent)
    }
}

private fun idle(tile: Tile?) {
    tile ?: return
    tile.state = Tile.STATE_INACTIVE
    tile.updateTile()
}
