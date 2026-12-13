package com.crosscopypaste

import org.json.JSONException
import org.json.JSONObject

/**
 * What the web UI gives a new device (docs/protocol.md): its server, a one-time
 * token, a one-time secret, which opens the content key that the server hands
 * out for the token, and its name, as `ccopy2-<base64url JSON>`. It arrives as a
 * link (from the QR code) or pasted.
 */
class SetupCode(
    val url: String,
    val token: String,
    /** Opens the content key. */
    val secret: ByteArray,
    val name: String,
    /** When the token lapses if unused, in ms since 1970. */
    val expires: Long,
    /** The SHA-256 of the server's own CA certificate, if that's what it uses at [url]; null otherwise. */
    val caSha256: ByteArray? = null,
) {
    /** "clips.example.com" or "192.168.1.10:8443". */
    val host: String get() = url.removePrefix("https://")

    companion object {
        private const val PREFIX = "ccopy2-"
        private val SERVER_URL = run {
            val label = "[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?"
            Regex("https://(\\[[0-9a-f:.]+]|$label(?:\\.$label)*)(?::([1-9][0-9]{0,4}))?")
        }
        private val CLOUD_HOST = CloudApi.CLOUD_URL.removePrefix("https://")

        /** A setup code's last second: the year 9999. */
        private const val LATEST = 253_402_300_799.0

        /**
         * Whether [s] is a server's address exactly as a browser writes it:
         * `https://host[:port]`, in lower case, and nothing that could make it
         * read as another one. Under the Cloud's name, only the Cloud's own
         * address: any other port or name there would be taken for a server
         * of somebody's own, and joined without asking whose account it is,
         * with a certificate of its own.
         */
        fun isServerUrl(s: String): Boolean {
            val m = SERVER_URL.matchEntire(s) ?: return false
            val host = m.groupValues[1]
            val port = m.groupValues[2]
            if ((host == CLOUD_HOST || host.endsWith(".$CLOUD_HOST")) && s != CloudApi.CLOUD_URL) return false
            return host.length <= 253 && (port.isEmpty() || (port.toInt() <= 65535 && port != "443"))
        }

        private val BASE64URL = Regex("^[A-Za-z0-9_-]+=*$")

        /**
         * Reads a setup code, or a link that carries one (`ccopy://setup#ccopy2-…`,
         * `https://server/join#ccopy2-…`). Null if [text] isn't one, or is a link
         * to one server with a code for another.
         */
        fun parse(text: String?): SetupCode? {
            val code = parseCode(text?.trim()?.substringAfterLast('#')) ?: return null
            val link = text.orEmpty().trim().substringBeforeLast('#', "")
            return code.takeIf { !link.startsWith("https:", ignoreCase = true) || link == "${it.url}/join" }
        }

        private fun parseCode(raw: String?): SetupCode? {
            if (raw == null) return null
            if (!raw.startsWith(PREFIX)) return null
            val body = raw.substring(PREFIX.length)
            if (!BASE64URL.matches(body)) return null
            return try {
                val o = JSONObject(String(E2e.unb64(body), Charsets.UTF_8))
                if (o.optInt("v") != 2) return null
                val url = o.getString("u")
                val token = o.getString("t")
                val secret = E2e.unb64(o.getString("k"))
                val name = o.getString("n")
                val expires = o.get("e")
                if (!isServerUrl(url) || ServerClient.normalizeUrl(url) != url) return null
                if (token.isBlank() || expires !is Number || !(expires.toDouble() > 0 && expires.toDouble() <= LATEST)) return null
                if (name.any { it.isISOControl() || Character.getType(it) == Character.FORMAT.toInt() }) return null
                if (secret.size != E2e.KEY_BYTES) return null
                val ca = if (o.has("c")) E2e.unb64(o.getString("c")).also { if (it.size != 32) return null } else null
                // The Cloud's certificate is a public one.
                if (ca != null && url == CloudApi.CLOUD_URL) return null
                // A longer name is cut, as the server cuts it, not refused.
                SetupCode(url, token, secret, DeviceName.cut(name), expires.toLong() * 1000, ca)
            } catch (e: JSONException) {
                null
            } catch (e: IllegalArgumentException) {
                null
            }
        }
    }
}
