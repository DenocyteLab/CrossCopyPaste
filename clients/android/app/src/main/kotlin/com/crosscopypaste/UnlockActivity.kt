package com.crosscopypaste

import android.app.Activity
import android.app.AlertDialog
import android.app.KeyguardManager
import android.content.Intent
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.Bundle
import android.os.CancellationSignal
import android.view.View
import android.widget.Button
import android.widget.TextView

/**
 * "Unlock a browser?", after scanning the code a browser shows
 * (ccopy://unlock#<code>). The key to the clips goes only if the person says
 * so, having checked that both screens show the same number, and only that
 * browser can open it.
 */
class UnlockActivity : Activity() {
    private lateinit var settings: Settings
    private var dialog: AlertDialog? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        goEdgeToEdge()
        hideOverlays()
        settings = Settings(this)
        load(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        dialog?.setOnDismissListener(null)
        dialog?.dismiss()
        load(intent)
    }

    override fun onDestroy() {
        dialog?.setOnDismissListener(null)
        dialog?.dismiss()
        super.onDestroy()
    }

    private fun load(intent: Intent?) {
        val unlock = PhoneUnlock.parse(intent?.dataString)
        var browser = ""
        var age = 0L
        when {
            unlock == null -> say(getString(R.string.approve_bad))
            !settings.isSetUp || !settings.isCloud -> say(getString(R.string.approve_not_signed_in))
            else -> Clips.run({ outcome ->
                if (isFinishing || isDestroyed) return@run
                if (outcome.ok) ask(unlock, browser, age) else say(outcome.message)
            }) {
                val (b, a) = settings.client().unlockRequest(unlock)
                browser = b
                age = a
                ""
            }
        }
    }

    internal fun ask(unlock: PhoneUnlock, browser: String, age: Long) {
        val view = layoutInflater.inflate(R.layout.dialog_unlock, null)
        view.findViewById<TextView>(R.id.approve_number).text = unlock.number
        val since = if (age < 60) getString(R.string.approve_just_now) else Format.ago(System.currentTimeMillis() - age * 1000)
        view.findViewById<TextView>(R.id.approve_text).text =
            android.text.TextUtils.concat(boldArg(getString(R.string.approve_who, "%1\$s", since), browser), "\n", getString(R.string.approve_opens))
        view.findViewById<View>(R.id.approve_locks).visibility = if (canConfirm()) View.VISIBLE else View.GONE
        val error = view.findViewById<TextView>(R.id.approve_error)
        val yes = view.findViewById<Button>(R.id.approve_yes)
        val no = view.findViewById<Button>(R.id.approve_no)
        show(AlertDialog.Builder(this).setView(view).create())
        fun say(problem: CharSequence) {
            error.text = problem
            error.visibility = View.VISIBLE
        }
        fun answer(done: Int, work: () -> Unit) {
            yes.isEnabled = false
            no.isEnabled = false
            error.visibility = View.GONE
            Clips.run({ outcome ->
                if (outcome.ok) {
                    Clips.toast(this, getString(done))
                    finish()
                } else {
                    yes.isEnabled = true
                    no.isEnabled = true
                    say(outcome.message)
                }
            }) {
                work()
                ""
            }
        }
        yes.setOnClickListener { confirmOwner(::say) { answer(R.string.approve_done) { settings.client().unlock(unlock) } } }
        no.setOnClickListener { answer(R.string.approve_refused) { settings.client().refuseUnlock(unlock) } }
    }

    /** This phone has a screen lock, so it can ask for it. */
    private fun canConfirm() = getSystemService(KeyguardManager::class.java).isDeviceSecure

    /** Asks for the fingerprint, face or PIN, and goes on if it's right. */
    private fun confirmOwner(problem: (CharSequence) -> Unit, then: () -> Unit) {
        if (!canConfirm()) return then() // nothing to ask for
        val prompt = BiometricPrompt.Builder(this).setTitle(getString(R.string.approve_title)).apply {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG or BiometricManager.Authenticators.DEVICE_CREDENTIAL)
            } else {
                @Suppress("DEPRECATION")
                setDeviceCredentialAllowed(true)
            }
        }.build()
        prompt.authenticate(
            CancellationSignal(),
            mainExecutor,
            object : BiometricPrompt.AuthenticationCallback() {
                override fun onAuthenticationSucceeded(result: BiometricPrompt.AuthenticationResult?) = then()

                override fun onAuthenticationError(code: Int, message: CharSequence?) {
                    if (code != BiometricPrompt.BIOMETRIC_ERROR_USER_CANCELED && code != BiometricPrompt.BIOMETRIC_ERROR_CANCELED) problem(message ?: "")
                }
            },
        )
    }

    private fun say(message: String) = show(AlertDialog.Builder(this).setMessage(message).setPositiveButton(R.string.ok, null).create())

    private fun show(d: AlertDialog) {
        dialog = d
        d.setOnDismissListener { finish() }
        d.show()
    }
}
