package com.crosscopypaste

import android.content.Context
import android.os.Build
import java.util.concurrent.Executors

/**
 * Problem reports: when something goes wrong here, the server hears what kind
 * of problem it was (never what was copied), unless the account turned them
 * off on its Account page. At most one of each kind every 10 minutes. An
 * outage (two or more requests in a row that couldn't reach the server) is
 * reported once it can be reached again; a single failed request isn't.
 */
object Reports {
    private const val PREFS = "reports"
    private const val KEY_ON = "on"
    private const val KEY_OFFLINE = "offline" // before outages counted: removed when one ends
    private const val KEY_FIRST = "offline_first"
    private const val KEY_LAST = "offline_last"
    private const val KEY_COUNT = "offline_count"

    /** How many requests in a row must have failed to report it: one alone is a blip. */
    const val OUTAGE_TRIES = 2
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

    /** A request reached the server ([ok]), or couldn't. When a spell without it that was an outage ([OUTAGE_TRIES]) ends, it's reported. */
    @Synchronized
    fun reached(context: Context, ok: Boolean, now: Long = System.currentTimeMillis()) {
        val p = prefs(context)
        val first = p.getLong(KEY_FIRST, 0)
        if (!ok) {
            val edit = p.edit().putLong(KEY_LAST, now)
            if (first == 0L) edit.putLong(KEY_FIRST, now).putInt(KEY_COUNT, 1) else edit.putInt(KEY_COUNT, p.getInt(KEY_COUNT, 0) + 1)
            edit.apply()
            return
        }
        if (first == 0L) return
        val outage = p.getInt(KEY_COUNT, 0) >= OUTAGE_TRIES
        p.edit().remove(KEY_FIRST).remove(KEY_LAST).remove(KEY_COUNT).remove(KEY_OFFLINE).apply()
        if (outage) problem(context, "offline")
    }

    private fun prefs(context: Context) = context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
}
