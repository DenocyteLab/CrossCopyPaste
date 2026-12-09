package com.crosscopypaste

import android.annotation.TargetApi
import android.app.Activity
import android.content.Context
import android.credentials.CredentialManager
import android.credentials.CredentialOption
import android.credentials.GetCredentialException
import android.credentials.GetCredentialRequest
import android.credentials.GetCredentialResponse
import android.os.Build
import android.os.Bundle
import android.os.CancellationSignal
import android.os.OutcomeReceiver
import org.json.JSONObject

/**
 * A passkey's answer (docs/protocol.md, Passkeys): what to send the server,
 * and the PRF output, which stays on this phone.
 */
class PasskeyAnswer(val credential: JSONObject, val prf: ByteArray?) {
    val credentialId: String get() = credential.optString("id")

    companion object {
        private const val PRF_INPUT = "ccopy v2 passkey"

        /**
         * What to ask the passkey for: the server's request options, plus PRF.
         * Plain JVM code, so it's tested without a phone.
         */
        fun request(options: JSONObject): String {
            val eval = JSONObject().put("first", E2e.b64(PRF_INPUT.toByteArray(Charsets.UTF_8)))
            return JSONObject(options.toString()).put("extensions", JSONObject().put("prf", JSONObject().put("eval", eval))).toString()
        }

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

    /** Whether this phone can use passkeys in apps. */
    fun available(context: Context): Boolean =
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE && context.getSystemService(CredentialManager::class.java) != null

    /**
     * Shows Android's passkey window for [request] ([PasskeyAnswer.request]).
     * [done] gets Android's answer, or null and what to say ("" if the person
     * just closed it), on the main thread.
     */
    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    fun get(activity: Activity, request: String, done: (json: String?, error: String) -> Unit): CancellationSignal {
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

            override fun onError(error: GetCredentialException) = done(null, message(activity, error))
        }
        activity.getSystemService(CredentialManager::class.java).getCredential(activity, ask, cancel, activity.mainExecutor, receiver)
        return cancel
    }

    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    private fun message(context: Context, e: GetCredentialException): String = when (e.type) {
        GetCredentialException.TYPE_USER_CANCELED, GetCredentialException.TYPE_INTERRUPTED -> ""
        GetCredentialException.TYPE_NO_CREDENTIAL -> context.getString(R.string.passkey_none)
        else -> context.getString(R.string.passkey_failed)
    }
}
