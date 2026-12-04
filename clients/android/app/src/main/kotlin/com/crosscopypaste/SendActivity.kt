package com.crosscopypaste

import android.app.Activity
import android.content.Intent
import android.os.Bundle

/**
 * Invisible activity that sends text and closes. Not exported itself: the share
 * sheet (ACTION_SEND) and the text-selection menu (ACTION_PROCESS_TEXT) reach it
 * through activity-aliases that [Integration] can switch off.
 */
open class SendActivity : Activity() {
    /** Send the clipboard instead of shared text. Only [ClipboardSendActivity] does. */
    protected open val sendsClipboard = false
    private var waitingForFocus = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (savedInstanceState != null) return finish() // made again: it's being sent
        if (sendsClipboard) {
            // Android only lets the focused app read the clipboard: wait for focus.
            waitingForFocus = true
            return
        }
        val text = when (intent?.action) {
            Intent.ACTION_SEND -> intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
            Intent.ACTION_PROCESS_TEXT -> intent.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString()
            else -> null
        }
        if (text.isNullOrEmpty()) {
            Clips.toast(this, "Nothing to send")
            finish()
        } else {
            send(text)
        }
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus || !waitingForFocus) return
        waitingForFocus = false
        val text = Clips.read(this)
        if (text == null) {
            Clips.toast(this, "The clipboard doesn't contain any text")
            finish()
        } else {
            send(text)
        }
    }

    private fun send(text: String) {
        Clips.send(this, text) { outcome ->
            Clips.toast(this, outcome.message)
            finish()
        }
    }
}

/**
 * Sends the clipboard; launched by the Send tile. Not exported, so other apps
 * can't make CrossCopyPaste send (and overwrite) your clip.
 */
class ClipboardSendActivity : SendActivity() {
    override val sendsClipboard = true
}

/**
 * Receives onto the clipboard and says how much arrived; launched by the
 * Receive tile. Android only shows a background app's toast if the app may
 * post notifications, so the tile opens this (briefly in the foreground)
 * rather than receiving from the tile service, where the message was dropped.
 */
class ClipboardReceiveActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (savedInstanceState != null) return finish() // made again: it's being received
        Clips.receive(this) { outcome ->
            Clips.toast(this, outcome.message)
            finish()
        }
    }
}
