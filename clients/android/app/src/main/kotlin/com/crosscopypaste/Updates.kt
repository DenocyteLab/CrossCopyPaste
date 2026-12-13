package com.crosscopypaste

/**
 * Update notices (docs/protocol.md): the server names the newest version of
 * each app, and the copy of this app from the website offers it on the home
 * screen when it's newer than its own. The file is the GitHub release's, its
 * address made here from the version, never one the server gives. Google
 * Play's copy offers nothing ([BuildConfig.PLAY]): Play updates it, and its
 * rules forbid an app updating itself, or pointing to another download,
 * outside Play.
 */
object Updates {
    /** The server is asked at most this often (ms): 6 hours. */
    const val EVERY = 6 * 3600_000L

    /** Google Play's listing, in its app; [PLAY_WEB] on a phone without it. */
    const val PLAY_APP = "market://details?id=com.crosscopypaste"
    const val PLAY_WEB = "https://play.google.com/store/apps/details?id=com.crosscopypaste"

    /** Numbers only, so that it can be compared, and put in an address as it is. */
    private val VERSION = Regex("[0-9]{1,6}\\.[0-9]{1,6}\\.[0-9]{1,6}")

    /** Whether [v] is a version as the apps have them: x.y.z. */
    fun isVersion(v: String): Boolean = VERSION.matches(v)

    /**
     * Whether [version] comes after [than], part by part as numbers (0.5.10
     * after 0.5.9). False if either isn't x.y.z: nothing is offered then.
     */
    fun isNewer(version: String, than: String): Boolean {
        if (!isVersion(version) || !isVersion(than)) return false
        val a = version.split('.').map(String::toInt)
        val b = than.split('.').map(String::toInt)
        for (i in a.indices) if (a[i] != b[i]) return a[i] > b[i]
        return false
    }

    /**
     * The version the update card offers: [newest], as the server last named
     * it, when it's newer than [mine]. Null when it isn't, when the server
     * named none, and always in Google Play's copy ([play]).
     */
    fun offer(newest: String?, mine: String, play: Boolean): String? =
        newest?.takeIf { !play && isNewer(it, mine) }

    /**
     * Where "Download update" goes when the server turns this version away,
     * in the copy from the website: the APK of the version the server names
     * ([newest]), if it's newer than [mine]; the website's download page while
     * it names none.
     */
    fun tooOldPage(newest: String?, mine: String): String =
        offer(newest, mine, play = false)?.let(::downloadUrl) ?: (CloudApi.CLOUD_URL + "/download")

    /** Whether to ask the server again, last asked at [asked] (ms; 0 for never): after [EVERY], or if the clock went back. */
    fun due(asked: Long, now: Long): Boolean = now - asked !in 0 until EVERY

    /** The APK of [version] on its GitHub release, as every release names it. */
    fun downloadUrl(version: String): String {
        require(isVersion(version)) { "not a version: $version" }
        return "https://github.com/DenocyteLab/CrossCopyPaste/releases/download/v$version/CrossCopyPaste-v$version.apk"
    }
}
