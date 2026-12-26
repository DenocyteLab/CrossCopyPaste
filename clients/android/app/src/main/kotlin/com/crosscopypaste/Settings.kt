package com.crosscopypaste

import android.content.Context
import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.io.File
import java.security.KeyStore
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * What this phone knows. Kept in app-private storage, never backed up. The
 * device token and the content key are encrypted with a key that lives in
 * the Android Keystore and can't leave it.
 */
class Settings(private val context: Context) {
    private val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)
    private val caFile = File(context.filesDir, "ca.crt")

    val serverUrl: String get() = prefs.getString(KEY_URL, "") ?: ""

    /** "clips.example.com", for messages. */
    val host: String get() = serverUrl.removePrefix("https://")

    /** Signed in to Cross Copy Paste Cloud, not set up with your own server. */
    val isCloud: Boolean get() = serverUrl == CloudApi.CLOUD_URL

    /** The Cloud account, as the server last said; null before it has. */
    var account: AccountInfo?
        get() {
            val email = prefs.getString(KEY_EMAIL, null) ?: return null
            val premium = prefs.getLong(KEY_PREMIUM_BYTES, 0).takeIf { it > 0 }?.let { Limits(it, prefs.getInt(KEY_PREMIUM_DEVICES, 0)) }
            return AccountInfo(
                email = email,
                plan = prefs.getString(KEY_PLAN, "") ?: "",
                limits = Limits(prefs.getLong(KEY_CLIP_BYTES, 0), prefs.getInt(KEY_DEVICES, 0)),
                deviceCount = prefs.getInt(KEY_DEVICE_COUNT, 0),
                premium = premium,
            )
        }
        set(v) {
            prefs.edit().apply {
                if (v == null) {
                    ACCOUNT_KEYS.forEach(::remove)
                } else {
                    putString(KEY_EMAIL, v.email)
                    putString(KEY_PLAN, v.plan)
                    putLong(KEY_CLIP_BYTES, v.limits.clipBytes)
                    putInt(KEY_DEVICES, v.limits.devices)
                    putInt(KEY_DEVICE_COUNT, v.deviceCount)
                    putLong(KEY_PREMIUM_BYTES, v.premium?.clipBytes ?: 0)
                    putInt(KEY_PREMIUM_DEVICES, v.premium?.devices ?: 0)
                }
            }.apply()
        }

    /** This phone's name on the server, as last seen. */
    var deviceName: String
        get() = prefs.getString(KEY_NAME, "") ?: ""
        set(v) = prefs.edit().putString(KEY_NAME, v).apply()

    /** How this phone reaches the server, as the server last said: "local", "web" or "" (not known). */
    var via: String
        get() = prefs.getString(KEY_VIA, "") ?: ""
        set(v) = prefs.edit().putString(KEY_VIA, v).apply()

    /**
     * The plan's clip size, bytes of text, as the server last said (Cloud or
     * your own); 0 before it has. What's sent is checked against it, and what's
     * received is read up to about that much ([ServerClient]).
     */
    var clipBytes: Long
        get() = prefs.getLong(KEY_CLIP_LIMIT, 0)
        set(v) = prefs.edit().putLong(KEY_CLIP_LIMIT, v).apply()

    /** Mark received clips as sensitive so Android hides their preview. */
    var hidePreviews: Boolean
        get() = prefs.getBoolean(KEY_SENSITIVE, true)
        set(v) = prefs.edit().putBoolean(KEY_SENSITIVE, v).apply()

    /** Set up with a server (whether or not the keys can still be read). */
    val isSetUp: Boolean get() = serverUrl.isNotEmpty() && prefs.contains(KEY_TOKEN) && prefs.contains(KEY_CONTENT)

    /** The server's own CA, for using it directly on your network; null to trust the usual authorities only. */
    private var ca: ByteArray?
        get() = caFile.takeIf { it.isFile }?.readBytes()
        set(v) {
            if (v == null) caFile.delete() else caFile.writeBytes(v)
        }

    /** What this phone last sent or received, for the home screen. */
    var lastClip: LastClip?
        get() {
            val at = prefs.getLong(KEY_LAST_AT, 0)
            if (at == 0L) return null
            return LastClip(
                sent = prefs.getBoolean(KEY_LAST_SENT, false),
                from = prefs.getString(KEY_LAST_FROM, null),
                fromApp = prefs.getString(KEY_LAST_APP, null),
                chars = prefs.getInt(KEY_LAST_CHARS, 0),
                at = at,
            )
        }
        set(v) {
            prefs.edit().apply {
                if (v == null) {
                    listOf(KEY_LAST_AT, KEY_LAST_SENT, KEY_LAST_FROM, KEY_LAST_APP, KEY_LAST_CHARS).forEach(::remove)
                } else {
                    putLong(KEY_LAST_AT, v.at)
                    putBoolean(KEY_LAST_SENT, v.sent)
                    putString(KEY_LAST_FROM, v.from)
                    putString(KEY_LAST_APP, v.fromApp)
                    putInt(KEY_LAST_CHARS, v.chars)
                }
            }.apply()
        }

    /**
     * Saves a completed setup (with the phone's own [token] and the content
     * [key]), replacing any earlier one. The join it was ([pendingJoin]) goes
     * in the same write, so it can't be taken for one left unanswered.
     */
    fun saveSetup(code: SetupCode, token: String, key: ByteArray, device: DeviceInfo, ownCa: ByteArray?) {
        val old = leaving(token)
        prefs.edit()
            .putString(KEY_URL, code.url)
            .putString(KEY_TOKEN, Sealer.encrypt(token))
            .putString(KEY_CONTENT, Sealer.encrypt(E2e.b64(key)))
            .putString(KEY_NAME, device.name.ifEmpty { code.name })
            .putString(KEY_VIA, device.via)
            .putLong(KEY_CLIP_LIMIT, device.clipBytes)
            .remove(KEY_PENDING)
            .apply()
        account = device.account
        ca = ownCa
        lastClip = null
        leave(old)
    }

    /**
     * Whether this phone already trusts [ownCa], the certificate a setup code
     * for its own server brought: the one it was set up with there, or none
     * (the usual authorities were enough). If not, somebody answering at the
     * server's address could have made the code ([JoinActivity.asksAccount]).
     */
    fun trustsAlready(ownCa: ByteArray?): Boolean = ownCa == null || ca?.contentEquals(ownCa) == true

    /**
     * A join that has connected but isn't answered yet ([JoinActivity.Pending],
     * as JSON): this phone is a device there already, and the setup code is
     * spent. Kept until it's answered, sealed like the token, so that if
     * Android closes the app meanwhile the question comes back, or the place is
     * given up ([JoinActivity.releaseLeftOver]). Written at once (commit): the
     * app may be closed right after.
     */
    @set:android.annotation.SuppressLint("ApplySharedPref")
    var pendingJoin: String?
        get() = prefs.getString(KEY_PENDING, null)?.let { runCatching { Sealer.decrypt(it) }.getOrNull() }
        set(v) {
            prefs.edit().apply { if (v == null) remove(KEY_PENDING) else putString(KEY_PENDING, Sealer.encrypt(v)) }.commit()
        }

    /**
     * The tokens of passkey sign-ins to the Cloud waiting for the password
     * ([CloudActivity.unlocking]), or left but not yet signed out: this phone
     * is one of the account's devices for each. Kept, sealed, until unlocked
     * (saved: [saveCloud]) or signed out, so that their places are given up
     * if the app is closed meanwhile, or a sign-out fails
     * ([CloudActivity.releaseLeftOver]). A list, so that a new one never
     * takes the place of one still to be given up. The setup this phone has
     * stays as it is until then.
     */
    val pendingUnlocks: List<String>
        get() = prefs.getString(KEY_UNLOCK, null)?.let { runCatching { Sealer.decrypt(it) }.getOrNull() }
            ?.split('\n')?.filter { it.isNotEmpty() }.orEmpty()

    /** Keeps [token] in [pendingUnlocks]. */
    fun keepPendingUnlock(token: String) = changePendingUnlocks { it + token }

    /** Takes [token] out of [pendingUnlocks]: unlocked, or signed out. */
    fun forgetPendingUnlock(token: String) = changePendingUnlocks { it - token }

    /** Written at once, as the app may be closed right after; one change at a time, from any thread. */
    @android.annotation.SuppressLint("ApplySharedPref")
    private fun changePendingUnlocks(change: (List<String>) -> List<String>) {
        synchronized(pendingLock) {
            val edit = prefs.edit()
            if (putPendingUnlocks(edit, change(pendingUnlocks).distinct())) edit.commit()
        }
    }

    /** [tokens], sealed, into [edit]; false if they can't be sealed, to leave what's kept as it is. */
    private fun putPendingUnlocks(edit: SharedPreferences.Editor, tokens: List<String>): Boolean {
        if (tokens.isEmpty()) {
            edit.remove(KEY_UNLOCK)
            return true
        }
        val sealed = runCatching { Sealer.encrypt(tokens.joinToString("\n")) }.getOrNull() ?: return false
        edit.putString(KEY_UNLOCK, sealed)
        return true
    }

    /** Whether [token] is this phone's own, as saved: the device it is now. */
    fun isOwnToken(token: String): Boolean = prefs.getString(KEY_TOKEN, null)?.let { runCatching { Sealer.decrypt(it) }.getOrNull() } == token

    /** What this phone is about to leave for the device [next] is, if it's set up: not that device itself, saved twice. */
    private fun leaving(next: String): ServerClient? {
        if (!isSetUp) return null
        if (isOwnToken(next)) return null
        return runCatching { client() }.getOrNull()
    }

    /** Gives up this phone's place there, best effort: its owner sees it, and can remove it. */
    private fun leave(old: ServerClient?) {
        if (old != null) Clips.run({}) { old.signOut(); "" }
    }

    /**
     * What the Cloud's free and premium plans give, as it last said; until it
     * has, what they gave when this version was made, so that the welcome is
     * whole from the start.
     */
    var cloudPlans: Pair<Limits, Limits>
        get() {
            val free = prefs.getLong(KEY_FREE_BYTES, 0)
            val premium = prefs.getLong(KEY_PREMIUM_PLAN_BYTES, 0)
            if (free == 0L || premium == 0L) return PLANS
            return Limits(free, prefs.getInt(KEY_FREE_DEVICES, 0)) to Limits(premium, prefs.getInt(KEY_PREMIUM_PLAN_DEVICES, 0))
        }
        set(v) {
            prefs.edit().apply {
                putLong(KEY_FREE_BYTES, v.first.clipBytes)
                putInt(KEY_FREE_DEVICES, v.first.devices)
                putLong(KEY_PREMIUM_PLAN_BYTES, v.second.clipBytes)
                putInt(KEY_PREMIUM_PLAN_DEVICES, v.second.devices)
            }.apply()
        }

    /**
     * The newest version of this app that this phone's server last named
     * (GET /api/status, "apps"), for the update card, so that it shows at once
     * when the app opens; null if it named none, or wasn't asked. Kept with
     * the server it came from: a phone set up with another starts afresh.
     */
    val newestApp: String? get() = prefs.getString(KEY_NEWEST, null)?.takeIf { it.isNotEmpty() && newestFromHere }

    /** When this phone's server was last asked for [newestApp], ms; 0 if it never was. */
    val newestAsked: Long get() = if (newestFromHere) prefs.getLong(KEY_NEWEST_ASKED, 0) else 0

    /** Keeps what [server] named ([version]; null for none), asked at [asked]. */
    fun keepNewest(server: String, version: String?, asked: Long) {
        prefs.edit().putString(KEY_NEWEST_SERVER, server).putString(KEY_NEWEST, version.orEmpty()).putLong(KEY_NEWEST_ASKED, asked).apply()
    }

    private val newestFromHere: Boolean get() = serverUrl.isNotEmpty() && prefs.getString(KEY_NEWEST_SERVER, null) == serverUrl

    /** Saves a Cloud sign-in: this phone's own token and the content key, replacing any earlier setup. */
    fun saveCloud(session: CloudSession, email: String) {
        val old = leaving(session.token)
        synchronized(pendingLock) {
            val edit = prefs.edit()
                .putString(KEY_URL, CloudApi.CLOUD_URL)
                .putString(KEY_TOKEN, Sealer.encrypt(session.token))
                .putString(KEY_CONTENT, Sealer.encrypt(E2e.b64(session.contentKey)))
                .putString(KEY_NAME, session.name)
                .putString(KEY_VIA, "web")
                .putString(KEY_EMAIL, email)
                .remove(KEY_CLIP_LIMIT) // the account's, from its first check
            // A passkey's sign-in, unlocked: no longer waiting, in the same write, so it's never given up as one.
            val pending = pendingUnlocks
            if (session.token in pending) putPendingUnlocks(edit, pending - session.token)
            edit.apply()
        }
        ca = null
        lastClip = null
        leave(old)
    }

    /**
     * For a passkey that can't unlock by itself ([PasskeyKey]): what this phone
     * calls itself to the server, if it keeps a key for it. Stays after signing
     * out, when the passkey alone signs in again.
     */
    fun passkeyPhone(credentialId: String): String? = prefs.getString(KEY_PASSKEY + credentialId, null)

    fun keepPasskeyPhone(credentialId: String, phone: String) = prefs.edit().putString(KEY_PASSKEY + credentialId, phone).apply()

    /**
     * The server forgot what it kept for the passkey [credentialId] (it was
     * removed), or for every passkey (null: the password changed), so the
     * password is asked once again: this phone forgets it too.
     */
    fun forgetPasskeyPhones(credentialId: String? = null) {
        val gone = if (credentialId != null) listOf(KEY_PASSKEY + credentialId) else prefs.all.keys.filter { it.startsWith(KEY_PASSKEY) }
        prefs.edit().apply { gone.forEach(::remove) }.apply()
    }

    /**
     * What this phone claims setup codes with ([ServerClient.claim]): 32 random
     * bytes, made the first time and kept, out of backups like the rest, so no
     * other phone has them. Written before the claim goes out (commit, not
     * apply): a claim sent again after a lost answer, even once Android closed
     * the app, has to be the same. Setting up again keeps it.
     */
    fun claimKey(): ByteArray = synchronized(Settings::class.java) {
        prefs.getString(KEY_CLAIM, null)?.let { runCatching { E2e.unb64(it) }.getOrNull() }?.takeIf { it.size == 32 }
            ?: ByteArray(32).also(SecureRandom()::nextBytes).also { prefs.edit().putString(KEY_CLAIM, E2e.b64(it)).commit() }
    }

    /** Forgets this phone's setup: signed out, or the account was deleted. */
    fun forget() {
        prefs.edit().apply {
            listOf(KEY_URL, KEY_TOKEN, KEY_CONTENT, KEY_NAME, KEY_VIA, KEY_CLIP_LIMIT).forEach(::remove)
            ACCOUNT_KEYS.forEach(::remove)
        }.apply()
        ca = null
        lastClip = null
    }

    /** A client for a setup code that isn't saved yet: with its setup token, or the [token] it was swapped for. */
    fun client(code: SetupCode, token: String = code.token): ServerClient = ServerClient(code.url, token, caSha256 = code.caSha256)

    /**
     * A ready client, or a [AppException] saying what's missing. With [watch],
     * [Reports] hears when the server can't be reached.
     */
    fun client(watch: Boolean = true): ServerClient {
        val (token, key) = secrets()
        val onReach: ((Boolean) -> Unit)? = if (watch) { ok -> Reports.reached(context, ok) } else null
        return ServerClient(serverUrl, token, key, ca, name = deviceName, onReach = onReach, clipBytes = clipBytes)
    }

    /** A client for what the server says to anyone (GET /api/status): no token, and its own CA, as this phone trusts it. */
    fun statusClient(): ServerClient = ServerClient(serverUrl, caBytes = ca)

    /** The Cloud account's own calls, for its Account page ([CloudAccount]). */
    fun accountClient(): CloudAccount = CloudAccount(client(), secrets().second, account?.email.orEmpty())

    /** This phone's token and the content key, or a [AppException] saying what's missing. */
    private fun secrets(): Pair<String, ByteArray> {
        if (!isSetUp) throw AppException("Open Cross Copy Paste and set this phone up first.")
        val token = prefs.getString(KEY_TOKEN, null)?.let { runCatching { Sealer.decrypt(it) }.getOrNull() }
        val key = prefs.getString(KEY_CONTENT, null)?.let { runCatching { E2e.unb64(Sealer.decrypt(it)) }.getOrNull() }
        if (token == null || key == null) {
            throw AppException("This phone's keys can't be read any more. Set it up again.", AppException.Kind.REVOKED)
        }
        return token to key
    }

    private companion object {
        val PLANS = Limits(16L shl 10, 3) to Limits(1L shl 20, 24)

        /** For [Settings.pendingUnlocks]: changed on the main thread and on [Clips]' worker. */
        val pendingLock = Any()
        const val KEY_URL = "server_url"
        const val KEY_TOKEN = "device_token"
        const val KEY_CONTENT = "content_key"
        const val KEY_NAME = "device_name"
        const val KEY_VIA = "via"
        const val KEY_SENSITIVE = "hide_previews"
        const val KEY_LAST_AT = "last_at"
        const val KEY_LAST_SENT = "last_sent"
        const val KEY_LAST_FROM = "last_from"
        const val KEY_LAST_APP = "last_from_app"
        const val KEY_LAST_CHARS = "last_chars"
        const val KEY_PASSKEY = "passkey:"
        const val KEY_CLAIM = "claim_key"
        const val KEY_CLIP_LIMIT = "clip_bytes"
        const val KEY_PENDING = "pending_join"
        const val KEY_UNLOCK = "pending_unlock"
        const val KEY_EMAIL = "cloud_email"
        const val KEY_PLAN = "cloud_plan"
        const val KEY_CLIP_BYTES = "cloud_clip_bytes"
        const val KEY_DEVICES = "cloud_devices"
        const val KEY_DEVICE_COUNT = "cloud_device_count"
        const val KEY_PREMIUM_BYTES = "cloud_premium_bytes"
        const val KEY_PREMIUM_DEVICES = "cloud_premium_devices"
        const val KEY_FREE_BYTES = "plans_free_bytes"
        const val KEY_FREE_DEVICES = "plans_free_devices"
        const val KEY_PREMIUM_PLAN_BYTES = "plans_premium_bytes"
        const val KEY_PREMIUM_PLAN_DEVICES = "plans_premium_devices"
        const val KEY_NEWEST = "newest_app"
        const val KEY_NEWEST_SERVER = "newest_server"
        const val KEY_NEWEST_ASKED = "newest_asked"
        val ACCOUNT_KEYS = listOf(KEY_EMAIL, KEY_PLAN, KEY_CLIP_BYTES, KEY_DEVICES, KEY_DEVICE_COUNT, KEY_PREMIUM_BYTES, KEY_PREMIUM_DEVICES)
    }
}

/** The last clip this phone sent ([sent]) or received, and when it was sent ([at], ms). */
data class LastClip(val sent: Boolean, val from: String?, val fromApp: String?, val chars: Int, val at: Long)

/**
 * For a passkey that can't unlock by itself (no PRF): after the password was
 * entered once, the server keeps the content key wrapped with this key, and
 * gives it back only when the passkey signs in. The key can't leave this
 * phone, so neither opens anything alone (docs/protocol.md, Passkeys).
 */
object PasskeyKey {
    fun wrap(contentKey: ByteArray): ByteArray = CloudKeys.wrap(keystoreKey(ALIAS), contentKey)

    fun unwrap(wrapped: ByteArray): ByteArray = CloudKeys.unwrap(keystoreKey(ALIAS), wrapped)

    private const val ALIAS = "crosscopypaste-passkey"
}

/** An AES-256-GCM key that the Android Keystore holds (made now, the first time). */
private fun keystoreKey(alias: String): SecretKey {
    val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
    (ks.getKey(alias, null) as? SecretKey)?.let { return it }
    val spec = KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
        .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
        .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
        .setKeySize(256)
        .build()
    return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").apply { init(spec) }.generateKey()
}

/** Seals small secrets with a key the Android Keystore holds. */
private object Sealer {
    private const val ALIAS = "crosscopypaste-token"
    private const val TRANSFORMATION = "AES/GCM/NoPadding"

    private fun key(): SecretKey = keystoreKey(ALIAS)

    fun encrypt(plain: String): String {
        val cipher = Cipher.getInstance(TRANSFORMATION).apply { init(Cipher.ENCRYPT_MODE, key()) }
        val sealed = cipher.iv + cipher.doFinal(plain.toByteArray(Charsets.UTF_8))
        return Base64.getEncoder().encodeToString(sealed)
    }

    fun decrypt(stored: String): String {
        val sealed = Base64.getDecoder().decode(stored)
        val cipher = Cipher.getInstance(TRANSFORMATION).apply { init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, sealed, 0, 12)) }
        return cipher.doFinal(sealed, 12, sealed.size - 12).toString(Charsets.UTF_8)
    }
}

/**
 * Which phone this is, for its place in the account's devices at [server]: it
 * stays the same when the app is deleted and installed again. Made from the
 * number Android gives this app (another one to every other developer's apps,
 * and a new one after a factory reset) and the server's address, scrambled,
 * so that two servers can't tell they have the same phone; the server
 * scrambles it again, for each account. Null if Android has none.
 */
@android.annotation.SuppressLint("HardwareIds")
fun phoneId(context: Context, server: String): ByteArray? {
    val id = android.provider.Settings.Secure.getString(context.contentResolver, android.provider.Settings.Secure.ANDROID_ID)
    if (id.isNullOrEmpty()) return null
    // An address has no spaces in it (SetupCode.isServerUrl), so the two can't run together.
    return java.security.MessageDigest.getInstance("SHA-256").digest("ccopy phone $server $id".toByteArray())
}
