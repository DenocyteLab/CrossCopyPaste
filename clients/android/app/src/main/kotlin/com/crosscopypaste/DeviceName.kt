package com.crosscopypaste

/**
 * Device names, as the server and every app keep them: at most [MAX]
 * characters, cut after that rather than refused. The phone's name from
 * Android's settings, a rename, a setup code's name and the name in a clip's
 * header all go through [cut].
 */
object DeviceName {
    const val MAX = 24

    /**
     * [name] cut to [MAX] characters as people count them (an emoji is one,
     * never cut in half), without the spaces left at its end.
     */
    fun cut(name: String): String {
        val end = if (name.codePointCount(0, name.length) > MAX) name.offsetByCodePoints(0, MAX) else name.length
        return name.substring(0, end).trimEnd()
    }
}
