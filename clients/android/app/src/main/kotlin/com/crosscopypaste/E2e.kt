package com.crosscopypaste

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
 * content key from the setup code, a fresh 12-byte IV per clip and
 * "ccopy v1 clip" as additional data. The server only ever sees the result.
 */
object E2e {
    private val AAD = "ccopy v1 clip".toByteArray(Charsets.UTF_8)
    private const val IV_BYTES = 12
    private const val TAG_BITS = 128
    private val random = SecureRandom()

    const val KEY_BYTES = 32

    /** A clip as sent to the server; [chars] is only for the device list. */
    data class Sealed(val iv: String, val data: String, val chars: Int)

    fun seal(key: ByteArray, text: String): Sealed {
        val iv = ByteArray(IV_BYTES).also(random::nextBytes)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, SecretKeySpec(key, "AES"), GCMParameterSpec(TAG_BITS, iv))
        cipher.updateAAD(AAD)
        val data = cipher.doFinal(text.toByteArray(Charsets.UTF_8))
        return Sealed(b64(iv), b64(data), chars(text))
    }

    /** Decrypts a clip; a [AppException] of kind DECRYPT if it wasn't sealed with [key]. */
    fun open(key: ByteArray, iv: String, data: String): String {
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
        return try {
            Charsets.UTF_8.newDecoder()
                .onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT)
                .decode(ByteBuffer.wrap(plain))
                .toString()
        } catch (e: CharacterCodingException) {
            throw decryptError(e)
        }
    }

    /** Characters as people count them, not UTF-16 units. */
    fun chars(text: String): Int = text.codePointCount(0, text.length)

    fun b64(bytes: ByteArray): String = Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)

    /** Unpadded or padded base64url; IllegalArgumentException if it isn't. */
    fun unb64(text: String): ByteArray = Base64.getUrlDecoder().decode(text.trimEnd('='))

    private fun decryptError(cause: Throwable) = AppException(
        "A clip couldn't be decrypted. It was sent with a different secret. If you changed the secret, set the device that sent it up again.",
        AppException.Kind.DECRYPT,
        cause,
    )
}
