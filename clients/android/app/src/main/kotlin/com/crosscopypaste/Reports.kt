package com.crosscopypaste

import android.content.Context
import android.os.Build
import java.util.concurrent.Executors

/**
 * Problem reports: when something goes wrong here, the server hears what kind
 * of problem it was (never what was copied), unless the account turned them
 * off on its Account page. At most one of each kind every 10 minutes. A spell
 * without the server is reported once it can be reached again.
 */
object Reports {
    private const val PREFS = "reports"
    private const val KEY_ON = "on"
    private const val KEY_OFFLINE = "offline"
    private const val GAP = 10 * 60_000L
    private val worker = Executors.newSingleThreadExecutor()

    /** This phone's system, as reports name it: "Android 17". */
    val system: String get() = "Android ${Build.VERSION.RELEASE}"

    /** The account's choice, from its latest device info. */
    fun allowed(context: Context, on: Boolean) {
        prefs(context).edit().putBoolean(KEY_ON, on).apply()
    }

    /** Reports a kind of problem: "decrypt-failed", "offline" or "clipboard-failed". */
    fun problem(context: Context, kind: String) {
        val app = context.applicationContext
        val p = prefs(app)
        if (!p.getBoolean(KEY_ON, true)) return
        val now = System.currentTimeMillis()
        if (now - p.getLong("last_$kind", 0) < GAP) return
        p.edit().putLong("last_$kind", now).apply()
        worker.execute {
            runCatching {
                val settings = Settings(app)
                if (settings.isSetUp) settings.client(watch = false).report(kind, system)
            }
        }
    }

    /** A request reached the server ([ok]), or couldn't. */
    fun reached(context: Context, ok: Boolean) {
        val p = prefs(context)
        val wasOffline = p.getBoolean(KEY_OFFLINE, false)
        if (ok == !wasOffline) return
        p.edit().putBoolean(KEY_OFFLINE, !ok).apply()
        if (ok) problem(context, "offline")
    }

    private fun prefs(context: Context) = context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
}
