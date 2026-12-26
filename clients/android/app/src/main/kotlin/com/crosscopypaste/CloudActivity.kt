package com.crosscopypaste

import android.annotation.SuppressLint
import android.annotation.TargetApi
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings as SystemSettings
import android.text.Editable
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.TextWatcher
import android.text.style.ForegroundColorSpan
import android.text.style.TypefaceSpan
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.inputmethod.EditorInfo
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.window.OnBackInvokedDispatcher
import java.security.SecureRandom
import java.time.Instant

/**
 * Cross Copy Paste Cloud: signing in, or creating an account in three steps
 * (email, the emailed code, a password), as on the web. Either way this phone
 * becomes one of the account's devices, then the home screen takes over. A
 * phone set up with its own server keeps that setup until then: saving the
 * Cloud's tells that server it left ([Settings.saveCloud]).
 */
class CloudActivity : Activity() {
    internal enum class Step { SIGN_IN, UNLOCK, EMAIL, CODE, PASSWORD }

    private lateinit var settings: Settings
    private var step = Step.SIGN_IN
    internal var email = ""
    internal var code = ""

    /**
     * What the emailed codes are tied to: creating the account sends it, and so
     * does asking for another code, which then joins it. Kept like the address
     * while the person reads the email.
     */
    internal var attempt = ""

    /**
     * Signed in with a passkey that can't unlock: the password is still wanted.
     * Its token is kept outside this screen too ([Settings.pendingUnlocks]),
     * until it's unlocked or signed out ([release]), so that its place is
     * given up if the app is closed before then.
     */
    internal var unlocking: PasskeySignIn.Unlock? = null
        set(v) {
            field = v
            if (v != null && ::settings.isInitialized) settings.keepPendingUnlock(v.token)
        }

    /** "Unlocking…": the password is on its way. Leaving then would sign out what the unlock saves. */
    private var unlockSent = false
    private val ticker = Handler(Looper.getMainLooper())
    private var resendAt = 0L
    private val tick = object : Runnable {
        override fun run() {
            showResendWait()
            if (step == Step.CODE && System.currentTimeMillis() < resendAt) ticker.postDelayed(this, 1000)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        goEdgeToEdge()
        setContentView(R.layout.activity_cloud)
        applyInsets(findViewById(R.id.root))
        findViewById<ScrollView>(R.id.root).keepInView { currentFocus as? EditText }
        keepSheetClearOfBars()
        settings = Settings(this)

        findViewById<View>(R.id.back).setOnClickListener { back() }

        // Signing in
        passwordToggle(R.id.signin_password, R.id.signin_password_show)
        onDone(R.id.signin_password) { signIn() }
        findViewById<View>(R.id.signin_go).setOnClickListener { signIn() }
        findViewById<View>(R.id.forgot_password).setOnClickListener { openWeb("/reset") }
        findViewById<View>(R.id.signin_to_signup).setOnClickListener { show(Step.EMAIL) }
        findViewById<View>(R.id.use_own_server).setOnClickListener {
            startActivity(
                Intent(this, MainActivity::class.java)
                    .putExtra(MainActivity.EXTRA_OWN_SERVER, true)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
            )
            finish()
        }

        if (Passkeys.available(this)) showPasskeyButton()
        showLeaving()
        passwordToggle(R.id.unlock_password, R.id.unlock_password_show)
        onDone(R.id.unlock_password) { unlock() }
        findViewById<View>(R.id.unlock_go).setOnClickListener { unlock() }
        findViewById<View>(R.id.unlock_forgot).setOnClickListener { openWeb("/reset") }
        findViewById<View>(R.id.unlock_sign_out).setOnClickListener { leaveUnlock() }

        // Creating an account
        onDone(R.id.signup_email) { sendCode() }
        findViewById<View>(R.id.signup_email_go).setOnClickListener { sendCode() }
        findViewById<View>(R.id.signup_to_signin).setOnClickListener { show(Step.SIGN_IN) }
        setUpCodeBoxes()
        findViewById<View>(R.id.code_go).setOnClickListener { checkCode() }
        findViewById<View>(R.id.code_resend).setOnClickListener { resendCode() }
        findViewById<View>(R.id.code_other_address).setOnClickListener { show(Step.EMAIL) }
        passwordToggle(R.id.signup_password, R.id.signup_password_show)
        onDone(R.id.signup_password) { createAccount() }
        findViewById<EditText>(R.id.signup_password).addTextChangedListener(afterChange { showRules() })
        findViewById<View>(R.id.signup_go).setOnClickListener { createAccount() }
        showRules()

        // The full plan's sheet
        findViewById<View>(R.id.scrim).setOnClickListener { hideSheet() }
        findViewById<View>(R.id.sheet_manage).setOnClickListener { openWeb("/app") }
        findViewById<Button>(R.id.sheet_premium).apply {
            text = starLabel(this@CloudActivity, getString(R.string.go_premium))
            setOnClickListener { showPremiumSoon(this@CloudActivity) }
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            onBackInvokedDispatcher.registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT) { back() }
        }
        live = this
        if (savedInstanceState == null || !restore(savedInstanceState)) {
            show(if (intent.getStringExtra(EXTRA_MODE) == MODE_SIGN_UP) Step.EMAIL else Step.SIGN_IN)
        }
    }

    /** Where the person was, if this screen has to be made again (dark mode switched on, or while they read the email). */
    override fun onSaveInstanceState(state: Bundle) {
        super.onSaveInstanceState(state)
        state.putString("step", step.name)
        state.putString("email", email)
        state.putString("code", code)
        state.putString("attempt", attempt)
        state.putLong("resendAt", resendAt)
        unlocking?.let { state.putBundle("unlocking", toBundle(it)) }
    }

    private fun restore(state: Bundle): Boolean {
        val step = state.getString("step")?.let { runCatching { Step.valueOf(it) }.getOrNull() } ?: return false
        email = state.getString("email").orEmpty()
        code = state.getString("code").orEmpty()
        attempt = state.getString("attempt").orEmpty()
        resendAt = state.getLong("resendAt")
        unlocking = state.getBundle("unlocking")?.let(::fromBundle)
        if (step == Step.UNLOCK && unlocking == null) return false
        show(step)
        return true
    }

    override fun onDestroy() {
        ticker.removeCallbacks(tick)
        if (live === this) live = null
        // Left for good before unlocking: this phone's place on the account is free again.
        // Not while it's unlocking: if that fails, the place is given up then.
        if (isFinishing && !unlockSent) {
            unlocking?.let { pending ->
                unlocking = null
                release(settings, pending.token)
            }
        }
        super.onDestroy()
    }

    /**
     * Back steps back through the account's steps. Android 13+ gets the
     * callback registered in onCreate (and its predictive back); this is for
     * Android 10 to 12, which still call it.
     */
    @SuppressLint("GestureBackNavigation")
    @Deprecated("Framework back handling, for Android 12 and older")
    override fun onBackPressed() = back()

    private fun back() {
        when {
            findViewById<View>(R.id.sheet_frame).visibility == View.VISIBLE -> hideSheet()
            step == Step.UNLOCK -> leaveUnlock()
            step == Step.CODE -> show(Step.EMAIL)
            step == Step.PASSWORD -> show(Step.CODE)
            else -> finish()
        }
    }

    internal fun show(next: Step) {
        step = next
        val views = mapOf(
            Step.SIGN_IN to R.id.signin_view,
            Step.UNLOCK to R.id.unlock_view,
            Step.EMAIL to R.id.signup_email_view,
            Step.CODE to R.id.signup_code_view,
            Step.PASSWORD to R.id.signup_password_view,
        )
        for ((s, id) in views) findViewById<View>(id).visibility = if (s == next) View.VISIBLE else View.GONE
        findViewById<TextView>(R.id.title).setText(
            when (next) {
                Step.SIGN_IN -> R.string.sign_in
                Step.UNLOCK -> R.string.unlock_title
                else -> R.string.create_account
            },
        )
        when (next) {
            Step.SIGN_IN -> {
                if (email.isNotEmpty()) findViewById<EditText>(R.id.signin_email).setText(email)
                focus(if (email.isEmpty()) R.id.signin_email else R.id.signin_password)
            }
            Step.UNLOCK -> {
                findViewById<TextView>(R.id.unlock_intro).text = boldArg(getString(R.string.unlock_intro), unlocking?.email.orEmpty())
                focus(R.id.unlock_password)
            }
            Step.EMAIL -> {
                showSteps(R.id.steps_1, 1)
                if (email.isNotEmpty()) findViewById<EditText>(R.id.signup_email).setText(email)
                focus(R.id.signup_email)
            }
            Step.CODE -> {
                showSteps(R.id.steps_2, 2)
                findViewById<TextView>(R.id.code_sent_to).text = boldArg(getString(R.string.code_sent_to), email)
                showCode()
                ticker.removeCallbacks(tick)
                ticker.post(tick)
                focus(R.id.code_input)
            }
            Step.PASSWORD -> {
                showSteps(R.id.steps_3, 3)
                focus(R.id.signup_password)
            }
        }
        findViewById<View>(R.id.root).scrollTo(0, 0)
    }

    /**
     * Set up with its own server, "This phone leaves clips.example.com.", with
     * the server in medium, in place of "Self-hosting? Use your own server".
     */
    private fun showLeaving() {
        val leaving = settings.isSetUp && !settings.isCloud
        findViewById<View>(R.id.own_server).visibility = if (leaving) View.GONE else View.VISIBLE
        val line = findViewById<TextView>(R.id.leaves_server)
        line.visibility = if (leaving) View.VISIBLE else View.GONE
        if (!leaving) return
        val host = settings.host
        val text = SpannableStringBuilder(getString(R.string.join_leaves, host))
        val at = text.indexOf(host)
        text.setSpan(TypefaceSpan("sans-serif-medium"), at, at + host.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        text.setSpan(ForegroundColorSpan(getColor(R.color.text_primary)), at, at + host.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        line.text = text
    }

    // ---- Signing in ----

    private fun signIn() {
        val email = text(R.id.signin_email)
        val password = findViewById<EditText>(R.id.signin_password).text.toString()
        val error = findViewById<TextView>(R.id.signin_error)
        when {
            email.isEmpty() -> return showError(error, getString(R.string.need_email))
            password.isEmpty() -> return showError(error, getString(R.string.need_password))
        }
        this.email = email
        error.visibility = View.GONE
        busy(R.id.signin_go, R.string.signing_in, R.string.sign_in)
        Clips.run({ outcome ->
            done(R.id.signin_go, R.string.sign_in)
            when {
                outcome.ok -> finishSignedIn()
                outcome.error is PlanFullException -> showSheet(outcome.error)
                else -> showError(error, outcome.message)
            }
        }) {
            saveSession(CloudApi().signIn(email, password, thisPhone(this)), email)
            ""
        }
    }

    internal fun showPasskeyButton() {
        findViewById<View>(R.id.passkey_row).visibility = View.VISIBLE
        findViewById<Button>(R.id.signin_passkey).apply {
            text = keyLabel()
            setOnClickListener { if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) signInWithPasskey() }
        }
    }

    /** Asks the server, then Android's passkey window, then the server again. */
    @TargetApi(Build.VERSION_CODES.UPSIDE_DOWN_CAKE)
    private fun signInWithPasskey() {
        val error = findViewById<TextView>(R.id.passkey_error)
        error.visibility = View.GONE
        findViewById<View>(R.id.signin_error).visibility = View.GONE
        hideKeyboard()
        passkeyBusy(true)
        fun failed(message: String) {
            passkeyBusy(false)
            if (message.isNotEmpty()) showError(error, message)
        }
        Clips.run({ asked ->
            if (!asked.ok) return@run failed(asked.message)
            if (isDestroyed) return@run
            Passkeys.get(this, asked.message) { json, message ->
                if (json == null) return@get failed(message)
                var signedIn: PasskeySignIn? = null
                Clips.run({ outcome ->
                    passkeyBusy(false)
                    val s = signedIn
                    when {
                        outcome.error is PlanFullException -> showSheet(outcome.error)
                        !outcome.ok -> showError(error, outcome.message)
                        s is PasskeySignIn.Unlock -> askForPassword(settings, s)
                        else -> finishSignedIn()
                    }
                }) {
                    val answer = PasskeyAnswer.parse(json)
                    val s = CloudApi().passkeySignIn(answer, thisPhone(this), settings.passkeyPhone(answer.credentialId), PasskeyKey::unwrap)
                    if (s is PasskeySignIn.Done) saveSession(s.session, s.email)
                    signedIn = s
                    ""
                }
            }
        }) { CloudApi().passkeyRequest() }
    }

    private fun passkeyBusy(busy: Boolean) {
        findViewById<Button>(R.id.signin_passkey).apply {
            isEnabled = !busy
            text = if (busy) getString(R.string.signing_in) else keyLabel()
        }
        findViewById<View>(R.id.signin_go).isEnabled = !busy
    }

    /** "Sign in with a passkey", with the key drawn in, so it stays centred. */
    private fun keyLabel() = iconLabel(this, R.drawable.ic_key, R.color.accent_text, getString(R.string.sign_in_passkey))

    private fun unlock() {
        val pending = unlocking ?: return
        val password = findViewById<EditText>(R.id.unlock_password).text.toString()
        val error = findViewById<TextView>(R.id.unlock_error)
        if (password.isEmpty()) return showError(error, getString(R.string.need_password))
        error.visibility = View.GONE
        busy(R.id.unlock_go, R.string.unlocking, R.string.unlock)
        unlockSent = true
        Clips.run({ outcome ->
            unlockSent = false
            done(R.id.unlock_go, R.string.unlock)
            when {
                outcome.ok -> {
                    unlocking = null // it's signed in now
                    finishSignedIn()
                }
                // Closed meanwhile (from Recents, say), which waited for this: its place is free again.
                isFinishing -> release(settings, pending.token)
                else -> showError(error, outcome.message)
            }
        }) {
            val session = pending.unlock(password, api())
            saveSession(session, pending.email)
            rememberPasskey(pending.credentialId, session)
            ""
        }
    }

    /** So that the passkey is enough on this phone from now on. Best effort: without it, the password is asked again. */
    private fun rememberPasskey(credentialId: String, session: CloudSession) {
        runCatching {
            val phone = E2e.b64(ByteArray(16).also(SecureRandom()::nextBytes))
            settings.client().rememberPasskey(credentialId, phone, PasskeyKey.wrap(session.contentKey))
            settings.keepPasskeyPhone(credentialId, phone)
        }
    }

    /**
     * Back to signing in. This phone became a device when the passkey signed
     * in: frees its place again. Not while it's unlocking (Back does nothing
     * then): the request has a deadline, and its outcome comes soon.
     */
    private fun leaveUnlock() {
        if (unlockSent) return
        val pending = unlocking
        unlocking = null
        findViewById<EditText>(R.id.unlock_password).setText("")
        findViewById<View>(R.id.unlock_error).visibility = View.GONE
        show(Step.SIGN_IN)
        if (pending != null) release(settings, pending.token)
    }

    // ---- Creating an account ----

    private fun sendCode() {
        val email = text(R.id.signup_email)
        val error = findViewById<TextView>(R.id.signup_email_error)
        if (!email.contains('@')) return showError(error, getString(R.string.need_email))
        error.visibility = View.GONE
        busy(R.id.signup_email_go, R.string.sending, R.string.continue_)
        // Back at the address and on again: another code for the same attempt.
        val asked = attempt.takeIf { email == this.email }
        var got = ""
        Clips.run({ outcome ->
            done(R.id.signup_email_go, R.string.continue_)
            if (outcome.ok) {
                if (email != this.email) code = ""
                this.email = email
                attempt = got
                resendAt = System.currentTimeMillis() + RESEND_WAIT
                show(Step.CODE)
            } else {
                showError(error, outcome.message)
            }
        }) {
            got = CloudApi().startSignUp(email, asked)
            ""
        }
    }

    private fun resendCode() {
        val error = findViewById<TextView>(R.id.code_error)
        error.visibility = View.GONE
        val email = email
        val asked = attempt
        var got = ""
        Clips.run({ outcome ->
            if (outcome.ok) {
                attempt = got
                resendAt = System.currentTimeMillis() + RESEND_WAIT
                ticker.post(tick)
                Clips.toast(this, getString(R.string.code_resent))
            } else {
                showError(error, outcome.message)
            }
        }) {
            got = CloudApi().startSignUp(email, asked)
            ""
        }
    }

    private fun setUpCodeBoxes() {
        val input = findViewById<EditText>(R.id.code_input)
        input.addTextChangedListener(afterChange {
            code = it.filter(Char::isDigit).take(6)
            showCode()
            if (code.length == 6) findViewById<TextView>(R.id.code_error).visibility = View.GONE
        })
        input.setOnFocusChangeListener { _, _ -> showCode() }
        input.setOnEditorActionListener { _, action, _ ->
            if (action == EditorInfo.IME_ACTION_DONE) checkCode()
            action == EditorInfo.IME_ACTION_DONE
        }
    }

    /** Draws the code into the six boxes; the next one to type is outlined. */
    private fun showCode() {
        val input = findViewById<EditText>(R.id.code_input)
        if (input.text.toString() != code) {
            input.setText(code)
            input.setSelection(code.length)
        }
        for (i in 0 until 6) {
            val box = findViewById<TextView>(CODE_BOXES[i])
            box.text = code.getOrNull(i)?.toString() ?: ""
            box.setBackgroundResource(if (i == code.length.coerceAtMost(5) && input.hasFocus()) R.drawable.bg_code_box_active else R.drawable.bg_code_box)
        }
    }

    private fun showResendWait() {
        val left = resendAt - System.currentTimeMillis()
        val wait = findViewById<TextView>(R.id.code_wait)
        val resend = findViewById<View>(R.id.code_resend)
        if (left > 0) {
            val s = (left + 999) / 1000
            wait.text = getString(R.string.code_resend_in, "%d:%02d".format(s / 60, s % 60))
            wait.visibility = View.VISIBLE
            resend.visibility = View.GONE
        } else {
            wait.visibility = View.GONE
            resend.visibility = View.VISIBLE
        }
    }

    private fun checkCode() {
        if (code.length != 6) return showError(findViewById(R.id.code_error), getString(R.string.need_code))
        show(Step.PASSWORD)
    }

    private fun showRules() {
        val check = PasswordRules.check(findViewById<EditText>(R.id.signup_password).text.toString())
        val rules = listOf(
            Rule(R.id.rule_length, R.id.rule_length_mark, R.id.rule_length_tick, check.length),
            Rule(R.id.rule_upper, R.id.rule_upper_mark, R.id.rule_upper_tick, check.upper),
            Rule(R.id.rule_lower, R.id.rule_lower_mark, R.id.rule_lower_tick, check.lower),
            Rule(R.id.rule_digit, R.id.rule_digit_mark, R.id.rule_digit_tick, check.digit),
        )
        for (r in rules) {
            findViewById<View>(r.mark).setBackgroundResource(if (r.met) R.drawable.bg_rule_ok else R.drawable.bg_rule_todo)
            findViewById<View>(r.tick).visibility = if (r.met) View.VISIBLE else View.INVISIBLE
            findViewById<TextView>(r.text).apply {
                setTextColor(getColor(if (r.met) R.color.text_primary else R.color.text_secondary))
                // Said aloud as well as shown with the tick (Android 11+).
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    stateDescription = getString(if (r.met) R.string.rule_met else R.string.rule_not_met)
                }
            }
        }
        listOf(R.id.rule_bar_1, R.id.rule_bar_2, R.id.rule_bar_3, R.id.rule_bar_4).forEachIndexed { i, id ->
            findViewById<View>(id).setBackgroundResource(if (i < check.met) R.drawable.bg_bar_on else R.drawable.bg_bar_off)
        }
    }

    private fun createAccount() {
        val password = findViewById<EditText>(R.id.signup_password).text.toString()
        val error = findViewById<TextView>(R.id.signup_error)
        if (!PasswordRules.check(password).ok) return showError(error, getString(R.string.password_rules_unmet))
        error.visibility = View.GONE
        busy(R.id.signup_go, R.string.creating_account, R.string.create_account)
        val email = email
        val attempt = attempt
        val code = code
        Clips.run({ outcome ->
            done(R.id.signup_go, R.string.create_account)
            val e = outcome.error
            when {
                outcome.ok -> finishSignedIn()
                e is SignUpException && e.step == SignUpException.CODE -> {
                    show(Step.CODE)
                    showError(findViewById(R.id.code_error), outcome.message)
                }
                e is SignUpException && e.step == SignUpException.EMAIL -> {
                    show(Step.EMAIL)
                    showError(findViewById(R.id.signup_email_error), outcome.message)
                }
                else -> showError(error, outcome.message)
            }
        }) {
            saveSession(CloudApi().finishSignUp(email, attempt, code, password, thisPhone(this)), email)
            ""
        }
    }

    // ---- Signed in ----

    /** Keeps the session, and what the account is (best effort: the home screen asks again). */
    private fun saveSession(session: CloudSession, email: String) {
        settings.saveCloud(session, email)
        runCatching { settings.client().device() }.getOrNull()?.let { me ->
            Reports.allowed(this, me.reports)
            settings.account = me.account
            if (me.name.isNotEmpty()) settings.deviceName = me.name
        }
    }

    private fun finishSignedIn() {
        startActivity(
            Intent(this, MainActivity::class.java)
                .putExtra(MainActivity.EXTRA_JUST_SET_UP, true)
                .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
        )
        finish()
    }

    // ---- The full plan ----

    internal fun showSheet(full: PlanFullException) {
        findViewById<TextView>(R.id.sheet_title).text = getString(R.string.room_for, full.limit)
        val premium = settings.cloudPlans.second
        findViewById<TextView>(R.id.sheet_text).text = when {
            full.plan == "premium" -> getString(R.string.room_premium, full.limit)
            else -> getString(R.string.room_free, full.limit, premium.devices)
        }
        findViewById<View>(R.id.sheet_premium).visibility = if (full.plan == "premium") View.GONE else View.VISIBLE
        val list = findViewById<LinearLayout>(R.id.sheet_devices)
        list.removeAllViews()
        for (d in full.devices) list.addView(deviceRow(d))
        list.visibility = if (full.devices.isEmpty()) View.GONE else View.VISIBLE
        hideKeyboard()
        findViewById<View>(R.id.sheet_frame).visibility = View.VISIBLE
        findViewById<View>(R.id.sheet).apply {
            translationY = 600f
            animate().translationY(0f).setDuration(220).start()
        }
    }

    private fun hideSheet() {
        findViewById<View>(R.id.sheet_frame).visibility = View.GONE
    }

    /** One of the devices filling the plan: its icon, name, and when it was last seen. */
    private fun deviceRow(d: AccountDevice): View {
        val row = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = android.view.Gravity.CENTER_VERTICAL
            minimumHeight = dp(46)
        }
        val app = d.app?.substringBefore('/')
        row.addView(ImageView(this).apply {
            setImageResource(
                when (app) {
                    "android" -> R.drawable.ic_phone
                    "ios" -> R.drawable.ic_iphone
                    "macos" -> R.drawable.ic_laptop
                    else -> R.drawable.ic_desktop
                },
            )
            imageTintList = getColorStateList(R.color.text_secondary)
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
        }, LinearLayout.LayoutParams(dp(20), dp(20)))
        row.addView(TextView(this).apply {
            text = d.name
            textSize = 15f
            setTextColor(getColor(R.color.text_primary))
            setSingleLine()
            ellipsize = android.text.TextUtils.TruncateAt.END
        }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply { marginStart = dp(12) })
        val seen = d.lastSeen?.let { runCatching { Format.ago(Instant.parse(it).toEpochMilli()) }.getOrNull() }
        if (seen != null) {
            row.addView(TextView(this).apply {
                text = seen
                textSize = 14f
                setTextColor(getColor(R.color.text_secondary))
            }, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(12) })
        }
        return row
    }

    private fun keepSheetClearOfBars() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
        val sheet = findViewById<View>(R.id.sheet)
        val bottom = sheet.paddingBottom
        sheet.setOnApplyWindowInsetsListener { v, insets ->
            v.setPadding(v.paddingLeft, v.paddingTop, v.paddingRight, bottom + insets.getInsets(WindowInsets.Type.systemBars()).bottom)
            insets
        }
    }

    // ---- Bits ----

    private fun showSteps(id: Int, n: Int) {
        val row = findViewById<LinearLayout>(id)
        row.removeAllViews()
        val dots = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        for (i in 1..3) {
            dots.addView(View(this).apply { setBackgroundResource(if (i <= n) R.drawable.bg_bar_on else R.drawable.bg_bar_off) },
                LinearLayout.LayoutParams(dp(if (i == n) 22 else 8), dp(8)).apply { if (i > 1) marginStart = dp(5) })
        }
        dots.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
        row.addView(dots)
        row.addView(TextView(this).apply {
            text = getString(R.string.step_of, n)
            textSize = 13f
            setTextColor(getColor(R.color.text_secondary))
            typeface = android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL)
        }, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { marginStart = dp(10) })
    }

    private class Rule(val text: Int, val mark: Int, val tick: Int, val met: Boolean)

    private fun passwordToggle(fieldId: Int, buttonId: Int) = passwordToggle(findViewById<EditText>(fieldId), findViewById<ImageButton>(buttonId))

    private fun onDone(fieldId: Int, action: () -> Unit) = onDone(findViewById<EditText>(fieldId), action)

    private fun busy(button: Int, busyText: Int, idleText: Int) {
        findViewById<Button>(button).apply {
            isEnabled = false
            setText(busyText)
            tag = idleText
        }
        hideKeyboard()
    }

    private fun done(button: Int, idleText: Int) {
        findViewById<Button>(button).apply {
            isEnabled = true
            setText(idleText)
        }
    }

    private fun showError(view: TextView, message: String) {
        view.text = message
        view.visibility = View.VISIBLE
    }

    private fun text(id: Int) = findViewById<EditText>(id).text.toString().trim()

    private fun focus(id: Int) {
        findViewById<View>(id).requestFocus()
    }

    private fun openWeb(path: String) = openCloudPage(this, path)

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()

    companion object {
        private fun toBundle(u: PasskeySignIn.Unlock) = Bundle().apply {
            putString("email", u.email)
            putString("token", u.token)
            putString("credentialId", u.credentialId)
            putString("name", u.name)
        }

        private fun fromBundle(b: Bundle): PasskeySignIn.Unlock? = runCatching {
            PasskeySignIn.Unlock(
                b.getString("email")!!,
                b.getString("token")!!,
                b.getString("credentialId")!!,
                b.getString("name")!!,
            )
        }.getOrNull()

        /** The screen that's there now. */
        @SuppressLint("StaticFieldLeak")
        private var live: CloudActivity? = null

        /** The Cloud's API, for unlocking and giving places up. Tests point it at a stand-in server. */
        @JvmStatic
        internal var api: () -> CloudApi = { CloudApi() }

        /**
         * When the app starts afresh: each passkey sign-in left waiting for
         * the password when the app was closed, or whose sign-out failed,
         * gives its place on the account up, as leaving the screen would have.
         * Not one a screen still asks for.
         */
        fun releaseLeftOver(context: Context, api: CloudApi = this.api()) {
            val settings = Settings(context.applicationContext)
            val asked = live?.unlocking?.token
            for (token in settings.pendingUnlocks) if (token != asked) release(settings, token, api)
        }

        /**
         * A passkey's sign-in that wants the password: asked for on the
         * screen that's there. With none left (it was closed meanwhile), its
         * place is given up, and kept until that's done, as if it was left.
         */
        internal fun askForPassword(settings: Settings, s: PasskeySignIn.Unlock) {
            val now = live
            if (now == null || now.isFinishing) {
                settings.keepPendingUnlock(s.token)
                release(settings, s.token)
            } else {
                now.unlocking = s
                now.show(Step.UNLOCK)
            }
        }

        /**
         * Signs out a passkey's sign-in no longer waiting for the password,
         * then forgets it as left waiting: only then, so that if the app is
         * closed first, [releaseLeftOver] tries again. Never this phone's own
         * device: one that was unlocked and saved meanwhile stays signed in.
         * On [Clips]' one worker, after anything asked before it.
         */
        private fun release(settings: Settings, token: String, api: CloudApi = this.api()) {
            Clips.run({}) {
                if (!settings.isOwnToken(token)) api.signOut(token)
                settings.forgetPendingUnlock(token)
                ""
            }
        }

        const val EXTRA_MODE = "mode"
        const val MODE_SIGN_IN = "sign_in"
        const val MODE_SIGN_UP = "sign_up"
        private const val RESEND_WAIT = 60_000L
        private val CODE_BOXES = listOf(R.id.code_0, R.id.code_1, R.id.code_2, R.id.code_3, R.id.code_4, R.id.code_5)

        /** This phone's name for the device list: the name set in Android's settings, or its model, cut to a device name's length. */
        private fun deviceName(context: Context): String = DeviceName.cut(
            SystemSettings.Global.getString(context.contentResolver, SystemSettings.Global.DEVICE_NAME)?.trim()?.takeIf { it.isNotEmpty() }
                ?: Build.MODEL.ifEmpty { "Android phone" },
        )

        private fun thisPhone(context: Context) = NewDevice(deviceName(context), phoneId(context, CloudApi.CLOUD_URL))
    }
}

/** A TextWatcher for "after it changed". */
fun afterChange(action: (String) -> Unit) = object : TextWatcher {
    override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}

    override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}

    override fun afterTextChanged(s: Editable?) = action(s?.toString() ?: "")
}

/** Opens a page of crosscopypaste.com in the browser. */
fun openCloudPage(context: Context, path: String) {
    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(CloudApi.CLOUD_URL + path))) }
        .onFailure { Clips.toast(context, "No browser to open ${CloudApi.CLOUD_URL}$path") }
}

/** Go Premium, until buying opens (purchases come with the stores). */
fun showPremiumSoon(context: Context) {
    android.app.AlertDialog.Builder(context)
        .setTitle(R.string.premium_soon_title)
        .setMessage(R.string.premium_soon)
        .setPositiveButton(R.string.ok, null)
        .show()
}

/** "★ Go Premium". */
fun starLabel(context: Context, label: String): CharSequence = iconLabel(context, R.drawable.ic_star, R.color.ink, label)

/** A button's label with its icon drawn in, so both stay centred on a full-width button. */
fun iconLabel(context: Context, icon: Int, color: Int, label: String, dp: Int = 18): CharSequence {
    val drawable = context.getDrawable(icon)!!.mutate().apply {
        val size = (dp * context.resources.displayMetrics.density).toInt()
        setBounds(0, 0, size, size)
        setTint(context.getColor(color))
    }
    return android.text.SpannableString("  $label").apply {
        setSpan(android.text.style.ImageSpan(drawable, android.text.style.ImageSpan.ALIGN_CENTER), 0, 1, android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
    }
}
