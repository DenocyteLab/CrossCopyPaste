package com.crosscopypaste

import com.sun.net.httpserver.HttpsConfigurator
import com.sun.net.httpserver.HttpsServer
import org.bouncycastle.asn1.ASN1EncodableVector
import org.bouncycastle.asn1.ASN1Integer
import org.bouncycastle.asn1.DERBitString
import org.bouncycastle.asn1.DERSequence
import org.bouncycastle.asn1.x500.X500Name
import org.bouncycastle.asn1.x509.AlgorithmIdentifier
import org.bouncycastle.asn1.x509.BasicConstraints
import org.bouncycastle.asn1.x509.Extension
import org.bouncycastle.asn1.x509.Extensions
import org.bouncycastle.asn1.x509.GeneralName
import org.bouncycastle.asn1.x509.GeneralNames
import org.bouncycastle.asn1.x509.SubjectPublicKeyInfo
import org.bouncycastle.asn1.x509.Time
import org.bouncycastle.asn1.x509.V3TBSCertificateGenerator
import org.bouncycastle.asn1.x9.X9ObjectIdentifiers
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.Closeable
import java.net.InetAddress
import java.net.InetSocketAddress
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.Signature
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import java.util.Date
import java.util.concurrent.CopyOnWriteArrayList
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext

/**
 * A stand-in server on this computer, for what the app asks and how it takes
 * the answers: [answer] answers each request, and [requests] keeps them. Over
 * HTTPS like a real one, with a certificate made here that [client] trusts
 * (as its own CA, as on a server of your own).
 */
class FakeServer(private val answer: (Request) -> Pair<Int, Any>) : Closeable {
    /** What was asked: [bearer] is the token it came with, [app] its X-Ccopy-App, [body] its JSON. */
    class Request(val method: String, val path: String, val bearer: String?, val body: JSONObject?, val app: String? = null)

    val requests = CopyOnWriteArrayList<Request>()
    private val cert: X509Certificate
    private val server: HttpsServer

    init {
        val keys = KeyPairGenerator.getInstance("EC").apply { initialize(256) }.generateKeyPair()
        cert = selfSigned(keys)
        val store = KeyStore.getInstance("PKCS12").apply {
            load(null, null)
            setKeyEntry("server", keys.private, PASSWORD, arrayOf(cert))
        }
        val tls = SSLContext.getInstance("TLS").apply {
            init(KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()).apply { init(store, PASSWORD) }.keyManagers, null, null)
        }
        server = HttpsServer.create(InetSocketAddress(InetAddress.getLoopbackAddress(), 0), 0)
        server.httpsConfigurator = HttpsConfigurator(tls)
        server.createContext("/") { ex ->
            val (code, json) = try {
                val text = ex.requestBody.readBytes().toString(Charsets.UTF_8)
                val r = Request(
                    ex.requestMethod,
                    ex.requestURI.path,
                    ex.requestHeaders.getFirst("Authorization")?.removePrefix("Bearer "),
                    text.ifEmpty { null }?.let(::JSONObject),
                    ex.requestHeaders.getFirst("X-Ccopy-App"),
                )
                requests += r
                answer(r)
            } catch (e: Throwable) {
                500 to JSONObject().put("error", "the fake server failed: $e")
            }
            val bytes = json.toString().toByteArray(Charsets.UTF_8)
            ex.responseHeaders.add("Content-Type", "application/json")
            ex.sendResponseHeaders(code, if (bytes.isEmpty()) -1 else bytes.size.toLong())
            ex.responseBody.use { it.write(bytes) }
        }
        server.start()
    }

    val url: String get() = "https://127.0.0.1:${server.address.port}"

    /** Its certificate (DER), as a phone set up with it keeps it. */
    val ca: ByteArray get() = cert.encoded

    /** The SHA-256 of its certificate, as a setup code for it says ([SetupCode.caSha256]). */
    val caSha256: ByteArray get() = java.security.MessageDigest.getInstance("SHA-256").digest(cert.encoded)

    /** A client of this server, with [token] if it's a device's; [app] as it says what it is. */
    fun client(token: String = "", app: String = "android/test", key: ByteArray = ByteArray(0), clipBytes: Long = 0, deadline: Long = ServerClient.DEADLINE) =
        ServerClient(url, token, key, caBytes = ca, app = app, clipBytes = clipBytes, deadline = deadline)

    override fun close() = server.stop(0)

    private companion object {
        val PASSWORD = "test".toCharArray()

        /** A CA's certificate for 127.0.0.1, signed by itself, good for an hour. */
        fun selfSigned(keys: java.security.KeyPair): X509Certificate {
            val now = System.currentTimeMillis()
            val name = X500Name("CN=Fake server")
            val algorithm = AlgorithmIdentifier(X9ObjectIdentifiers.ecdsa_with_SHA256)
            val tbs = V3TBSCertificateGenerator().apply {
                setSerialNumber(ASN1Integer(now))
                setSignature(algorithm)
                setIssuer(name)
                setSubject(name)
                setStartDate(Time(Date(now - 60_000)))
                setEndDate(Time(Date(now + 3600_000)))
                setSubjectPublicKeyInfo(SubjectPublicKeyInfo.getInstance(keys.public.encoded))
                setExtensions(
                    Extensions(
                        arrayOf(
                            Extension(Extension.basicConstraints, true, BasicConstraints(true).encoded),
                            Extension(Extension.subjectAlternativeName, false, GeneralNames(GeneralName(GeneralName.iPAddress, "127.0.0.1")).encoded),
                        ),
                    ),
                )
            }.generateTBSCertificate()
            val signature = Signature.getInstance("SHA256withECDSA").apply {
                initSign(keys.private)
                update(tbs.encoded)
            }.sign()
            val der = DERSequence(ASN1EncodableVector().apply { add(tbs); add(algorithm); add(DERBitString(signature)) }).encoded
            return CertificateFactory.getInstance("X.509").generateCertificate(ByteArrayInputStream(der)) as X509Certificate
        }
    }
}
