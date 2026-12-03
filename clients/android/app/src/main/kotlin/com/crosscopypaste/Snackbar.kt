package com.crosscopypaste

import android.app.Activity
import android.view.LayoutInflater
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.TextView

/**
 * A short message at the bottom of the screen for a few seconds, like
 * "Sent 87 characters", so the status line above stays about the connection.
 * Screen readers announce it (a polite live region).
 */
class Snackbar(private val activity: Activity) {
    private val view: View by lazy {
        val content = activity.findViewById<ViewGroup>(android.R.id.content)
        LayoutInflater.from(activity).inflate(R.layout.snackbar, content, false).also { content.addView(it) }
    }
    private val hide = Runnable { dismiss() }

    /** Shows [text], with a tick when [ok]; [animate] is off for screenshots. */
    fun show(text: CharSequence, ok: Boolean, animate: Boolean = true) {
        val v = view
        v.removeCallbacks(hide)
        v.findViewById<View>(R.id.snackbar_check).visibility = if (ok) View.VISIBLE else View.GONE
        v.findViewById<TextView>(R.id.snackbar_text).text = text
        (v.layoutParams as ViewGroup.MarginLayoutParams).bottomMargin = dp(24) + bottomInset()
        v.requestLayout()
        v.animate().cancel()
        if (v.visibility != View.VISIBLE || v.alpha < 1f) {
            v.visibility = View.VISIBLE
            if (animate) {
                v.alpha = 0f
                v.translationY = dp(16).toFloat()
                v.animate().alpha(1f).translationY(0f).setDuration(180).start()
            } else {
                v.alpha = 1f
                v.translationY = 0f
            }
        }
        v.postDelayed(hide, SHOW_MS)
    }

    fun dismiss() {
        val v = view
        v.removeCallbacks(hide)
        if (v.visibility != View.VISIBLE) return
        v.animate().alpha(0f).translationY(dp(16).toFloat()).setDuration(160).withEndAction { v.visibility = View.GONE }.start()
    }

    private fun bottomInset(): Int {
        val insets = activity.window.decorView.rootWindowInsets ?: return 0
        return if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.R) {
            insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.ime()).bottom
        } else {
            @Suppress("DEPRECATION")
            insets.systemWindowInsetBottom
        }
    }

    private fun dp(v: Int) = (v * activity.resources.displayMetrics.density).toInt()

    private companion object {
        const val SHOW_MS = 4000L
    }
}
