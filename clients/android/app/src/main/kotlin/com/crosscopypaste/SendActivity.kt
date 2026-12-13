package com.crosscopypaste

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.graphics.Typeface
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowManager
import android.view.accessibility.AccessibilityManager
import android.view.accessibility.AccessibilityNodeInfo
import android.view.animation.LinearInterpolator
import android.widget.LinearLayout
import android.widget.TextView
import android.window.OnBackInvokedCallback
import android.window.OnBackInvokedDispatcher

/**
 * Sends text, and says how it went on a card at the bottom, over the app the
 * text came from: "Sending…", then "Sent 87 characters" or what went wrong.
 * Then it closes by itself, and the user is back in that app; a tap on it
 * opens Cross Copy Paste instead. Back while it's sending hides it, and how
 * it went shows as a toast once it's done. Every send shows, so one the user
 * didn't start (another app starting this one) is seen. Not exported itself:
 * the share sheet (ACTION_SEND) and the text-selection menu
 * (ACTION_PROCESS_TEXT) reach it through activity-aliases that [Integration]
 * can switch off.
 */
open class SendActivity : Activity() {
    /** Send the clipboard instead of shared text. Only [ClipboardSendActivity] does. */
    protected open val sendsClipboard = false
    private var waitingForFocus = false
    private val handler = Handler(Looper.getMainLooper())

    /** Just finish: back to the app underneath, which never left. Text selection gets "cancelled", so its text stays as it is. */
    private val close = Runnable { finish() }
    private var spin: ValueAnimator? = null

    /**
     * A send under way. Back hides the card then, but this stays in front
     * until the send ends, to say how it went as a toast: Android drops the
     * toast of an app that's gone to the background (and that may not post
     * notifications), and a failure would go unseen. Back again closes it at
     * once, and the toast is best effort, as before.
     */
    private var sending = false
    private var hidden = false

    /** Back while sending, on Android 13 and later; older ones call [onBackPressed]. */
    private var backWhileSending: OnBackInvokedCallback? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (savedInstanceState != null) return finish() // made again: it's being sent
        showCard()
        if (sendsClipboard) {
            // Android only lets the focused app read the clipboard: wait for focus.
            waitingForFocus = true
            show(null)
            return
        }
        val text = when (intent?.action) {
            Intent.ACTION_SEND -> intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
            Intent.ACTION_PROCESS_TEXT -> intent.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString()
            else -> null
        }
        if (text.isNullOrEmpty()) show(Clips.Outcome(false, "Nothing to send")) else send(text)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus || !waitingForFocus) return
        waitingForFocus = false
        val text = Clips.read(this)
        if (text == null) show(Clips.Outcome(false, "The clipboard doesn't contain any text")) else send(text)
    }

    override fun onDestroy() {
        handler.removeCallbacks(close)
        spin?.cancel()
        super.onDestroy()
    }

    @SuppressLint("GestureBackNavigation")
    @Deprecated("Framework back handling, for Android 12 and older")
    override fun onBackPressed() {
        if (sending && !hidden) hide() else finish()
    }

    private fun send(text: String) {
        show(null)
        sending = true
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            backWhileSending = OnBackInvokedCallback { hide() }.also {
                onBackInvokedDispatcher.registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT, it)
            }
        }
        val app = applicationContext
        // Closing the card (a tap, or Back twice) doesn't stop the send: what happened then shows as a toast.
        Clips.send(this, text) { outcome ->
            sending = false
            stopCatchingBack()
            when {
                isFinishing || isDestroyed -> Clips.toast(app, outcome.message)
                // Hidden by Back: said while this is still in front, where Android shows it.
                hidden -> {
                    Clips.toast(app, outcome.message)
                    finish()
                }
                else -> show(outcome)
            }
        }
    }

    /** Back while sending: the card goes, taking no room and no taps, until the send ends. */
    private fun hide() {
        hidden = true
        stopCatchingBack()
        spin?.cancel()
        findViewById<View>(R.id.send_root).visibility = View.GONE
    }

    private fun stopCatchingBack() {
        val callback = backWhileSending ?: return
        backWhileSending = null
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) onBackInvokedDispatcher.unregisterOnBackInvokedCallback(callback)
    }

    /**
     * The card at the bottom, in a window only as tall as it, over the app
     * underneath. Not touch-modal: a tap anywhere else reaches that app, even
     * while a slow send is under way. An ordinary activity window in that
     * app's task (no overlay, no permission), so Back closes it as any other
     * (while it's sending, Back hides it first: [sending]).
     */
    private fun showCard() {
        setContentView(R.layout.send_card)
        val density = resources.displayMetrics.density
        window.attributes = window.attributes.apply {
            width = ViewGroup.LayoutParams.MATCH_PARENT
            height = ViewGroup.LayoutParams.WRAP_CONTENT
            gravity = Gravity.BOTTOM
            // The card 24dp above the navigation bar, as the snackbar in the app: 12dp here, and 12dp of room for its shadow.
            y = (12 * density).toInt()
            flags = flags or WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL
            // Laid out above the navigation bar and the keyboard, whichever way this Android version would lay it out.
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) fitInsetsTypes = WindowInsets.Type.systemBars() or WindowInsets.Type.ime()
        }
        // Should the window reach under the navigation bar after all, the card keeps clear of it.
        val root = findViewById<View>(R.id.send_root)
        val bottom = root.paddingBottom
        root.setOnApplyWindowInsetsListener { v, insets ->
            val under = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.ime()).bottom
            } else {
                @Suppress("DEPRECATION")
                insets.systemWindowInsetBottom
            }
            v.setPadding(v.paddingLeft, v.paddingTop, v.paddingRight, bottom + under)
            insets
        }
        val card = findViewById<View>(R.id.send_card)
        // A tap on the card opens the app; the send goes on, and how it went shows as a toast.
        card.setOnClickListener { openApp() }
        card.accessibilityDelegate = object : View.AccessibilityDelegate() {
            override fun onInitializeAccessibilityNodeInfo(host: View, info: AccessibilityNodeInfo) {
                super.onInitializeAccessibilityNodeInfo(host, info)
                // TalkBack: "Double-tap to open Cross Copy Paste".
                info.addAction(AccessibilityNodeInfo.AccessibilityAction(AccessibilityNodeInfo.ACTION_CLICK, getString(R.string.open_app)))
            }
        }
        if (animate) {
            // In as the snackbar comes in.
            card.alpha = 0f
            card.translationY = 16 * density
            card.animate().alpha(1f).translationY(0f).setDuration(180).start()
        }
    }

    /**
     * The app, in its own task, as its icon opens it: the home screen, or the
     * screen it was left on. The card closes at once.
     */
    private fun openApp() {
        startActivity(
            Intent(this, MainActivity::class.java)
                .setAction(Intent.ACTION_MAIN)
                .addCategory(Intent.CATEGORY_LAUNCHER)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
        finish()
    }

    /**
     * The card: sending ([outcome] null), sent, or what went wrong, worded as
     * the home screen's status card words it. Once there's an outcome it
     * closes by itself: 1.5 s after a send, 4 s after a problem, longer for
     * people whose accessibility settings ask for more time.
     */
    internal fun show(outcome: Clips.Outcome?) {
        val (title, detail) = when {
            outcome == null -> getString(R.string.sending) to null
            outcome.ok -> outcome.message to null
            else -> Clips.problemWords(this, outcome)
        }
        findViewById<TextView>(R.id.send_title).apply {
            text = title
            typeface = Typeface.create(if (detail != null) "sans-serif-medium" else "sans-serif", Typeface.NORMAL)
        }
        findViewById<TextView>(R.id.send_detail).apply {
            text = detail
            visibility = if (detail != null) View.VISIBLE else View.GONE
        }
        // Two lines: the logo and the "!" beside the first, the title.
        findViewById<LinearLayout>(R.id.send_card).gravity = if (detail != null) Gravity.TOP else Gravity.CENTER_VERTICAL
        val spinner = findViewById<View>(R.id.send_spinner)
        spinner.visibility = if (outcome == null) View.VISIBLE else View.GONE
        spin?.cancel()
        spinner.rotation = 0f
        spin = if (outcome == null && animate) {
            ObjectAnimator.ofFloat(spinner, View.ROTATION, 0f, 360f).apply {
                duration = 900
                repeatCount = ValueAnimator.INFINITE
                interpolator = LinearInterpolator()
                start()
            }
        } else {
            null
        }
        findViewById<View>(R.id.send_check).visibility = if (outcome?.ok == true) View.VISIBLE else View.GONE
        findViewById<View>(R.id.send_alert).visibility = if (outcome?.ok == false) View.VISIBLE else View.GONE
        handler.removeCallbacks(close)
        if (outcome != null) handler.postDelayed(close, stays(if (outcome.ok) SENT_MS else PROBLEM_MS))
    }

    /** [ms], or longer if the accessibility settings ask for more time to read. */
    private fun stays(ms: Int): Long = getSystemService(AccessibilityManager::class.java)
        .getRecommendedTimeoutMillis(ms, AccessibilityManager.FLAG_CONTENT_TEXT or AccessibilityManager.FLAG_CONTENT_ICONS)
        .toLong()

    companion object {
        /** How long the card stays once sent, and after a problem (ms). */
        const val SENT_MS = 1500
        const val PROBLEM_MS = 4000

        /** Tests turn this off: a screenshot would wait for an endless spin to finish. */
        @JvmStatic
        var animate = true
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
