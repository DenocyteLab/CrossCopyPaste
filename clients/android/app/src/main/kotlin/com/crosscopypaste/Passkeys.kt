package com.crosscopypaste

import android.annotation.TargetApi
import android.app.Activity
import android.content.Context
import android.credentials.CreateCredentialException
import android.credentials.CreateCredentialRequest
import android.credentials.CreateCredentialResponse
import android.credentials.CredentialManager
import android.credentials.CredentialOption
import android.credentials.GetCredentialException
import android.credentials.GetCredentialRequest
import android.credentials.GetCredentialResponse
import android.graphics.drawable.Icon
import android.os.Build
import android.os.Bundle
import android.os.CancellationSignal
import android.os.OutcomeReceiver
import org.json.JSONArray
import org.json.JSONObject
import java.security.SecureRandom

/**
 * A passkey's answer (docs/protocol.md, Passkeys): what to send the server,
 * and the PRF output, which stays on this phone.
 */
class PasskeyAnswer(val credential: JSONObject, val prf: ByteArray?) {
    val credentialId: String get() = credential.optString("id")

    companion object {
        private const val PRF_INPUT = "ccopy v2 passkey"

        /** WebAuthn's PRF extension, asking for the output with the protocol's input. */
        internal fun prf(): JSONObject {
            val eval = JSONObject().put("first", E2e.b64(PRF_INPUT.toByteArray(Charsets.UTF_8)))
            return JSONObject().put("prf", JSONObject().put("eval", eval))
        }

        /**
         * What to ask the passkey for: the server's request options, plus PRF.
         * Plain JVM code, so it's tested without a phone.
         */
        fun request(options: JSONObject): String = JSONObject(options.toString()).put("extensions", prf()).toString()

        /** Splits Android's AuthenticationResponseJSON: the server never gets the PRF output. */
        fun parse(json: String): PasskeyAnswer {
            val o = runCatching { JSONObject(json) }.getOrNull()
            val r = o?.optJSONObject("response")
            if (o == null || r == null || o.optString("id").isEmpty()) throw AppException("The passkey didn’t work. Try again.")
            val response = JSONObject()
            for (k in listOf("clientDataJSON", "authenticatorData", "signature", "userHandle")) {
                if (!r.isNull(k)) response.put(k, r.getString(k))
            }
            val credential = JSONObject()
                .put("id", o.getString("id"))
                .put("rawId", o.optString("rawId").ifEmpty { o.getString("id") })
                .put("type", "public-key")
                .put("response", response)
            o.optString("authenticatorAttachment").takeIf { it.isNotEmpty() && !o.isNull("authenticatorAttachment") }
                ?.let { credential.put("authenticatorAttachment", it) }
            val first = o.optJSONObject("clientExtensionResults")?.optJSONObject("prf")?.optJSONObject("results")?.optString("first").orEmpty()
            return PasskeyAnswer(credential, runCatching { E2e.unb64(first) }.getOrNull()?.takeIf { it.size == 32 })
        }
    }
}

/**
 * A passkey just made (docs/protocol.md, Passkeys): what to send the server
 * (WebAuthn's RegistrationResponseJSON, its clientExtensionResults empty: the
 * server refuses PRF results), and its PRF output, which stays on this phone.
 * [prfEnabled]: the passkey has PRF, even if making it gave no output.
 */
class NewPasskey(val credential: JSONObject, val prf: ByteArray?, val prfEnabled: Boolean) {
    val rawId: String get() = credential.optString("rawId")

    companion object {
        /** What to ask Android to make: the server's creation options, plus PRF. Plain JVM code, tested without a phone. */
        fun request(options: JSONObject): String = JSONObject(options.toString()).put("extensions", PasskeyAnswer.prf()).toString()

        /** Splits Android's RegistrationResponseJSON: the server never gets the PRF output. */
        fun parse(json: String): NewPasskey {
            val o = runCatching { JSONObject(json) }.getOrNull()
            val r = o?.optJSONObject("response")
            val id = o?.optString("id").orEmpty()
            val clientData = r?.optString("clientDataJSON").orEmpty()
            val attestation = r?.optString("attestationObject").orEmpty()
            if (id.isEmpty() || clientData.isEmpty() || attestation.isEmpty()) throw AppException("The passkey didn’t work. Try again.")
            val response = JSONObject().put("clientDataJSON", clientData).put("attestationObject", attestation)
            r?.optJSONArray("transports")?.let { response.put("transports", it) }
            val credential = JSONObject()
                .put("id", id)
                .put("rawId", o!!.optString("rawId").ifEmpty { id })
                .put("type", "public-key")
                .put("response", response)
                .put("clientExtensionResults", JSONObject())
            o.optString("authenticatorAttachment").takeIf { it.isNotEmpty() && !o.isNull("authenticatorAttachment") }
                ?.let { credential.put("authenticatorAttachment", it) }
            val prf = o.optJSONObject("clientExtensionResults")?.optJSONObject("prf")
            val first = prf?.optJSONObject("results")?.optString("first").orEmpty()
            val output = runCatching { E2e.unb64(first) }.getOrNull()?.takeIf { it.size == 32 }
            return NewPasskey(credential, output, output != null || prf?.optBoolean("enabled") == true)
        }

        /**
         * Some passkeys give their PRF output only when they sign: what to ask
         * the new one ([rawId]) once, with a challenge of this phone's own
         * that the server never sees.
         */
        fun prfRequest(rpId: String, rawId: String): String = JSONObject()
            .put("challenge", E2e.b64(ByteArray(32).also(SecureRandom()::nextBytes)))
            .put("rpId", rpId)
            .put("allowCredentials", JSONArray().put(JSONObject().put("type", "public-key").put("id", rawId)))
            .put("userVerification", "required")
            .put("extensions", PasskeyAnswer.prf())
            .toString()
    }
}

/**
 * Asking for a passkey with Android's own window (Credential Manager, in
 * Android 14 and later): no library needed. Its requests and answers are
 * bundles whose keys are androidx.credentials' (password managers read those).
 */
object Passkeys {
    private const val TYPE = "androidx.credentials.TYPE_PUBLIC_KEY_CREDENTIAL"
    private const val SUBTYPE_KEY = "androidx.credentials.BUNDLE_KEY_SUBTYPE"
    private const val SUBTYPE_GET = "androidx.credentials.BUNDLE_VALUE_SUBTYPE_GET_PUBLIC_KEY_CREDENTIAL_OPTION"
    private const val REQUEST_JSON = "androidx.credentials.BUNDLE_KEY_REQUEST_JSON"
    private const val CLIENT_DATA_HASH = "androidx.credentials.BUNDLE_KEY_CLIENT_DATA_HASH"
    private const val AUTO_SELECT = "androidx.credentials.BUNDLE_KEY_IS_AUTO_SELECT_ALLOWED"
    private const val TYPE_PRIORITY = "androidx.credentials.BUNDLE_KEY_TYPE_PRIORITY_VALUE"
    private const val PRIORITY_PASSKEY = 100
    private const val ONLY_IMMEDIATE = "androidx.credentials.BUNDLE_KEY_PREFER_IMMEDIATELY_AVAILABLE_CREDENTIALS"
    private const val RESPONSE_JSON = "androidx.credentials.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON"
    private const val SUBTYPE_CREATE = "androidx.credentials.BUNDLE_VALUE_SUBTYPE_CREATE_PUBLIC_KEY_CREDENTIAL_REQUEST"
    private const val DISPLAY_INFO = "androidx.credentials.BUNDLE_KEY_REQUEST_DISPLAY_INFO"
    private const val USER_ID = "androidx.credentials.BUNDLE_KEY_USER_ID"
    private const val USER_DISPLAY_NAME = "androidx.credentials.BUNDLE_KEY_USER_DISPLAY_NAME"
    private const val TYPE_ICON = "androidx.credentials.BUNDLE_KEY_CREDENTIAL_TYPE_ICON"
    private const val REGISTRATION_JSON = "androidx.credentials.BUNDLE_KEY_REGISTRATION_RESPONSE_JSON"

    /** Whether this phone can use passkeys in apps. */
    fun available(context: Context): Boolean =
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE && context.getSystemService(CredentialManager::class.java) != null

    /**
     * Shows Android's passkey window for [request] ([PasskeyAnswer.request]).
     * [done] gets Android's answer, or null and what to say ("" if the person
     * just closed it), on the main thread. [none] is what to say when this
     * phone has none of the passkeys asked for.
     */
    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    fun get(activity: Activity, request: String, none: Int = R.string.passkey_none, done: (json: String?, error: String) -> Unit): CancellationSignal {
        val data = Bundle().apply {
            putString(SUBTYPE_KEY, SUBTYPE_GET)
            putString(REQUEST_JSON, request)
            putByteArray(CLIENT_DATA_HASH, null)
            putBoolean(AUTO_SELECT, true)
            putInt(TYPE_PRIORITY, PRIORITY_PASSKEY)
        }
        val option = CredentialOption.Builder(TYPE, data, Bundle(data)).setIsSystemProviderRequired(false).build()
        val ask = GetCredentialRequest.Builder(Bundle().apply { putBoolean(ONLY_IMMEDIATE, false) }).addCredentialOption(option).build()
        val cancel = CancellationSignal()
        val receiver = object : OutcomeReceiver<GetCredentialResponse, GetCredentialException> {
            override fun onResult(result: GetCredentialResponse) {
                val json = result.credential.takeIf { it.type == TYPE }?.data?.getString(RESPONSE_JSON)
                done(json, if (json == null) activity.getString(R.string.passkey_failed) else "")
            }

            override fun onError(error: GetCredentialException) = done(null, message(activity, error, none))
        }
        activity.getSystemService(CredentialManager::class.java).getCredential(activity, ask, cancel, activity.mainExecutor, receiver)
        return cancel
    }

    /**
     * Shows Android's window that makes a passkey and saves it, for
     * [request] ([NewPasskey.request]). [done] gets Android's answer, or null
     * and what to say ("" if the person just closed it), on the main thread.
     */
    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    fun create(activity: Activity, request: String, done: (json: String?, error: String) -> Unit): CancellationSignal {
        val user = runCatching { JSONObject(request).optJSONObject("user") }.getOrNull()
        // Who it's for, as the window shows it: the account's address.
        val display = Bundle().apply {
            putCharSequence(USER_ID, user?.optString("name").orEmpty())
            user?.optString("displayName")?.takeIf { it.isNotEmpty() }?.let { putCharSequence(USER_DISPLAY_NAME, it) }
            putParcelable(TYPE_ICON, Icon.createWithResource(activity, R.drawable.ic_passkey))
        }
        fun data() = Bundle().apply {
            putString(SUBTYPE_KEY, SUBTYPE_CREATE)
            putString(REQUEST_JSON, request)
            putByteArray(CLIENT_DATA_HASH, null)
            putBoolean(AUTO_SELECT, false)
            putBoolean(ONLY_IMMEDIATE, false)
        }
        val ask = CreateCredentialRequest.Builder(TYPE, data().apply { putBundle(DISPLAY_INFO, display) }, data())
            .setIsSystemProviderRequired(false)
            .setAlwaysSendAppInfoToProvider(true)
            .build()
        val cancel = CancellationSignal()
        val receiver = object : OutcomeReceiver<CreateCredentialResponse, CreateCredentialException> {
            override fun onResult(result: CreateCredentialResponse) {
                val json = result.data.getString(REGISTRATION_JSON)
                done(json, if (json == null) activity.getString(R.string.passkey_not_made) else "")
            }

            override fun onError(error: CreateCredentialException) = done(null, message(activity, error))
        }
        activity.getSystemService(CredentialManager::class.java).createCredential(activity, ask, cancel, activity.mainExecutor, receiver)
        return cancel
    }

    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    private fun message(context: Context, e: GetCredentialException, none: Int): String = when (e.type) {
        GetCredentialException.TYPE_USER_CANCELED, GetCredentialException.TYPE_INTERRUPTED -> ""
        GetCredentialException.TYPE_NO_CREDENTIAL -> context.getString(none)
        else -> context.getString(R.string.passkey_failed)
    }

    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    private fun message(context: Context, e: CreateCredentialException): String = when {
        e.type == CreateCredentialException.TYPE_USER_CANCELED || e.type == CreateCredentialException.TYPE_INTERRUPTED -> ""
        e.type == CreateCredentialException.TYPE_NO_CREATE_OPTIONS -> context.getString(R.string.passkey_nowhere)
        // WebAuthn's InvalidStateError: one of the account's passkeys is in that password manager already.
        "INVALID_STATE" in e.type -> context.getString(R.string.passkey_exists)
        else -> context.getString(R.string.passkey_not_made)
    }
}
