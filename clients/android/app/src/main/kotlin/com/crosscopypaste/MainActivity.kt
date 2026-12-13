package com.crosscopypaste

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.app.Activity
import android.app.StatusBarManager
import android.content.ComponentName
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.graphics.PointF
import android.graphics.Rect
import android.graphics.Typeface
import android.graphics.drawable.Icon
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.method.LinkMovementMethod
import android.text.style.ForegroundColorSpan
import android.text.style.RelativeSizeSpan
import android.text.style.TypefaceSpan
import android.view.Gravity
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.Button
import android.widget.CompoundButton
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.PopupWindow
import android.widget.ScrollView
import android.widget.TextView
import kotlin.math.hypot

/** What a status dot shows, and its colour. */
enum class Tone(val color: Int) {
    READY(R.color.ok),
    BUSY(R.color.accent),
    SETUP(R.color.warn),
    PROBLEM(R.color.bad),

    /** News, not a problem: the update card. */
    INFO(R.color.info),
}

/**
 * The one screen. Not set up yet: the welcome (Cross Copy Paste Cloud), or
 * how to set this phone up with your own server. Set up: Send and Receive,
 * this phone (name, last clip, previews) and the shortcuts, with the Cloud
 * account in a menu at the top.
 */
class MainActivity : Activity() {
    private lateinit var settings: Settings
    private lateinit var welcomeView: View
    private lateinit var setupView: View
    private lateinit var homeView: View
    private lateinit var avatar: TextView
    private lateinit var status: StatusCard
    private val snackbar by lazy { Snackbar(this) }
    private lateinit var nameRow: View
    private lateinit var nameEdit: View
    private lateinit var nameInput: EditText
    private lateinit var renameSave: Button
    private lateinit var hidePreviews: CompoundButton

    /** Which of the three is showing. */
    private var shownScreen: View? = null

    /** "Set up again" was tapped: show the setup steps although this phone is set up. */
    private var settingUpAgain = false

    /** "Use your own server" was chosen on the welcome: show the setup steps. */
    private var ownServer = false

    /** This version is too old for the server, which was asked which one it offers ([showProblem]). Until Ready shows again. */
    private var tooOldAsked = false
    private var afterLocalNetwork: (() -> Unit)? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        goEdgeToEdge()
        setContentView(R.layout.activity_main)
        applyInsets(findViewById(R.id.root))
        findViewById<ScrollView>(R.id.root).keepInView { nameEdit } // with its Save button
        settings = Settings(this)

        welcomeView = findViewById(R.id.welcome_view)
        setupView = findViewById(R.id.setup_view)
        homeView = findViewById(R.id.home_view)
        avatar = findViewById(R.id.avatar)
        status = StatusCard()
        nameRow = findViewById(R.id.name_row)
        nameEdit = findViewById(R.id.name_edit)
        nameInput = findViewById(R.id.name_input)
        renameSave = findViewById(R.id.rename_save)
        hidePreviews = findViewById(R.id.hide_previews)

        findViewById<TextView>(R.id.no_server).movementMethod = LinkMovementMethod.getInstance()
        findViewById<TextView>(R.id.footer).text = getString(R.string.footer, versionName())

        findViewById<View>(R.id.paste_code).setOnClickListener { pasteSetupCode() }
        findViewById<View>(R.id.setup_back).setOnClickListener {
            settingUpAgain = false
            ownServer = false
            render()
        }
        // The app starts afresh: a join, or a passkey's sign-in waiting for the password, that Android
        // closed it in the middle of gives its place up.
        if (savedInstanceState == null) {
            JoinActivity.releaseLeftOver(this)
            CloudActivity.releaseLeftOver(this)
        }
        ownServer = savedInstanceState?.getBoolean("ownServer") ?: intent.getBooleanExtra(EXTRA_OWN_SERVER, false)
        settingUpAgain = savedInstanceState?.getBoolean("settingUpAgain") ?: false

        // The welcome: the Cloud, or your own server.
        findViewById<View>(R.id.welcome_create).setOnClickListener { openCloud(CloudActivity.MODE_SIGN_UP) }
        findViewById<View>(R.id.welcome_sign_in).setOnClickListener { openCloud(CloudActivity.MODE_SIGN_IN) }
        findViewById<View>(R.id.welcome_own_server).setOnClickListener {
            ownServer = true
            render()
        }

        // The Cloud account.
        avatar.setOnClickListener { openAccountMenu() }
        findViewById<View>(R.id.credits).setOnClickListener { openCloudPage(this, "/credits") }
        findViewById<View>(R.id.privacy).setOnClickListener { openCloudPage(this, "/privacy") }
        findViewById<View>(R.id.welcome_credits).setOnClickListener { openCloudPage(this, "/credits") }
        findViewById<View>(R.id.welcome_privacy).setOnClickListener { openCloudPage(this, "/privacy") }
        findViewById<View>(R.id.account_premium).findViewById<Button>(R.id.premium_go).apply {
            text = starLabel(this@MainActivity, getString(R.string.go_premium))
            visibility = View.VISIBLE
            setOnClickListener { showPremiumSoon(this@MainActivity) }
        }
        findViewById<View>(R.id.set_up_again).setOnClickListener {
            settingUpAgain = true
            render()
        }
        // Set up with your own server: the Cloud's sign-in, which leaves it only once signed in.
        findViewById<View>(R.id.cloud_sign_in).setOnClickListener { openCloud(CloudActivity.MODE_SIGN_IN) }

        findViewById<View>(R.id.send).setOnClickListener { send() }
        findViewById<View>(R.id.receive).setOnClickListener { receive() }

        findViewById<View>(R.id.rename).setOnClickListener { startRename() }
        findViewById<View>(R.id.rename_cancel).setOnClickListener { endRename() }
        renameSave.setOnClickListener { saveRename() }
        nameInput.setOnEditorActionListener { _, action, event ->
            val enter = action == EditorInfo.IME_ACTION_DONE || (event?.keyCode == KeyEvent.KEYCODE_ENTER && event.action == KeyEvent.ACTION_DOWN)
            if (enter) saveRename()
            enter
        }

        hidePreviews.isChecked = settings.hidePreviews
        // A preference, not part of the setup: it applies as soon as it's flipped.
        hidePreviews.setOnCheckedChangeListener { _, on -> settings.hidePreviews = on }

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) {
            // Apps can only ask to add tiles on Android 13+.
            findViewById<TextView>(R.id.tiles_detail).setText(R.string.shortcut_tiles_manual)
        }
        for ((switch, integration) in switches()) {
            findViewById<CompoundButton>(switch).setOnCheckedChangeListener { _, on ->
                if (on == integration.isEnabled(this)) return@setOnCheckedChangeListener
                val changed = runCatching { integration.setEnabled(this, on) }
                    .onFailure { Clips.toast(this, "Android didn't allow that change: ${it.message}") }
                    .isSuccess
                // Stock Android drops switched-off tiles from Quick Settings. Samsung
                // keeps them and brings them back by itself, so there Android may ask
                // for a tile that would return anyway; either answer ends up fine.
                if (changed && on && integration == Integration.TILES) addTiles()
                showSwitches() // also puts the switch back if the change failed
            }
        }
    }

    override fun onSaveInstanceState(state: Bundle) {
        super.onSaveInstanceState(state)
        state.putBoolean("ownServer", ownServer)
        state.putBoolean("settingUpAgain", settingUpAgain)
    }

    override fun onResume() {
        super.onResume()
        render()
        if (settings.isSetUp && !settingUpAgain && checkConnection) check()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        // A new setup has just finished (JoinActivity, or signing in): show it.
        if (intent.getBooleanExtra(EXTRA_JUST_SET_UP, false)) {
            settingUpAgain = false
            ownServer = false
            status.reset()
        }
        if (intent.getBooleanExtra(EXTRA_OWN_SERVER, false)) ownServer = true
    }

    override fun onDestroy() {
        status.stop()
        super.onDestroy()
    }

    /** Shows the welcome, the setup steps or the home screen, filled in. */
    private fun render() {
        val setUp = settings.isSetUp
        val showWelcome = !setUp && !ownServer
        val showSetup = (!setUp && ownServer) || (setUp && settingUpAgain)
        val screen = if (showWelcome) welcomeView else if (showSetup) setupView else homeView
        if (screen !== shownScreen) {
            // The three share one scroller, which keeps where it was: start at the top.
            shownScreen = screen
            endRename()
            val scroller = findViewById<ScrollView>(R.id.root)
            currentFocus?.clearFocus()
            scroller.scrollTo(0, 0)
            scroller.post { scroller.scrollTo(0, 0) } // and after it's laid out, when its height has changed
        }
        welcomeView.visibility = if (showWelcome) View.VISIBLE else View.GONE
        setupView.visibility = if (showSetup) View.VISIBLE else View.GONE
        homeView.visibility = if (setUp && !settingUpAgain) View.VISIBLE else View.GONE
        findViewById<View>(R.id.setup_back).visibility = if (showSetup) View.VISIBLE else View.GONE
        val cloud = settings.isCloud
        avatar.visibility = if (screen === homeView && cloud && settings.account != null) View.VISIBLE else View.GONE
        if (showWelcome) return showWelcome()
        if (showSetup) return
        findViewById<TextView>(R.id.device_name).text = settings.deviceName
        findViewById<TextView>(R.id.device_host).setText(R.string.encrypted)
        for (id in listOf(R.id.own_server_divider, R.id.own_server_row, R.id.cloud_instead_divider, R.id.cloud_instead_row)) {
            findViewById<View>(id).visibility = if (cloud) View.GONE else View.VISIBLE
        }
        findViewById<TextView>(R.id.footer).text = getString(if (cloud) R.string.footer_cloud else R.string.footer, versionName())
        showAccount()
        showVia()
        showLastClip()
        showSwitches()
        if (!status.shown) status.show(readyText(), Tone.READY)
    }

    /** "Ready · crosscopypaste.com" (the Cloud) or your own server's address, as in the other apps. */
    private fun readyText(): CharSequence = boldArg(getString(R.string.status_ready), settings.host)

    // ---- The welcome ----

    private fun showWelcome() {
        val plans = settings.cloudPlans
        val free = findViewById<TextView>(R.id.welcome_free)
        val known = plans.first.devices > 0 // 0 is no limit
        free.text = if (known) getString(R.string.welcome_free, plans.first.devices) else ""
        free.visibility = if (known) View.VISIBLE else View.GONE
        findViewById<View>(R.id.welcome_free_divider).visibility = free.visibility
        findViewById<View>(R.id.welcome_card_end).visibility = if (known) View.GONE else View.VISIBLE
        fillPremium(findViewById(R.id.welcome_premium), plans.second)
        findViewById<TextView>(R.id.welcome_version).text = getString(R.string.welcome_version, versionName())
        loadPlans()
    }

    /**
     * What the plans give comes from the Cloud: asked for when its welcome
     * shows, once each time the app starts. Not for somebody who chose a server
     * of their own, who never asked anything of the Cloud.
     */
    private fun loadPlans() {
        if (plansAsked || !checkConnection) return
        plansAsked = true
        Clips.run({ if (!settings.isSetUp) render() }) {
            CloudApi().plans()?.let { settings.cloudPlans = it }
            ""
        }
    }

    /** Fills a Premium card from what the plan gives. */
    private fun fillPremium(card: View, premium: Limits) {
        val words = Words.clipWords(premium.clipBytes).replaceFirstChar { it.uppercase() }
        card.findViewById<TextView>(R.id.premium_words).text =
            boldArg(getString(R.string.premium_words, "%1\$s", Words.pages(premium.clipBytes)), words)
        card.findViewById<TextView>(R.id.premium_devices).apply {
            text = getString(R.string.premium_devices, premium.devices)
            setTypeface(typeface, Typeface.BOLD)
        }
    }

    private fun openCloud(mode: String) {
        startActivity(Intent(this, CloudActivity::class.java).putExtra(CloudActivity.EXTRA_MODE, mode))
    }

    // ---- The Cloud account ----

    /** The Cloud account: the profile icon, and Premium on the free plan. */
    private fun showAccount() {
        val account = settings.account.takeIf { settings.isCloud }
        val card = findViewById<View>(R.id.account_premium)
        val free = account != null && account.plan != "premium"
        if (free) fillPremium(card, account.premium ?: settings.cloudPlans.second)
        card.visibility = if (free) View.VISIBLE else View.GONE
        if (account == null) return
        avatar.text = account.email.firstOrNull()?.uppercase() ?: ""
        avatar.contentDescription = getString(R.string.account_menu, account.email)
    }

    /** The account's menu: who's signed in, the plan, the Account page, and signing out. */
    internal fun openAccountMenu(): PopupWindow? {
        val account = settings.account ?: return null
        val view = layoutInflater.inflate(R.layout.account_menu, FrameLayout(this), false)
        view.findViewById<TextView>(R.id.account_email).text = account.email
        view.findViewById<TextView>(R.id.account_plan).apply {
            text = planLine(this@MainActivity, account)
            visibility = if (account.limits.devices > 0) View.VISIBLE else View.GONE
        }
        view.findViewById<TextView>(R.id.account_clips).apply {
            text = getString(R.string.clips_up_to, Words.clipWords(account.limits.clipBytes))
            visibility = if (account.limits.clipBytes > 0) View.VISIBLE else View.GONE
        }
        val density = resources.displayMetrics.density
        val menu = PopupWindow(view, (300 * density).toInt(), ViewGroup.LayoutParams.WRAP_CONTENT, true)
        fun row(id: Int, action: () -> Unit) = view.findViewById<View>(id).setOnClickListener {
            menu.dismiss()
            action()
        }
        row(R.id.menu_account) { startActivity(Intent(this, AccountActivity::class.java)) }
        row(R.id.menu_sign_out, ::signOut)
        menu.setBackgroundDrawable(getDrawable(R.drawable.bg_menu))
        menu.elevation = 12 * density
        avatar.foreground = getDrawable(R.drawable.bg_avatar_ring)
        menu.setOnDismissListener { avatar.foreground = null }
        // Under the icon, its right edge on the icon's (which has 4dp of room around it).
        val edge = (-4 * density).toInt()
        menu.showAsDropDown(avatar, edge, (4 * density).toInt(), Gravity.END)
        return menu
    }

    /** Signs out: this phone leaves the account's devices (freeing its place), and forgets its keys. */
    private fun signOut() {
        avatar.isEnabled = false
        status.show(getString(R.string.signing_out), Tone.BUSY)
        Clips.run({ outcome ->
            avatar.isEnabled = true
            if (outcome.ok || outcome.error?.kind == AppException.Kind.REVOKED) {
                forgetThisPhone()
                Clips.toast(this, getString(R.string.signed_out))
            } else {
                showProblem(outcome)
            }
        }) {
            settings.client().signOut()
            ""
        }
    }

    /** Back to the welcome, with nothing of the old setup left. */
    private fun forgetThisPhone() {
        settings.forget()
        if (isDestroyed) return
        status.reset()
        settingUpAgain = false
        ownServer = false
        render()
        if (checkConnection) loadPlans()
    }

    private fun showLastClip() {
        val last = settings.lastClip
        val chip = findViewById<FrameLayout>(R.id.last_chip)
        val icon = findViewById<ImageView>(R.id.last_icon)
        val from = findViewById<TextView>(R.id.last_from)
        val app = findViewById<TextView>(R.id.last_app)
        val detail = findViewById<TextView>(R.id.last_detail)
        when {
            last == null -> {
                chip.setBackgroundResource(R.drawable.bg_icon_chip)
                icon.setImageResource(R.drawable.ic_received)
                icon.imageTintList = ColorStateList.valueOf(getColor(R.color.text_secondary))
                icon.contentDescription = null
                from.setText(R.string.last_none)
                app.text = ""
                detail.setText(R.string.last_none_detail)
            }
            last.sent -> {
                chip.setBackgroundResource(R.drawable.bg_icon_chip)
                icon.setImageResource(R.drawable.ic_sent)
                icon.imageTintList = ColorStateList.valueOf(getColor(R.color.accent_text))
                icon.contentDescription = getString(R.string.last_sent_desc)
                from.setText(R.string.last_sent)
                app.text = ""
                detail.text = getString(R.string.last_detail, Format.ago(last.at), ServerClient.charsLabel(last.chars))
            }
            else -> {
                chip.setBackgroundResource(R.drawable.bg_received_chip)
                icon.setImageResource(R.drawable.ic_received)
                icon.imageTintList = ColorStateList.valueOf(getColor(R.color.ok))
                icon.contentDescription = getString(R.string.last_received_desc)
                from.text = last.from ?: "Unknown device"
                app.text = ServerClient.appLabel(last.fromApp)?.let { " · $it" } ?: ""
                detail.text = getString(R.string.last_detail, Format.ago(last.at), ServerClient.charsLabel(last.chars))
            }
        }
    }

    /** Checks the connection, and picks up a rename made in the web UI. */
    private fun check() {
        if (!LocalNetwork.allowedFor(this, settings.serverUrl)) {
            // Asking from here would ask again every time the app comes back: offer a button.
            status.show(getString(R.string.local_network_title), Tone.SETUP, getString(R.string.local_network_why), R.string.action_allow) { withLocalNetwork(::check) }
            return
        }
        status.show(getString(R.string.status_checking, settings.host), Tone.BUSY)
        Clips.run({ outcome ->
            if (outcome.ok) {
                status.show(readyText(), Tone.READY)
                render()
                checkForUpdate()
            } else {
                showProblem(outcome)
            }
        }) {
            val me = settings.client().device()
            Reports.allowed(this, me.reports)
            if (me.name.isNotEmpty() && me.name != settings.deviceName) settings.deviceName = me.name
            if (me.via != settings.via) settings.via = me.via
            if (me.account != null) settings.account = me.account
            settings.clipBytes = me.clipBytes
            ""
        }
    }

    /** The badge on this phone's icon: Wi-Fi when it reaches the server on the home network, a globe through a public address. */
    private fun showVia() {
        val badge = findViewById<ImageView>(R.id.via_badge)
        val local = settings.via == "local"
        // The Cloud is always reached through the web: no badge needed there.
        if (settings.isCloud || (settings.via != "local" && settings.via != "web")) {
            badge.visibility = View.GONE
            return
        }
        badge.visibility = View.VISIBLE
        badge.setBackgroundResource(if (local) R.drawable.bg_via_local else R.drawable.bg_via_web)
        badge.setImageResource(if (local) R.drawable.ic_wifi else R.drawable.ic_globe)
        badge.imageTintList = getColorStateList(if (local) R.color.via_local_fg else R.color.via_web_fg)
        badge.contentDescription = getString(if (local) R.string.via_local else R.string.via_web, settings.host)
    }

    // ---- Updates (the copy from the website) ----

    /**
     * Asks the server which version of this app is the newest (GET
     * /api/status), for the update card: after the connection check, so a
     * server that can't be reached isn't asked, and at most every 6 hours,
     * answered or not. The answer is kept, so the card shows at once next
     * time. A failed try says nothing, and keeps the last answer. [now]
     * skips the 6 hours: this version is too old for the server, which still
     * answers the status. Google Play's copy never asks: it shows no card.
     */
    private fun checkForUpdate(now: Boolean = false) {
        if (BuildConfig.PLAY || !checkConnection) return
        val server = settings.serverUrl
        val asked = System.currentTimeMillis()
        if (!now && !Updates.due(settings.newestAsked, asked)) return
        // Asked now, before the answer: coming back to the app meanwhile doesn't ask again.
        settings.keepNewest(server, settings.newestApp, asked)
        Clips.run({ if (!isDestroyed) showUpdate() }) {
            runCatching { settings.statusClient().newestApp() }.onSuccess { newest ->
                // Set up with another server meanwhile: this answer isn't its.
                if (settings.serverUrl == server) settings.keepNewest(server, newest, asked)
            }
            ""
        }
    }

    /**
     * The update card, while a newer version is out ([Updates.offer]): which,
     * and a button that gets its file in the browser, which Android installs
     * over this one. It stays until the app is updated. Not while the status
     * card shows a problem, which comes first: one too old for the server has
     * its own "Download update" there.
     */
    private fun showUpdate() {
        val card = findViewById<View>(R.id.update_card)
        val newer = Updates.offer(settings.newestApp, BuildConfig.VERSION_NAME, BuildConfig.PLAY)?.takeUnless { status.problem }
        card.visibility = if (newer != null) View.VISIBLE else View.GONE
        if (newer == null) return
        findViewById<View>(R.id.update_dot).backgroundTintList = ColorStateList.valueOf(getColor(Tone.INFO.color))
        val title = SpannableStringBuilder(getString(R.string.update_title, newer)).append(' ')
        val start = title.length
        // Held together, so on a narrow screen it goes to the next line whole.
        title.append(getString(R.string.update_have, BuildConfig.VERSION_NAME).replace(' ', '\u00A0'))
        for (span in listOf(RelativeSizeSpan(14f / 16f), ForegroundColorSpan(getColor(R.color.text_secondary)), TypefaceSpan("sans-serif"))) {
            title.setSpan(span, start, title.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        // Only when it changes: it's read out each time it does, and this runs with every status.
        val shown = findViewById<TextView>(R.id.update_title)
        if (shown.text.toString() != title.toString()) shown.text = title
        findViewById<View>(R.id.update_go).setOnClickListener {
            val url = Updates.downloadUrl(newer)
            if (!view(url)) Clips.toast(this, "No browser to open $url")
        }
    }

    /**
     * "Download update" when the server needs a newer version: the APK of the
     * version the server names, as the update card's, or the website's
     * download page while it names none ([Updates.tooOldPage]). In Google
     * Play's copy, its Play listing (in the Play Store app, or the browser on
     * a phone without it).
     */
    private fun openUpdatePage() {
        if (BuildConfig.PLAY) {
            if (!view(Updates.PLAY_APP) && !view(Updates.PLAY_WEB)) Clips.toast(this, "No browser to open ${Updates.PLAY_WEB}")
            return
        }
        val url = Updates.tooOldPage(settings.newestApp, BuildConfig.VERSION_NAME)
        if (!view(url)) Clips.toast(this, "No browser to open $url")
    }

    /** Opens [url] in the app for it, or the browser; false if there's none. */
    private fun view(url: String): Boolean = runCatching { startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url))) }.isSuccess

    private fun send() {
        val text = Clips.read(this)
        if (text == null) {
            snackbar.show(getString(R.string.clipboard_empty), ok = false)
            return
        }
        withLocalNetwork {
            setBusy(Busy.SEND)
            Clips.send(this, text) { setBusy(null); showOutcome(it) }
        }
    }

    private fun receive() {
        withLocalNetwork {
            setBusy(Busy.RECEIVE)
            Clips.receive(this) { setBusy(null); showOutcome(it) }
        }
    }

    internal enum class Busy { SEND, RECEIVE }

    /**
     * Send or Receive under way: a spinner on its tile, "Sending…" under it,
     * and both tiles wait. [animate] is off for screenshots, which would
     * otherwise wait for an endless spin to finish.
     */
    internal fun setBusy(busy: Busy?, animate: Boolean = true) {
        fun tile(tile: Int, icon: Int, progress: Int, caption: Int, idle: Int, working: Int, on: Boolean) {
            findViewById<View>(icon).visibility = if (on) View.INVISIBLE else View.VISIBLE
            val spinner = findViewById<View>(progress)
            spinner.visibility = if (on) View.VISIBLE else View.GONE
            spinner.animate().cancel()
            spinner.rotation = 0f
            if (on && animate) spin(spinner)
            findViewById<TextView>(caption).setText(if (on) working else idle)
            findViewById<View>(tile).isEnabled = busy == null
        }
        tile(R.id.send, R.id.send_icon, R.id.send_progress, R.id.send_caption, R.string.send_caption, R.string.sending, busy == Busy.SEND)
        tile(R.id.receive, R.id.receive_icon, R.id.receive_progress, R.id.receive_caption, R.string.receive_caption, R.string.receiving, busy == Busy.RECEIVE)
    }

    /** Turns [v] once a second while it's shown (ValueAnimator honours "Remove animations"). */
    private fun spin(v: View) {
        v.animate().rotationBy(360f).setDuration(900).setInterpolator(android.view.animation.LinearInterpolator())
            .withEndAction { if (v.visibility == View.VISIBLE) spin(v) }.start()
    }

    /**
     * Sent or received: a snackbar says so, and the status line, which is
     * about the connection, says it's ready. Problems stay in the status line,
     * with what to do about them.
     */
    internal fun showOutcome(outcome: Clips.Outcome, animate: Boolean = true) {
        if (outcome.ok) {
            status.show(readyText(), Tone.READY)
            snackbar.show(outcome.message, ok = outcome.message != Clips.NOTHING, animate = animate)
            showLastClip()
        } else {
            showProblem(outcome)
        }
    }

    /** What went wrong, and a button to do something about it where there is one. */
    fun showProblem(outcome: Clips.Outcome) {
        val (title, detail) = Clips.problemWords(this, outcome)
        when (outcome.error?.kind) {
            AppException.Kind.UNREACHABLE ->
                status.show(title, Tone.SETUP, detail, R.string.action_try_again, ::check)
            AppException.Kind.REVOKED ->
                if (settings.isCloud) {
                    status.show(title, Tone.PROBLEM, detail, R.string.sign_in) {
                        forgetThisPhone()
                        openCloud(CloudActivity.MODE_SIGN_IN)
                    }
                } else {
                    status.show(title, Tone.PROBLEM, detail, R.string.action_set_up_again) {
                        settingUpAgain = true
                        render()
                    }
                }
            AppException.Kind.UNTRUSTED ->
                status.show(title, Tone.PROBLEM, detail, R.string.action_set_up_again) {
                    settingUpAgain = true
                    render()
                }
            AppException.Kind.DECRYPT ->
                status.show(title, Tone.SETUP, detail)
            AppException.Kind.TOO_OLD -> {
                status.show(title, Tone.PROBLEM, detail, R.string.action_update, ::openUpdatePage)
                // Which version the server offers, for where Download update goes: asked at once, and once until it's no longer too old.
                if (!tooOldAsked) {
                    tooOldAsked = true
                    checkForUpdate(now = true)
                }
            }
            else -> status.show(title, Tone.PROBLEM)
        }
    }

    // ---- First run ----

    private fun pasteSetupCode() {
        val message = findViewById<TextView>(R.id.setup_message)
        val text = Clips.read(this)
        if (SetupCode.parse(text) == null) {
            message.setText(R.string.setup_no_code)
            message.visibility = View.VISIBLE
            return
        }
        message.visibility = View.GONE
        startActivity(Intent(this, JoinActivity::class.java).putExtra(JoinActivity.EXTRA_CODE, text))
    }

    // ---- Renaming this phone ----

    private fun startRename() {
        nameInput.setText(settings.deviceName)
        nameRow.visibility = View.GONE
        nameEdit.visibility = View.VISIBLE
        nameInput.requestFocus()
        nameInput.selectAll()
        getSystemService(InputMethodManager::class.java).showSoftInput(nameInput, 0)
        findViewById<ScrollView>(R.id.root).apply { post { scrollInto(nameEdit) } }
    }

    private fun endRename() {
        if (nameEdit.visibility != View.VISIBLE) return
        getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(nameInput.windowToken, 0)
        nameEdit.visibility = View.GONE
        nameRow.visibility = View.VISIBLE
        renameSave.isEnabled = true
    }

    /** Where a touch began, away from the name being typed: a tap there ends the renaming. */
    private var tapAway: PointF? = null

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        val slop = ViewConfiguration.get(this).scaledTouchSlop
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                val edit = Rect()
                val away = nameEdit.getGlobalVisibleRect(edit) && !edit.contains(event.x.toInt(), event.y.toInt())
                tapAway = if (away || (nameEdit.isShown && edit.isEmpty)) PointF(event.x, event.y) else null
            }
            // Scrolling isn't a tap.
            MotionEvent.ACTION_MOVE -> tapAway?.let { if (hypot(event.x - it.x, event.y - it.y) > slop) tapAway = null }
            MotionEvent.ACTION_CANCEL -> tapAway = null
        }
        val handled = super.dispatchTouchEvent(event)
        if (event.actionMasked == MotionEvent.ACTION_UP && tapAway != null) {
            tapAway = null
            nameEdit.post { endRename() } // after what was tapped has had its click
        }
        return handled
    }

    private fun saveRename() {
        val name = DeviceName.cut(nameInput.text.toString().trim())
        if (name.isEmpty() || name == settings.deviceName) return endRename()
        renameSave.isEnabled = false
        withLocalNetwork {
            Clips.run({ outcome ->
                renameSave.isEnabled = true
                if (outcome.ok) {
                    endRename()
                    render()
                    snackbar.show(outcome.message, ok = true)
                } else {
                    showProblem(outcome)
                }
            }) {
                val me = settings.client().rename(name)
                settings.deviceName = me.name
                if (me.via.isNotEmpty()) settings.via = me.via
                settings.clipBytes = me.clipBytes
                getString(R.string.renamed, me.name)
            }
        }
    }

    // ---- Local network permission (Android 17+, only for servers on your network) ----

    private fun withLocalNetwork(action: () -> Unit) {
        if (LocalNetwork.allowedFor(this, settings.serverUrl)) return action()
        afterLocalNetwork = action
        requestPermissions(arrayOf(LocalNetwork.PERMISSION), REQUEST_LOCAL_NETWORK)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode != REQUEST_LOCAL_NETWORK) return
        val action = afterLocalNetwork ?: return
        afterLocalNetwork = null
        if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED) {
            action()
        } else {
            status.show(getString(R.string.local_network_denied), Tone.PROBLEM)
        }
    }

    // ---- Shortcuts ----

    private fun switches() = listOf(
        R.id.tiles_switch to Integration.TILES,
        R.id.share_switch to Integration.SHARE_SHEET,
        R.id.select_switch to Integration.SELECTED_TEXT,
    )

    private fun showSwitches() {
        for ((switch, integration) in switches()) findViewById<CompoundButton>(switch).isChecked = integration.isEnabled(this)
    }

    /**
     * Asks Android to add both tiles; it shows its own "Add tile?" prompt, or
     * says nothing if a tile is already there. Declining both turns the switch
     * back off.
     */
    private fun addTiles(remaining: List<QuickTile> = QuickTile.entries, anyAdded: Boolean = false) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return
        val tile = remaining.firstOrNull()
        if (tile == null) {
            if (!anyAdded) {
                Integration.TILES.setEnabled(this, false)
                showSwitches()
                Clips.toast(this, getString(R.string.tiles_not_added))
            }
            return
        }
        getSystemService(StatusBarManager::class.java).requestAddTileService(
            ComponentName(this, tile.service),
            getString(tile.label),
            Icon.createWithResource(this, tile.icon),
            mainExecutor,
        ) { result ->
            // Anything but a plain "no" (added, already there, or an error) keeps the tiles on.
            addTiles(remaining.drop(1), anyAdded || result != StatusBarManager.TILE_ADD_REQUEST_RESULT_TILE_NOT_ADDED)
        }
    }

    private fun versionName(): String = runCatching { packageManager.getPackageInfo(packageName, 0).versionName }.getOrNull() ?: ""

    /**
     * The card at the top: a coloured dot (pulsing while busy), a title, and
     * for problems a detail and a button that does something about it.
     */
    inner class StatusCard {
        private val dot: View = findViewById(R.id.status_dot)
        private val title: TextView = findViewById(R.id.status_title)
        private val detail: TextView = findViewById(R.id.status_detail)
        private val button: Button = findViewById(R.id.status_action)
        private var pulse: ValueAnimator? = null
        var shown = false
            private set

        /**
         * It shows a problem, or something to do first (the local network,
         * say), so the update card waits. Busy doesn't change it: what's
         * under way ends in Ready or in a problem.
         */
        var problem = false
            private set

        /** Forgets what it said: the next render shows "Ready" afresh. */
        fun reset() {
            shown = false
        }

        fun show(text: CharSequence, tone: Tone, detailText: String? = null, action: Int? = null, onAction: (() -> Unit)? = null) {
            shown = true
            if (tone != Tone.BUSY) problem = tone == Tone.PROBLEM || tone == Tone.SETUP
            // Ready: a request went through, so this version isn't too old (any more).
            if (tone == Tone.READY) tooOldAsked = false
            showUpdate()
            title.text = text
            title.setTypeface(null, if (detailText.isNullOrEmpty()) Typeface.NORMAL else Typeface.BOLD)
            detail.text = detailText
            detail.visibility = if (detailText.isNullOrEmpty()) View.GONE else View.VISIBLE
            if (action != null && onAction != null) {
                button.setText(action)
                button.setOnClickListener { onAction() }
                button.visibility = View.VISIBLE
            } else {
                button.visibility = View.GONE
            }
            dot.backgroundTintList = ColorStateList.valueOf(getColor(tone.color))
            pulse?.cancel()
            dot.alpha = 1f
            if (tone == Tone.BUSY) {
                pulse = ObjectAnimator.ofFloat(dot, View.ALPHA, 1f, 0.25f).apply {
                    duration = 650
                    repeatMode = ValueAnimator.REVERSE
                    repeatCount = ValueAnimator.INFINITE
                    start()
                }
            }
        }

        fun stop() {
            pulse?.cancel()
        }
    }

    companion object {
        /** Set by [JoinActivity] and [CloudActivity] when a setup has just finished. */
        const val EXTRA_JUST_SET_UP = "just_set_up"

        /** Set by [CloudActivity]'s "Use your own server": show the setup steps. */
        const val EXTRA_OWN_SERVER = "own_server"
        private const val REQUEST_LOCAL_NETWORK = 2

        /** Tests turn this off: Robolectric has no server to check. */
        @JvmStatic
        var checkConnection = true

        /** The Cloud was asked what its plans give, since the app started ([loadPlans]). */
        private var plansAsked = false
    }
}
