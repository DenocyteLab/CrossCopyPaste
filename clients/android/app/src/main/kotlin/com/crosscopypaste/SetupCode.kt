package com.crosscopypaste

import org.json.JSONException
import org.json.JSONObject

/**
 * What the web UI gives a new device (docs/protocol.md): its server, its own
 * token, the content key and its name, as `ccopy1-<base64url JSON>`. It arrives
 * as a `ccopy://setup#…` link (from the QR code's join page) or pasted.
 */
class SetupCode(
    val url: String,
    val token: String,
    /** The content key, base64url. */
    val key: String,
    val name: String,
    /** When the token lapses if unused, in ms since 1970. */
    val expires: Long,
    /** The SHA-256 of the server's own CA certificate, if that's what it uses at [url]; null otherwise. */
    val caSha256: ByteArray? = null,
) {
    val keyBytes: ByteArray get() = E2e.unb64(key)

    /** "clips.example.com" or "192.168.1.10:8443". */
    val host: String get() = url.removePrefix("https://")

    companion object {
        private const val PREFIX = "ccopy1-"
        private val SERVER_URL = run {
            val label = "[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?"
            Regex("https://(\\[[0-9a-f:.]+]|$label(?:\\.$label)*)(?::([1-9][0-9]{0,4}))?")
        }

        /** A setup code's last second: the year 9999. */
        private const val LATEST = 253_402_300_799.0
        private const val MAX_NAME = 40

        /**
         * Whether [s] is a server's address exactly as a browser writes it:
         * `https://host[:port]`, in lower case, and nothing that could make it
         * read as another one.
         */
        fun isServerUrl(s: String): Boolean {
            val m = SERVER_URL.matchEntire(s) ?: return false
            val port = m.groupValues[2]
            return m.groupValues[1].length <= 253 && (port.isEmpty() || (port.toInt() <= 65535 && port != "443"))
        }

        private val BASE64URL = Regex("^[A-Za-z0-9_-]+=*$")

        /**
         * Reads a setup code, or a link that carries one (`ccopy://setup#ccopy1-…`,
         * `https://server/join#ccopy1-…`). Null if [text] isn't one.
         */
        fun parse(text: String?): SetupCode? {
            val raw = text?.trim()?.substringAfterLast('#') ?: return null
            if (!raw.startsWith(PREFIX)) return null
            val body = raw.substring(PREFIX.length)
            if (!BASE64URL.matches(body)) return null
            return try {
                val o = JSONObject(String(E2e.unb64(body), Charsets.UTF_8))
                if (o.optInt("v") != 1) return null
                val url = o.getString("u")
                val token = o.getString("t")
                val key = o.getString("k")
                val name = o.getString("n")
                val expires = o.get("e")
                if (!isServerUrl(url) || ServerClient.normalizeUrl(url) != url) return null
                if (token.isBlank() || expires !is Number || !(expires.toDouble() > 0 && expires.toDouble() <= LATEST)) return null
                if (name.codePointCount(0, name.length) > MAX_NAME || name.any { it.isISOControl() || Character.getType(it) == Character.FORMAT.toInt() }) return null
                if (E2e.unb64(key).size != E2e.KEY_BYTES) return null
                val ca = if (o.has("c")) E2e.unb64(o.getString("c")).also { if (it.size != 32) return null } else null
                // The Cloud's certificate is a public one.
                if (ca != null && url == CloudApi.CLOUD_URL) return null
                SetupCode(url, token, key, name, expires.toLong() * 1000, ca)
            } catch (e: JSONException) {
                null
            } catch (e: IllegalArgumentException) {
                null
            }
        }
    }
}
