package com.crosscopypaste

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.text.SpannableString
import android.text.Spanned
import android.text.style.ForegroundColorSpan
import android.view.View
import android.view.WindowManager
import android.widget.Button
import android.widget.EditText
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.window.OnBackInvokedDispatcher

/**
 * Cross Copy Paste Cloud's Account page, from the profile icon's menu (the
 * Cloud only: a server of your own has none). As the web's Account page:
 * the address, the plan, the password, passkeys, and deleting the account.
 * Changing the address or adding a passkey asks "Confirm it's you" first; in
 * Change password, the current password is that step.
 */
class AccountActivity : Activity() {
    internal enum class Screen { PAGE, PASSWORD, EMAIL }

    private lateinit var settings: Settings
    private var screen = Screen.PAGE

    /** The account as last heard; the page asks the Cloud again when it opens. */
    internal var account: AccountInfo? = null

    /** The account's passkeys; null until they're known. */
    internal var passkeys: PasskeyList? = null

    /** Whether this phone can use passkeys in apps (Android 14+). Tests set it. */
    internal var passkeysHere = false

    /** The time now, ms; tests fix it. */
    internal var clock: () -> Long = System::currentTimeMillis

    /** Change password: confirm with a passkey instead of the current password. */
    private var withPasskey = false
    private var dialog: AlertDialog? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        settings = Settings(this)
        account = settings.account.takeIf { settings.isCloud }
        if (account == null) return finish()
        goEdgeToEdge()
        setContentView(R.layout.activity_account)
        applyInsets(findViewById(R.id.root))
        findViewById<ScrollView>(R.id.root).keepInView { currentFocus as? EditText }
        passkeysHere = Passkeys.available(this)

        findViewById<View>(R.id.back).setOnClickListener { back() }

        // The page
        findViewById<View>(R.id.change_email_row).setOnClickListener { show(Screen.EMAIL) }
        findViewById<View>(R.id.sign_out_row).setOnClickListener { signOut() }
        findViewById<View>(R.id.email_again).setOnClickListener { emailStep { it.resendEmailChange(); getString(R.string.email_sent) } }
        findViewById<View>(R.id.email_cancel).setOnClickListener { emailStep { it.cancelEmailChange(); "" } }
        findViewById<Button>(R.id.plan_premium).apply {
            text = starLabel(this@AccountActivity, getString(R.string.go_premium))
            setOnClickListener { showPremiumSoon(this@AccountActivity) }
        }
        findViewById<View>(R.id.change_password_row).setOnClickListener { show(Screen.PASSWORD) }
        findViewById<View>(R.id.add_passkey_row).setOnClickListener { addPasskey() }
        findViewById<View>(R.id.delete_row).setOnClickListener { confirmDelete() }

        // Change password
        passwordToggle(findViewById(R.id.current_password), findViewById(R.id.current_password_show))
        passwordToggle(findViewById(R.id.new_password), findViewById(R.id.new_password_show))
        passwordToggle(findViewById(R.id.repeat_password), findViewById(R.id.repeat_password_show))
        findViewById<EditText>(R.id.new_password).addTextChangedListener(afterChange { showRules() })
        onDone(findViewById(R.id.repeat_password)) { changePassword() }
        findViewById<View>(R.id.password_use_passkey).setOnClickListener {
            withPasskey = !withPasskey
            showPasskeyChoice()
        }
        findViewById<View>(R.id.password_go).setOnClickListener { changePassword() }
        for ((id, text) in RULES) findViewById<View>(id).findViewById<TextView>(R.id.rule_text).setText(text)

        // Change email
        onDone(findViewById(R.id.new_email)) { continueEmail() }
        findViewById<EditText>(R.id.new_email).addTextChangedListener(afterChange { emailError(null) })
        findViewById<View>(R.id.email_go).setOnClickListener { continueEmail() }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            onBackInvokedDispatcher.registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT) { back() }
        }
        withPasskey = savedInstanceState?.getBoolean("withPasskey") ?: false
        render()
        show(savedInstanceState?.getString("screen")?.let { runCatching { Screen.valueOf(it) }.getOrNull() } ?: Screen.PAGE)
    }

    /** Asked afresh each time the page comes back: the address may have changed by its link, say. */
    override fun onStart() {
        super.onStart()
        if (MainActivity.checkConnection) load()
    }

    override fun onSaveInstanceState(state: Bundle) {
        super.onSaveInstanceState(state)
        state.putString("screen", screen.name)
        state.putBoolean("withPasskey", withPasskey)
    }

    override fun onDestroy() {
        dialog?.dismiss()
        super.onDestroy()
    }

    /** Android 10 to 12; Android 13+ gets the callback registered in onCreate. */
    @SuppressLint("GestureBackNavigation")
    @Deprecated("Framework back handling, for Android 12 and older")
    override fun onBackPressed() = back()

    private fun back() {
        if (screen == Screen.PAGE) return finish()
        // Nothing typed into a form is kept once it's left.
        for (id in listOf(R.id.current_password, R.id.new_password, R.id.repeat_password, R.id.new_email)) findViewById<EditText>(id).setText("")
        withPasskey = false
        findViewById<View>(R.id.password_error).visibility = View.GONE
        emailError(null)
        show(Screen.PAGE)
    }

    internal fun show(next: Screen) {
        screen = next
        val views = mapOf(Screen.PAGE to R.id.page_view, Screen.PASSWORD to R.id.password_view, Screen.EMAIL to R.id.email_view)
        for ((s, id) in views) findViewById<View>(id).visibility = if (s == next) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.title).setText(
            when (next) {
                Screen.PAGE -> R.string.account
                Screen.PASSWORD -> R.string.change_password
                Screen.EMAIL -> R.string.change_email
            },
        )
        when (next) {
            Screen.PAGE -> currentFocus?.clearFocus()
            Screen.PASSWORD -> {
                showPasskeyChoice()
                showRules()
                findViewById<View>(if (withPasskey) R.id.new_password else R.id.current_password).requestFocus()
            }
            Screen.EMAIL -> {
                findViewById<TextView>(R.id.current_email).text = account?.email
                findViewById<View>(R.id.new_email).requestFocus()
            }
        }
        findViewById<View>(R.id.root).scrollTo(0, 0)
    }

    // ---- The page ----

    /** Asks the Cloud for what the page shows: the account, then its passkeys. */
    private fun load() {
        var fresh: AccountInfo? = null
        var list: PasskeyList? = null
        Clips.run({ outcome ->
            if (isDestroyed) return@run
            when {
                outcome.ok -> {
                    account = fresh ?: account
                    passkeys = list
                    pageError(null)
                    render()
                }
                // The home screen says what happened, and offers to sign in.
                outcome.error?.kind == AppException.Kind.REVOKED -> finish()
                else -> pageError(outcome.message)
            }
        }) {
            val client = settings.accountClient()
            val got = client.details() ?: throw AppException("The server's answer wasn't what this app expects.")
            settings.account = got
            fresh = got
            if (got.passkeys) list = client.passkeys()
            ""
        }
    }

    /** Fills the page in from [account] and [passkeys]. */
    internal fun render() {
        val a = account ?: return
        findViewById<TextView>(R.id.account_letter).text = a.email.firstOrNull()?.uppercase() ?: ""
        findViewById<TextView>(R.id.account_email).text = a.email

        // The address changes once a month at most: until then, say when.
        val next = a.emailChangeAfter?.takeIf { it > clock() }
        findViewById<View>(R.id.change_email_row).isEnabled = next == null
        findViewById<ImageView>(R.id.change_email_icon).imageTintList = getColorStateList(if (next == null) R.color.accent_text else R.color.text_hint)
        findViewById<TextView>(R.id.change_email_title).setTextColor(getColor(if (next == null) R.color.text_primary else R.color.text_hint))
        findViewById<View>(R.id.change_email_chevron).visibility = if (next == null) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.email_locked).apply {
            text = next?.let { getString(R.string.email_locked, Format.longDay(it)) }
            visibility = if (next == null) View.GONE else View.VISIBLE
        }
        val waiting = a.emailChange
        findViewById<View>(R.id.email_wait).visibility = if (waiting == null) View.GONE else View.VISIBLE
        if (waiting != null) findViewById<TextView>(R.id.email_wait_text).text = boldArg(getString(R.string.email_waiting), waiting.email)

        findViewById<TextView>(R.id.plan_line).text = planLine(this, a, star = false)
        findViewById<View>(R.id.plan_premium).visibility = if (a.plan == "premium") View.GONE else View.VISIBLE

        findViewById<TextView>(R.id.password_changed_on).apply {
            text = a.passwordChanged?.let { getString(R.string.password_last_changed, Format.day(it)) }
            visibility = if (a.passwordChanged == null) View.GONE else View.VISIBLE
        }

        findViewById<View>(R.id.passkeys_section).visibility = if (a.passkeys) View.VISIBLE else View.GONE
        val rows = findViewById<LinearLayout>(R.id.passkey_list)
        rows.removeAllViews()
        val list = passkeys
        list?.passkeys?.forEachIndexed { i, p ->
            if (i > 0) rows.addView(layoutInflater.inflate(R.layout.card_divider, rows, false))
            rows.addView(passkeyRow(p, list.now, rows))
        }
        // Making one takes Android 14's passkey window.
        findViewById<View>(R.id.add_passkey_row).visibility = if (passkeysHere) View.VISIBLE else View.GONE
        findViewById<View>(R.id.add_passkey_divider).visibility = if (passkeysHere) View.VISIBLE else View.GONE
    }

    private fun passkeyRow(p: AccountPasskey, now: Long, parent: LinearLayout): View {
        val row = layoutInflater.inflate(R.layout.passkey_row, parent, false)
        row.findViewById<TextView>(R.id.passkey_name).text = p.name
        row.findViewById<TextView>(R.id.passkey_meta).text = p.lastUsed
            ?.let { getString(R.string.passkey_used, Format.day(p.created), Format.usedOn(it, now)) }
            ?: getString(R.string.passkey_unused, Format.day(p.created))
        row.findViewById<View>(R.id.passkey_no_unlock).visibility = if (p.unlocks) View.GONE else View.VISIBLE
        row.findViewById<Button>(R.id.passkey_remove).apply {
            contentDescription = getString(R.string.remove_passkey, p.name)
            setOnClickListener { confirmRemove(p) }
        }
        return row
    }

    private fun pageError(message: String?) = say(findViewById(R.id.page_error), message)

    private fun passkeyError(message: String?) = say(findViewById(R.id.passkey_error), message)

    /** "Password changed." or "Passkey added…": one at a time, until the next change. */
    internal fun note(id: Int?) {
        for (n in listOf(R.id.password_done, R.id.passkey_done)) findViewById<View>(n).visibility = if (n == id) View.VISIBLE else View.GONE
    }

    // ---- Signing out ----

    private fun signOut() {
        val row = findViewById<View>(R.id.sign_out_row)
        val title = findViewById<TextView>(R.id.sign_out_title)
        row.isEnabled = false
        title.setText(R.string.signing_out)
        pageError(null)
        Clips.run({ outcome ->
            // Removed already, or the account is gone: signed out either way.
            if (outcome.ok || outcome.error?.kind == AppException.Kind.REVOKED) return@run leave(R.string.signed_out)
            if (isDestroyed) return@run
            row.isEnabled = true
            title.setText(R.string.sign_out)
            pageError(outcome.message)
        }) {
            settings.client().signOut()
            ""
        }
    }

    /** Signed out, or the account is gone: back to the welcome, with nothing of the account left on this phone. */
    private fun leave(message: Int) {
        settings.forget()
        Clips.toast(this, getString(message))
        startActivity(Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP))
        finish()
    }

    // ---- The address ----

    private fun continueEmail() {
        val to = findViewById<EditText>(R.id.new_email).text.toString().trim()
        if (!to.contains('@')) return emailError(getString(R.string.need_new_email))
        emailError(null)
        hideKeyboard()
        var waiting: EmailChange? = null
        confirm("change-email", R.string.confirm_email_intro, { client, proof ->
            waiting = client.changeEmail(proof, to)
            ""
        }) { outcome ->
            if (!outcome.ok) return@confirm emailError(outcome.message)
            account = account?.copy(emailChange = waiting)
            back()
            render()
            load()
        }
    }

    /** The server turned the new address down (it can't receive email, say): the field and its label go red. */
    internal fun emailError(message: String?) {
        findViewById<TextView>(R.id.new_email_label).setTextColor(getColor(if (message == null) R.color.accent_text else R.color.bad))
        findViewById<View>(R.id.new_email).setBackgroundResource(if (message == null) R.drawable.bg_field else R.drawable.bg_field_error)
        say(findViewById(R.id.email_error), message)
    }

    /** Send again, or Cancel the change, on the waiting address. */
    private fun emailStep(work: (CloudAccount) -> String) {
        val buttons = listOf(findViewById<View>(R.id.email_again), findViewById(R.id.email_cancel))
        buttons.forEach { it.isEnabled = false }
        pageError(null)
        Clips.run({ outcome ->
            if (isDestroyed) return@run
            buttons.forEach { it.isEnabled = true }
            if (!outcome.ok) return@run pageError(outcome.message)
            if (outcome.message.isNotEmpty()) Clips.toast(this, outcome.message)
            load()
        }) { work(settings.accountClient()) }
    }

    // ---- The password ----

    private fun showPasskeyChoice() {
        val can = canConfirmWithPasskey()
        if (!can) withPasskey = false
        findViewById<View>(R.id.current_field).visibility = if (withPasskey) View.GONE else View.VISIBLE
        findViewById<View>(R.id.current_passkey).visibility = if (withPasskey) View.VISIBLE else View.GONE
        findViewById<Button>(R.id.password_use_passkey).apply {
            visibility = if (can) View.VISIBLE else View.GONE
            setText(if (withPasskey) R.string.use_password else R.string.use_passkey)
        }
        findViewById<View>(R.id.password_error).visibility = View.GONE
    }

    private fun showRules() {
        val check = PasswordRules.check(findViewById<EditText>(R.id.new_password).text.toString())
        for ((id, met) in listOf(R.id.change_rule_length to check.length, R.id.change_rule_upper to check.upper, R.id.change_rule_lower to check.lower, R.id.change_rule_digit to check.digit)) {
            val rule = findViewById<View>(id)
            rule.findViewById<View>(R.id.rule_mark).setBackgroundResource(if (met) R.drawable.bg_rule_ok else R.drawable.bg_rule_todo)
            rule.findViewById<View>(R.id.rule_tick).visibility = if (met) View.VISIBLE else View.INVISIBLE
            rule.findViewById<TextView>(R.id.rule_text).apply {
                setTextColor(getColor(if (met) R.color.text_primary else R.color.text_secondary))
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) stateDescription = getString(if (met) R.string.rule_met else R.string.rule_not_met)
            }
        }
    }

    private fun changePassword() {
        val current = findViewById<EditText>(R.id.current_password).text.toString()
        val next = findViewById<EditText>(R.id.new_password).text.toString()
        val repeat = findViewById<EditText>(R.id.repeat_password).text.toString()
        val error = findViewById<TextView>(R.id.password_error)
        when {
            !withPasskey && current.isEmpty() -> return say(error, getString(R.string.need_current_password))
            !PasswordRules.check(next).ok -> return say(error, getString(R.string.new_password_rules))
            next != repeat -> return say(error, getString(R.string.passwords_differ))
        }
        say(error, null)
        hideKeyboard()
        val go = findViewById<Button>(R.id.password_go)
        go.isEnabled = false
        go.setText(R.string.changing_password)
        fun finished(outcome: Clips.Outcome) {
            if (isDestroyed) return
            go.isEnabled = true
            go.setText(R.string.change_password)
            if (!outcome.ok) return say(error, outcome.message.ifEmpty { null })
            // The Cloud forgot the keys this phone kept for passkeys that can't unlock: so does this phone.
            settings.forgetPasskeyPhones()
            back()
            note(R.id.password_done)
            load()
        }
        if (!withPasskey) {
            return Clips.run(::finished) {
                val client = settings.accountClient()
                client.changePassword(next) { client.signed(current, "change-password") }
                ""
            }
        }
        passkeyProof("change-password", { message -> finished(Clips.Outcome(false, message)) }) { proof ->
            Clips.run(::finished) {
                settings.accountClient().changePassword(next) { proof }
                ""
            }
        }
    }

    // ---- Passkeys ----

    private fun addPasskey() {
        note(null)
        passkeyError(null)
        var rpId = ""
        confirm("add-passkey", R.string.confirm_passkey_intro, { client, proof ->
            val options = client.addPasskeyStart(proof)
            rpId = options.optJSONObject("rp")?.optString("id").orEmpty()
            NewPasskey.request(options)
        }) { outcome ->
            if (outcome.ok) makePasskey(outcome.message, rpId) else passkeyError(outcome.message)
        }
    }

    /**
     * Android's window makes the passkey, with PRF. If it has PRF but gave no
     * output, the new passkey is asked once more for it, as protocol.md says.
     */
    private fun makePasskey(request: String, rpId: String) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE) return
        val add = findViewById<View>(R.id.add_passkey_row)
        add.isEnabled = false
        Passkeys.create(this, request) { json, message ->
            if (json == null) {
                add.isEnabled = true
                return@create passkeyError(message.ifEmpty { null })
            }
            val made = runCatching { NewPasskey.parse(json) }.getOrElse {
                add.isEnabled = true
                return@create passkeyError(it.message)
            }
            if (made.prf != null || !made.prfEnabled || rpId.isEmpty()) return@create savePasskey(made, made.prf)
            Passkeys.get(this, NewPasskey.prfRequest(rpId, made.rawId)) { again, _ ->
                // Without it, the passkey still signs in; the password unlocks.
                savePasskey(made, again?.let { runCatching { PasskeyAnswer.parse(it).prf }.getOrNull() })
            }
        }
    }

    private fun savePasskey(made: NewPasskey, prf: ByteArray?) {
        Clips.run({ outcome ->
            if (isDestroyed) return@run
            findViewById<View>(R.id.add_passkey_row).isEnabled = true
            if (!outcome.ok) return@run passkeyError(outcome.message)
            note(R.id.passkey_done)
            load()
        }) {
            settings.accountClient().addPasskey(made, prf)
            prf?.fill(0)
            ""
        }
    }

    private fun confirmRemove(p: AccountPasskey) {
        note(null)
        passkeyError(null)
        val view = layoutInflater.inflate(R.layout.dialog_remove_passkey, null)
        view.findViewById<TextView>(R.id.remove_text).text = boldArg(getString(R.string.remove_passkey_text), p.name)
        val error = view.findViewById<TextView>(R.id.remove_error)
        dialog(view, R.string.remove, danger = true) { dialog, remove ->
            remove.setOnClickListener {
                remove.isEnabled = false
                say(error, null)
                Clips.run({ outcome ->
                    if (isDestroyed) return@run
                    remove.isEnabled = true
                    if (!outcome.ok) return@run say(error, outcome.message)
                    dialog.dismiss()
                    load()
                }) {
                    settings.accountClient().removePasskey(p.id)
                    settings.forgetPasskeyPhones(p.credentialId)
                    ""
                }
            }
        }.show()
    }

    // ---- Deleting the account ----

    private fun confirmDelete() {
        val view = layoutInflater.inflate(R.layout.dialog_delete, null)
        val password = view.findViewById<EditText>(R.id.delete_password)
        val error = view.findViewById<TextView>(R.id.delete_error)
        val link = view.findViewById<Button>(R.id.delete_passkey)
        passwordToggle(password, view.findViewById<ImageButton>(R.id.delete_password_show))
        link.visibility = if (canConfirmWithPasskey()) View.VISIBLE else View.GONE
        val dialog = dialog(view, R.string.delete, danger = true) { dialog, delete ->
            fun busy(on: Boolean) {
                delete.isEnabled = !on
                link.isEnabled = !on
                delete.setText(if (on) R.string.deleting else R.string.delete)
            }
            fun finished(outcome: Clips.Outcome) {
                if (outcome.ok) {
                    dialog.dismiss()
                    return leave(R.string.account_deleted)
                }
                if (isDestroyed) return
                busy(false)
                say(error, outcome.message.ifEmpty { null })
            }
            delete.setOnClickListener {
                val pw = password.text.toString()
                if (pw.isEmpty()) return@setOnClickListener say(error, getString(R.string.need_password))
                say(error, null)
                busy(true)
                Clips.run(::finished) {
                    val client = settings.accountClient()
                    client.deleteAccount(client.signed(pw, "delete-account"))
                    ""
                }
            }
            link.setOnClickListener {
                say(error, null)
                busy(true)
                passkeyProof("delete-account", { message -> finished(Clips.Outcome(false, message)) }) { proof ->
                    Clips.run(::finished) {
                        settings.accountClient().deleteAccount(proof)
                        ""
                    }
                }
            }
            onDone(password) { delete.performClick() }
        }
        dialog.window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_VISIBLE)
        dialog.show()
        password.requestFocus()
    }

    // ---- Confirm it's you ----

    /** "Use a passkey instead" shows when the account has passkeys and this phone can use them. */
    private fun canConfirmWithPasskey() = passkeysHere && passkeys?.passkeys?.isNotEmpty() == true

    /**
     * "Confirm it's you" for [purpose], [intro] saying why: the password, or
     * one of the account's passkeys. Then [act] runs with the proof, off the
     * main thread. A wrong password, a passkey the Cloud turns down or no
     * connection is said in the dialog, to try again; anything else closes
     * it, and [done] says it where it belongs.
     */
    private fun confirm(purpose: String, intro: Int, act: (CloudAccount, Proof) -> String, done: (Clips.Outcome) -> Unit) {
        val view = layoutInflater.inflate(R.layout.dialog_confirm, null)
        view.findViewById<TextView>(R.id.confirm_intro).setText(intro)
        val password = view.findViewById<EditText>(R.id.confirm_password)
        val error = view.findViewById<TextView>(R.id.confirm_error)
        val link = view.findViewById<Button>(R.id.confirm_passkey)
        passwordToggle(password, view.findViewById<ImageButton>(R.id.confirm_password_show))
        link.visibility = if (canConfirmWithPasskey()) View.VISIBLE else View.GONE
        val dialog = dialog(view, R.string.continue_, danger = false) { dialog, go ->
            fun busy(on: Boolean) {
                go.isEnabled = !on
                link.isEnabled = !on
                go.setText(if (on) R.string.checking else R.string.continue_)
            }
            fun finished(outcome: Clips.Outcome) {
                if (isDestroyed) return
                val e = outcome.error
                if (!outcome.ok && (e is ProofException || e?.kind == AppException.Kind.UNREACHABLE || e == null)) {
                    busy(false)
                    return say(error, outcome.message.ifEmpty { null })
                }
                dialog.dismiss()
                done(outcome)
            }
            go.setOnClickListener {
                val pw = password.text.toString()
                if (pw.isEmpty()) return@setOnClickListener say(error, getString(R.string.need_password))
                say(error, null)
                busy(true)
                hideKeyboard()
                Clips.run(::finished) {
                    val client = settings.accountClient()
                    act(client, client.signed(pw, purpose))
                }
            }
            link.setOnClickListener {
                say(error, null)
                busy(true)
                passkeyProof(purpose, { message -> finished(Clips.Outcome(false, message)) }) { proof ->
                    Clips.run(::finished) { act(settings.accountClient(), proof) }
                }
            }
            onDone(password) { go.performClick() }
        }
        dialog.window?.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_VISIBLE)
        dialog.show()
        password.requestFocus()
    }

    /**
     * One of the account's passkeys, in place of the password: the Cloud's
     * challenge for [purpose], then Android's passkey window. [then] gets the
     * proof; [failed] what to say instead ("" if the window was just closed).
     */
    private fun passkeyProof(purpose: String, failed: (String) -> Unit, then: (Proof) -> Unit) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE) return failed(getString(R.string.passkey_failed))
        Clips.run({ asked ->
            if (isDestroyed) return@run
            if (!asked.ok) return@run failed(asked.message)
            Passkeys.get(this, asked.message, R.string.passkey_not_here) { json, message ->
                if (json == null) return@get failed(message)
                runCatching { PasskeyAnswer.parse(json) }.fold({ then(Proof.passkey(it)) }, { failed(it.message.orEmpty()) })
            }
        }) { settings.accountClient().confirmRequest(purpose) }
    }

    // ---- Bits ----

    /**
     * A dialog over the page, in the menu's colours: Cancel, and [positive]
     * (red for [danger]), which [shown] wires up. It doesn't close by itself.
     */
    private fun dialog(view: View, positive: Int, danger: Boolean, shown: (AlertDialog, Button) -> Unit): AlertDialog {
        val d = AlertDialog.Builder(this)
            .setView(view)
            .setNegativeButton(R.string.cancel, null)
            .setPositiveButton(positive, null)
            .create()
        d.window?.setBackgroundDrawableResource(R.drawable.bg_dialog)
        d.setOnShowListener {
            val cancel = d.getButton(AlertDialog.BUTTON_NEGATIVE)
            val go = d.getButton(AlertDialog.BUTTON_POSITIVE)
            cancel.setTextColor(getColor(R.color.accent_text))
            go.setTextColor(getColor(if (danger) R.color.bad else R.color.accent_text))
            // Sentence case, as everywhere else in the app.
            for (b in listOf(cancel, go)) b.isAllCaps = false
            // A tap on it is for what this dialog shows, not for something drawn over it.
            go.filterTouchesWhenObscured = true
            shown(d, go)
        }
        d.setOnDismissListener { if (dialog === d) dialog = null }
        dialog = d
        return d
    }

    private fun say(view: TextView, message: String?) {
        view.text = message
        view.visibility = if (message.isNullOrEmpty()) View.GONE else View.VISIBLE
    }

    private companion object {
        val RULES = listOf(
            R.id.change_rule_length to R.string.rule_length,
            R.id.change_rule_upper to R.string.rule_upper,
            R.id.change_rule_lower to R.string.rule_lower,
            R.id.change_rule_digit to R.string.rule_digit,
        )
    }
}

/**
 * "Free plan · 2 of 3 devices", or "Premium · 3 of 24 devices" with Premium
 * in amber: in the menu, after a [star], and on the Account page, whose row
 * has its own.
 */
fun planLine(context: Context, account: AccountInfo, star: Boolean = true): CharSequence {
    if (account.plan != "premium") return context.getString(R.string.plan_free, account.deviceCount, account.limits.devices)
    val name = context.getString(R.string.premium)
    val premium = SpannableString(if (star) iconLabel(context, R.drawable.ic_star, R.color.accent_text, name, 14) else name).apply {
        setSpan(ForegroundColorSpan(context.getColor(R.color.accent_text)), 0, length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
    }
    return boldArg(context.getString(R.string.plan_premium, "%1\$s", account.deviceCount, account.limits.devices), premium)
}
