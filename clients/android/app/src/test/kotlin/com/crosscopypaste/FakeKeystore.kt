package com.crosscopypaste

import java.io.InputStream
import java.io.OutputStream
import java.security.Key
import java.security.KeyStoreSpi
import java.security.Provider
import java.security.SecureRandom
import java.security.Security
import java.security.cert.Certificate
import java.security.spec.AlgorithmParameterSpec
import java.util.Collections
import java.util.Date
import java.util.Enumeration
import javax.crypto.KeyGenerator
import javax.crypto.KeyGeneratorSpi
import javax.crypto.SecretKey

/**
 * Robolectric has no Android Keystore. This stands in for it, so that what
 * [Settings] seals can be tested: AES keys made by name and kept in memory,
 * for this test run only.
 */
object FakeKeystore {
    /** Puts this one in Android's place (again, for each test: a test runs in a sandbox of its own). */
    fun install() {
        keys.clear()
        Security.removeProvider(NAME)
        Security.addProvider(TheProvider())
    }

    private const val NAME = "AndroidKeyStore"
    private val keys = Collections.synchronizedMap(HashMap<String, SecretKey>())

    private class TheProvider : Provider(NAME, 1.0, "A stand-in for the Android Keystore") {
        init {
            put("KeyStore.$NAME", Store::class.java.name)
            put("KeyGenerator.AES", Generator::class.java.name)
        }
    }

    class Store : KeyStoreSpi() {
        override fun engineGetKey(alias: String, password: CharArray?): Key? = keys[alias]

        override fun engineContainsAlias(alias: String) = alias in keys

        override fun engineIsKeyEntry(alias: String) = alias in keys

        override fun engineDeleteEntry(alias: String) {
            keys.remove(alias)
        }

        override fun engineAliases(): Enumeration<String> = Collections.enumeration(keys.keys.toList())

        override fun engineSize() = keys.size

        override fun engineLoad(stream: InputStream?, password: CharArray?) {}

        override fun engineStore(stream: OutputStream?, password: CharArray?) {}

        override fun engineGetCertificateChain(alias: String): Array<Certificate>? = null

        override fun engineGetCertificate(alias: String): Certificate? = null

        override fun engineGetCreationDate(alias: String): Date? = null

        override fun engineSetKeyEntry(alias: String, key: Key, password: CharArray?, chain: Array<out Certificate>?) = unsupported()

        override fun engineSetKeyEntry(alias: String, key: ByteArray, chain: Array<out Certificate>?) = unsupported()

        override fun engineSetCertificateEntry(alias: String, cert: Certificate) = unsupported()

        override fun engineIsCertificateEntry(alias: String) = false

        override fun engineGetCertificateAlias(cert: Certificate): String? = null

        private fun unsupported(): Nothing = throw UnsupportedOperationException("the stand-in only makes keys")
    }

    /** Makes an AES key and keeps it under the name its KeyGenParameterSpec gives. */
    class Generator : KeyGeneratorSpi() {
        private var alias: String? = null

        override fun engineInit(params: AlgorithmParameterSpec, random: SecureRandom?) {
            // By name, not by class: the spec may come from another sandbox's copy of Android.
            alias = params.javaClass.getMethod("getKeystoreAlias").invoke(params) as String
        }

        override fun engineInit(random: SecureRandom?) = throw UnsupportedOperationException("give a KeyGenParameterSpec")

        override fun engineInit(keysize: Int, random: SecureRandom?) = throw UnsupportedOperationException("give a KeyGenParameterSpec")

        override fun engineGenerateKey(): SecretKey {
            val key = KeyGenerator.getInstance("AES", "SunJCE").apply { init(256) }.generateKey()
            keys[alias ?: throw IllegalStateException("no alias")] = key
            return key
        }
    }
}
