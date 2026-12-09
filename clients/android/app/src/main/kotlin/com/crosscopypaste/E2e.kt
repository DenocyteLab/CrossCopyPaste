package com.crosscopypaste

import org.json.JSONException
import org.json.JSONObject
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction
import java.security.GeneralSecurityException
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec

/**
 * End-to-end encryption of clips (docs/protocol.md): AES-256-GCM with the
 * content key, a fresh 12-byte IV per clip and "ccopy v2 clip" as additional
 * data. Inside are a line of JSON saying who sent it and when, and the text.
 * The server only ever sees the result.
 */
object E2e {
    private val AAD = "ccopy v2 clip".toByteArray(Charsets.UTF_8)

    /** How much that line may take, with the line break after it (the server allows for as much above the plan's clip size). */
    const val MAX_HEADER = 256
    private const val MAX_NAME = 40
    private val APP = Regex("[a-z0-9./_+-]{0,32}")
    private const val IV_BYTES = 12
    private const val TAG_BITS = 128
    private val random = SecureRandom()

    const val KEY_BYTES = 32

    /** A clip as sent to the server; [chars] is only for the device list. */
    data class Sealed(val iv: String, val data: String, val chars: Int)

    /**
     * What a clip says about itself, encrypted with it, so that the server can't
     * change it: when it was sent ([at], ms), by whom, with which app ("" for the web UI).
     */
    data class Header(val at: Long, val from: String, val app: String)

    /** A clip, decrypted. */
    data class Opened(val header: Header, val text: String)

    fun seal(key: ByteArray, text: String, header: Header): Sealed {
        val iv = ByteArray(IV_BYTES).also(random::nextBytes)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, SecretKeySpec(key, "AES"), GCMParameterSpec(TAG_BITS, iv))
        cipher.updateAAD(AAD)
        val line = JSONObject().put("at", header.at).put("from", cleanName(header.from)).put("app", header.app).toString()
        val data = cipher.doFinal("$line\n$text".toByteArray(Charsets.UTF_8))
        return Sealed(b64(iv), b64(data), chars(text))
    }

    /**
     * Decrypts a clip; a [AppException] of kind DECRYPT if it wasn't sealed with
     * [key], or is from further from [now] than [maxAge] (ms): the server may have kept it.
     */
    fun open(key: ByteArray, iv: String, data: String, now: Long, maxAge: Long): Opened {
        val plain = try {
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, SecretKeySpec(key, "AES"), GCMParameterSpec(TAG_BITS, unb64(iv)))
            cipher.updateAAD(AAD)
            cipher.doFinal(unb64(data))
        } catch (e: GeneralSecurityException) {
            throw decryptError(e)
        } catch (e: IllegalArgumentException) {
            throw decryptError(e)
        }
        val clip = try {
            val end = (0 until minOf(plain.size, MAX_HEADER)).firstOrNull { plain[it] == '\n'.code.toByte() } ?: throw decryptError(null)
            val h = JSONObject(utf8(plain, 0, end))
            val at = h.get("at")
            val from = h.get("from")
            val app = h.get("app")
            if (!(at is Int || at is Long) || from !is String || app !is String) throw decryptError(null)
            Opened(Header((at as Number).toLong(), cleanName(from), app.takeIf(APP::matches).orEmpty()), utf8(plain, end + 1, plain.size))
        } catch (e: CharacterCodingException) {
            throw decryptError(e)
        } catch (e: JSONException) {
            throw decryptError(e)
        }
        val at = clip.header.at
        if (at < now - maxAge || at > now + maxAge) {
            throw AppException("A clip was too old, so it wasn't used. If you just sent it, check the date and time on both devices.", AppException.Kind.DECRYPT)
        }
        return clip
    }

    private fun utf8(bytes: ByteArray, from: Int, to: Int): String = Charsets.UTF_8.newDecoder()
        .onMalformedInput(CodingErrorAction.REPORT)
        .onUnmappableCharacter(CodingErrorAction.REPORT)
        .decode(ByteBuffer.wrap(bytes, from, to - from))
        .toString()

    /** A name without characters that don't show, at most 40 long. */
    internal fun cleanName(name: String): String {
        val shown = name.codePoints().filter { !Character.isISOControl(it) && Character.getType(it) != Character.FORMAT.toInt() }.limit(MAX_NAME.toLong()).toArray()
        return String(shown, 0, shown.size)
    }

    /** Characters as people count them, not UTF-16 units. */
    fun chars(text: String): Int = text.codePointCount(0, text.length)

    fun b64(bytes: ByteArray): String = Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)

    /** Unpadded or padded base64url; IllegalArgumentException if it isn't. */
    fun unb64(text: String): ByteArray = Base64.getUrlDecoder().decode(text.trimEnd('='))

    private fun decryptError(cause: Throwable?) = DecryptException(
        "A clip couldn't be decrypted. It was sent with a different secret. If you changed the secret, set the device that sent it up again.",
        cause,
    )
}
