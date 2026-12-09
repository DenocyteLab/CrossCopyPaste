package com.crosscopypaste

import java.math.BigInteger
import java.nio.ByteBuffer
import java.security.AlgorithmParameters
import java.security.GeneralSecurityException
import java.security.KeyFactory
import java.security.KeyPairGenerator
import java.security.MessageDigest
import java.security.PrivateKey
import java.security.interfaces.ECPublicKey
import java.security.spec.ECGenParameterSpec
import java.security.spec.ECParameterSpec
import java.security.spec.ECPoint
import java.security.spec.ECPublicKeySpec
import java.security.spec.InvalidParameterSpecException
import javax.crypto.KeyAgreement

/**
 * A browser asking this phone to unlock it (docs/protocol.md, Unlocking a
 * browser with a phone): the request, and the browser's public key, from the
 * QR code. Plain JVM code, so the protocol's test vector checks it.
 */
class PhoneUnlock private constructor(val id: String, private val browserPublic: ByteArray) {
    /** What to send: this phone's public key, and the content key only that browser can open. */
    class Answer(val publicKey: ByteArray, val wrappedKey: ByteArray)

    /**
     * A number for the person to compare on both screens, "482 913": made from
     * the browser's public key, so a link to another key shows another number.
     */
    val number: String
        get() {
            val sum = MessageDigest.getInstance("SHA-256").digest("ccopy v2 unlock code".toByteArray() + browserPublic)
            val n = ((ByteBuffer.wrap(sum).int.toLong() and 0xffffffffL) % 1_000_000).toString().padStart(6, '0')
            return "${n.take(3)} ${n.drop(3)}"
        }

    fun answer(contentKey: ByteArray): Answer = try {
        val pair = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec(CURVE)) }.generateKeyPair()
        val mine = encode((pair.public as ECPublicKey).w)
        Answer(mine, CloudKeys.wrap(wrapKey(pair.private, browserPublic, browserPublic, mine), contentKey))
    } catch (e: GeneralSecurityException) {
        throw AppException("That code isn’t one this app can use. Show a new one in the browser.", cause = e)
    }

    companion object {
        private const val CURVE = "secp256r1"
        private val LINKS = listOf("ccopy://unlock#", "${CloudApi.CLOUD_URL}/approve#")
        private val CODE = Regex("([A-Za-z0-9_-]{22})\\.([A-Za-z0-9_-]{87})")

        /** From ccopy://unlock#<id>.<public key>, or the site's /approve#…; null if it isn't one. */
        fun parse(link: String?): PhoneUnlock? {
            val code = LINKS.firstNotNullOfOrNull { link?.substringAfter(it, "")?.takeIf { c -> c.isNotEmpty() && link.startsWith(it) } }
            val m = code?.let(CODE::matchEntire) ?: return null
            val key = runCatching { E2e.unb64(m.groupValues[2]) }.getOrNull()
            return if (key != null && key.size == 65 && key[0] == 4.toByte()) PhoneUnlock(m.groupValues[1], key) else null
        }

        /** HKDF of what the key pairs share and of both public keys: what wraps the content key. */
        internal fun wrapKey(private: PrivateKey, theirs: ByteArray, browserPublic: ByteArray, phonePublic: ByteArray): ByteArray {
            val shared = KeyAgreement.getInstance("ECDH").run {
                init(private)
                doPhase(decode(theirs), true)
                generateSecret()
            }
            return CloudKeys.hkdf(shared + browserPublic + phonePublic, "ccopy v2 unlock")
        }

        internal val curve: ECParameterSpec by lazy {
            AlgorithmParameters.getInstance("EC").run {
                init(ECGenParameterSpec(CURVE))
                getParameterSpec(ECParameterSpec::class.java)
            }
        }

        /** An uncompressed point: 4, x and y. */
        internal fun encode(point: ECPoint): ByteArray = byteArrayOf(4) + fixed(point.affineX) + fixed(point.affineY)

        private fun fixed(n: BigInteger): ByteArray {
            val b = n.toByteArray()
            return if (b.size > 32) b.copyOfRange(b.size - 32, b.size) else ByteArray(32 - b.size) + b
        }

        /** The public key, if the point is on the curve. */
        private fun decode(point: ByteArray): ECPublicKey {
            val x = BigInteger(1, point.copyOfRange(1, 33))
            val y = BigInteger(1, point.copyOfRange(33, 65))
            val p = (curve.curve.field as java.security.spec.ECFieldFp).p
            val onCurve = x < p && y < p && (y * y - (x * x * x + curve.curve.a * x + curve.curve.b)).mod(p).signum() == 0
            if (!onCurve) throw InvalidParameterSpecException("not a point on the curve")
            return KeyFactory.getInstance("EC").generatePublic(ECPublicKeySpec(ECPoint(x, y), curve)) as ECPublicKey
        }
    }
}
