package com.crosscopypaste

import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import java.net.InetAddress

/**
 * Android 17+ only lets an app reach devices on the local network after the
 * user allows it. That's only needed when the server is used directly on
 * your network; through a Cloudflare Tunnel it's an ordinary internet
 * address. The app asks when it first connects; the tiles and share target
 * can't ask, so they explain instead.
 */
object LocalNetwork {
    // Spelled out: Manifest.permission.ACCESS_LOCAL_NETWORK only exists in API 37's SDK classes.
    const val PERMISSION = "android.permission.ACCESS_LOCAL_NETWORK"

    private val LOCAL_SUFFIXES = listOf(".local", ".lan", ".home.arpa", ".internal", ".localhost")

    fun isAllowed(context: Context): Boolean =
        Build.VERSION.SDK_INT < Build.VERSION_CODES.CINNAMON_BUN || context.checkSelfPermission(PERMISSION) == PackageManager.PERMISSION_GRANTED

    /** Whether reaching [serverUrl] needs the permission and doesn't have it: false means go ahead. */
    fun allowedFor(context: Context, serverUrl: String): Boolean = !isLocal(serverUrl) || isAllowed(context)

    /** A private IP, a .local-style name or a bare hostname: somewhere on your own network. */
    fun isLocal(serverUrl: String): Boolean {
        val host = serverUrl.removePrefix("https://").substringBefore('/').let {
            if (it.startsWith("[")) it.substringAfter('[').substringBefore(']') else it.substringBefore(':')
        }.lowercase()
        if (host.isEmpty()) return false
        if (host.all { it.isDigit() || it == '.' } || ':' in host) {
            val ip = runCatching { InetAddress.getByName(host) }.getOrNull() ?: return false
            return ip.isSiteLocalAddress || ip.isLinkLocalAddress || ip.isLoopbackAddress ||
                (ip.address.size == 16 && (ip.address[0].toInt() and 0xfe) == 0xfc) || // fc00::/7
                (ip.address.size == 4 && (ip.address[0].toInt() and 0xff) == 100 && (ip.address[1].toInt() and 0xc0) == 64) // 100.64/10 (Tailscale)
        }
        return '.' !in host || LOCAL_SUFFIXES.any { host.endsWith(it) }
    }
}
