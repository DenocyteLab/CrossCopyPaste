package com.crosscopypaste

import java.text.DateFormat
import java.util.Calendar
import java.util.Date

/** Times as the web UI writes them. */
object Format {
    private const val MINUTE = 60_000L
    private const val HOUR = 60 * MINUTE

    /** "Just now", "2 min ago", "3 h ago", "Yesterday", "3 days ago", or a date. */
    fun ago(then: Long, now: Long = System.currentTimeMillis()): String {
        val d = (now - then).coerceAtLeast(0)
        if (d < MINUTE) return "Just now"
        if (d < HOUR) return "${d / MINUTE} min ago"
        val days = daysBetween(then, now)
        return when {
            days == 0 -> "${d / HOUR} h ago"
            days == 1 -> "Yesterday"
            days < 7 -> "$days days ago"
            else -> DateFormat.getDateInstance(DateFormat.MEDIUM).format(Date(then))
        }
    }

    /** A day, as dates read in this phone's language: "1 Dec 2026" (or "Dec 1, 2026"). */
    fun day(t: Long): String = DateFormat.getDateInstance(DateFormat.MEDIUM).format(Date(t))

    /** The same with the month written out: "9 January 2027". */
    fun longDay(t: Long): String = DateFormat.getDateInstance(DateFormat.LONG).format(Date(t))

    /** When something was last used, after "Used": "today", "yesterday", "3 days ago" or "on 1 Dec 2026". */
    fun usedOn(then: Long, now: Long = System.currentTimeMillis()): String {
        val days = daysBetween(then, now)
        return when {
            days <= 0 -> "today"
            days == 1 -> "yesterday"
            days < 7 -> "$days days ago"
            else -> "on ${day(then)}"
        }
    }

    /** Time left: "45 s", "8 min", "1 h 20 min". */
    fun left(ms: Long): String {
        val s = ((ms + 999) / 1000).coerceAtLeast(0)
        if (s < 60) return "$s s"
        val m = (s + 59) / 60
        if (m < 60) return "$m min"
        return if (m % 60 == 0L) "${m / 60} h" else "${m / 60} h ${m % 60} min"
    }

    private fun daysBetween(then: Long, now: Long): Int {
        fun dayStart(t: Long) = Calendar.getInstance().apply {
            timeInMillis = t
            set(Calendar.HOUR_OF_DAY, 0)
            set(Calendar.MINUTE, 0)
            set(Calendar.SECOND, 0)
            set(Calendar.MILLISECOND, 0)
        }.timeInMillis
        return Math.round((dayStart(now) - dayStart(then)) / (24.0 * HOUR)).toInt()
    }
}
