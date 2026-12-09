package com.crosscopypaste

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.ColorStateList
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.View
import android.widget.Button
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.TextView
import org.json.JSONObject

/**
 * Adds this phone with a setup code: from the QR code (the Cloud's join link
 * opens this app itself; your own server's join page opens it with an
 * `intent:` link for `ccopy://setup#<code>` that names this app) or pasted in
 * the app. Shows who and where, connects once with the new token, and only
 * then saves it. Joining a Cloud account, leaving where the phone is now, or
 * trusting another certificate for the server it's on is asked about first: a
 * code can be somebody else's, who could then read what this phone sends.
 */
class JoinActivity : Activity() {
    private lateinit var settings: Settings
    private var code: SetupCode? = null

    /**
     * Connected, but not saved: the account is yet to be confirmed. Kept in
     * [Settings.pendingJoin] until it is, as [json].
     */
    internal class Pending(val code: SetupCode, val token: String, val key: ByteArray, val device: DeviceInfo, val ownCa: ByteArray?) {
        fun json(): String {
            val c = JSONObject().put("url", code.url).put("token", code.token).put("secret", E2e.b64(code.secret)).put("name", code.name).put("expires", code.expires)
            code.caSha256?.let { c.put("caSha256", E2e.b64(it)) }
            val d = JSONObject().put("id", device.id).put("name", device.name).put("via", device.via).put("reports", device.reports).put("clipBytes", device.clipBytes)
            device.account?.let { a ->
                d.put("email", a.email).put("plan", a.plan).put("limits", limits(a.limits)).put("deviceCount", a.deviceCount)
                a.premium?.let { d.put("premium", limits(it)) }
            }
            val o = JSONObject().put("code", c).put("token", token).put("key", E2e.b64(key)).put("device", d)
            ownCa?.let { o.put("ownCa", E2e.b64(it)) }
            return o.toString()
        }

        companion object {
            private fun limits(l: Limits) = JSONObject().put("clipBytes", l.clipBytes).put("devices", l.devices)

            fun from(json: String): Pending? = runCatching {
                val o = JSONObject(json)
                val c = o.getJSONObject("code")
                val d = o.getJSONObject("device")
                val code = SetupCode(
                    c.getString("url"),
                    c.getString("token"),
                    E2e.unb64(c.getString("secret")),
                    c.getString("name"),
                    c.getLong("expires"),
                    c.optString("caSha256").ifEmpty { null }?.let(E2e::unb64),
                )
                val account = d.optString("email").ifEmpty { null }?.let {
                    AccountInfo(it, d.optString("plan"), CloudApi.limits(d.getJSONObject("limits")), d.optInt("deviceCount"), d.optJSONObject("premium")?.let(CloudApi::limits))
                }
                val device = DeviceInfo(d.getString("id"), d.getString("name"), d.optString("via"), account, d.optBoolean("reports", true), d.optLong("clipBytes"))
                Pending(code, o.getString("token"), E2e.unb64(o.getString("key")), device, o.optString("ownCa").ifEmpty { null }?.let(E2e::unb64))
            }.getOrNull()
        }
    }

    private var pending: Pending? = null
    private val ticker = Handler(Looper.getMainLooper())
    private val tick = object : Runnable {
        override fun run() {
            showLeft()
            ticker.postDelayed(this, 15_000)
        }
    }
    private lateinit var connect: Button
    private lateinit var error: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        goEdgeToEdge()
        hideOverlays()
        setContentView(R.layout.activity_join)
        applyInsets(findViewById(R.id.root))
        settings = Settings(this)
        connect = findViewById(R.id.connect)
        error = findViewById(R.id.join_error)

        findViewById<View>(R.id.close).setOnClickListener { finish() }
        findViewById<View>(R.id.cancel).setOnClickListener { finish() }
        connect.setOnClickListener { connect() }
        findViewById<View>(R.id.join_account_go).setOnClickListener { joinAccount() }
        findViewById<View>(R.id.join_account_cancel).setOnClickListener { finish() }
        findViewById<View>(R.id.done).setOnClickListener { done() }
        // The question was up when the phone was turned, or when Android closed
        // the app (and now opens this screen again, or the same link was opened
        // again): it comes back. A join left from another code gives its place up.
        // (While a connection is under way, its answer comes here by itself.)
        @Suppress("DEPRECATION")
        val kept = lastNonConfigurationInstance as? Pending ?: if (connecting == null) kept(intent) else null
        if (kept != null) {
            code = kept.code
            if (asksAccount(kept)) askAccount(kept) else save(kept)
        } else {
            releaseLeftOver(this)
            load(intent)
        }
        // Only now, so that above, a join screen still asking its question (in
        // another task) keeps its join: releaseLeftOver skips the live screen's.
        live = this
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        // The same link again, while its question is up (scanned twice, say): the question stays.
        if (pending != null && pending?.code?.token == codeIn(intent)?.token) return
        release()
        load(intent)
    }

    /** The join kept for the setup code in [intent], if there is one. */
    private fun kept(intent: Intent?): Pending? {
        val token = codeIn(intent)?.token ?: return null
        return settings.pendingJoin?.let(Pending::from)?.takeIf { it.code.token == token }
    }

    /** The phone was turned: the question stays. */
    @Deprecated("Deprecated in Java")
    override fun onRetainNonConfigurationInstance(): Any? = pending

    override fun onDestroy() {
        if (isFinishing) release()
        if (live === this) live = null
        super.onDestroy()
    }

    override fun onResume() {
        super.onResume()
        ticker.post(tick)
    }

    override fun onPause() {
        ticker.removeCallbacks(tick)
        super.onPause()
    }

    /** The code is in the link's #fragment, or handed over by the app. */
    private fun codeIn(intent: Intent?): SetupCode? = SetupCode.parse(intent?.dataString ?: intent?.getStringExtra(EXTRA_CODE))

    private fun load(intent: Intent?) {
        val code = codeIn(intent)
        this.code = code
        when {
            code == null -> showResult(ok = false, R.string.status_problem, getString(R.string.join_bad))
            System.currentTimeMillis() >= code.expires -> showResult(ok = false, R.string.status_problem, getString(R.string.join_expired))
            else -> showConfirm(code)
        }
    }

    private fun showConfirm(code: SetupCode) {
        show(R.id.confirm_view)
        findViewById<TextView>(R.id.join_name).text = code.name
        findViewById<TextView>(R.id.join_host).text = code.host
        error.visibility = View.GONE
        showConnecting()
        showLeft()
    }

    private fun showLeft() {
        val code = code ?: return
        findViewById<TextView>(R.id.join_left).text = getString(R.string.join_left, Format.left(code.expires - System.currentTimeMillis()))
    }

    private fun show(which: Int) {
        for (id in intArrayOf(R.id.confirm_view, R.id.account_view, R.id.result_view)) {
            findViewById<View>(id).visibility = if (id == which) View.VISIBLE else View.GONE
        }
        findViewById<View>(R.id.root).scrollTo(0, 0)
    }

    private fun connect() {
        val code = code ?: return
        if (System.currentTimeMillis() >= code.expires) {
            showResult(ok = false, R.string.status_problem, getString(R.string.join_expired))
            return
        }
        if (LocalNetwork.isLocal(code.url) && !LocalNetwork.isAllowed(this)) {
            requestPermissions(arrayOf(LocalNetwork.PERMISSION), REQUEST_LOCAL_NETWORK)
            return
        }
        connecting = code.token
        showConnecting()
        error.visibility = View.GONE
        var got: Pending? = null
        val app = applicationContext
        val settings = settings
        Clips.run({ outcome ->
            connecting = null
            // This screen may have been made again meanwhile (dark mode switched on, say).
            val now = live?.takeIf { !it.isFinishing && it.code?.token == code.token }
            val p = got
            // Or it was left while connecting: given up for good, even if the
            // server can't be reached to hear it, so that the same link again
            // doesn't finish the setup by itself.
            if (now != null) now.connected(outcome, p) else if (p != null) release(settings, p, again = false)
        }) {
            // Swap the setup code's token for the phone's own and the content key;
            // the first request with it finishes its setup on the server, and the
            // code is dead. A code somebody else claimed first gets the server's
            // own words, shown like any other problem.
            val claimed = settings.client(code).claim(settings.claimKey(), phoneId(app, code.url))
            val key = CloudKeys.setupKey(code.secret, claimed.wrappedKey)
            val client = settings.client(code, claimed.token)
            val p = Pending(code, claimed.token, key, client.device(), client.ownCa)
            // From here the token is the only way back to this place: kept until it's answered.
            settings.pendingJoin = p.json()
            got = p
            ""
        }
    }

    private fun connected(outcome: Clips.Outcome, p: Pending?) {
        showConnecting()
        when {
            p == null -> {
                val e = outcome.error
                error.text = if (e?.kind == AppException.Kind.REVOKED) getString(R.string.join_unknown_device) else outcome.message
                error.visibility = View.VISIBLE
            }
            asksAccount(p) -> askAccount(p)
            else -> save(p)
        }
    }

    private fun showConnecting() {
        val busy = connecting != null && connecting == code?.token
        connect.isEnabled = !busy
        connect.setText(if (busy) R.string.join_connecting else R.string.join_connect)
    }

    /**
     * Whose account it is gets asked for the Cloud's, and whenever the phone
     * leaves another. A code for the server it's on now that brings another
     * certificate leaves it too: whoever answers at its address could have made
     * that code, and this phone would trust them there from then on.
     */
    internal fun asksAccount(p: Pending): Boolean {
        if (p.code.url != CloudApi.CLOUD_URL) return settings.isSetUp && (settings.serverUrl != p.code.url || !settings.trustsAlready(p.ownCa))
        return !(settings.isSetUp && settings.isCloud && settings.account?.email == p.device.account?.email)
    }

    internal fun askAccount(p: Pending) {
        pending = p
        val cloud = p.code.url == CloudApi.CLOUD_URL
        findViewById<TextView>(R.id.join_account_email).text =
            p.device.account?.email?.takeIf { cloud && it.isNotEmpty() } ?: getString(R.string.join_own_server)
        findViewById<TextView>(R.id.join_account_host).text = p.code.host
        findViewById<TextView>(R.id.join_leaves).apply {
            // The server it's on, with another certificate: that's why it asks, which it says
            // (rather than the same address twice).
            text = if (settings.serverUrl == p.code.url && !settings.trustsAlready(p.ownCa)) {
                getString(R.string.join_ca_changed)
            } else {
                getString(R.string.join_leaves, settings.account?.email?.ifEmpty { null } ?: settings.host)
            }
            visibility = if (settings.isSetUp) View.VISIBLE else View.GONE
        }
        show(R.id.account_view)
    }

    private fun joinAccount() {
        val p = pending ?: return
        pending = null
        save(p)
    }

    private fun save(p: Pending) {
        pending = null
        settings.saveSetup(p.code, p.token, p.key, p.device, p.ownCa)
        showResult(ok = true, R.string.join_done_title, getText(R.string.join_done_detail))
    }

    /** Not joining after all: this phone's place on the account is free again. */
    private fun release(p: Pending? = pending) {
        pending = null
        if (p != null) release(settings, p, again = true)
    }

    private fun showResult(ok: Boolean, title: Int, detail: CharSequence) {
        show(R.id.result_view)
        findViewById<FrameLayout>(R.id.result_badge).setBackgroundResource(if (ok) R.drawable.bg_check_circle else R.drawable.bg_step_number)
        findViewById<ImageView>(R.id.result_icon).apply {
            setImageResource(if (ok) R.drawable.ic_check else R.drawable.ic_close)
            imageTintList = ColorStateList.valueOf(getColor(if (ok) R.color.ok else R.color.warn))
        }
        findViewById<TextView>(R.id.result_title).setText(title)
        findViewById<TextView>(R.id.result_detail).text = detail
        findViewById<Button>(R.id.done).setText(if (ok) R.string.join_done else R.string.join_cancel)
    }

    private fun done() {
        if (settings.isSetUp) {
            startActivity(
                Intent(this, MainActivity::class.java)
                    .putExtra(MainActivity.EXTRA_JUST_SET_UP, true)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_NEW_TASK),
            )
        }
        finish()
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode != REQUEST_LOCAL_NETWORK) return
        if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED) {
            connect()
        } else {
            error.setText(R.string.local_network_denied)
            error.visibility = View.VISIBLE
        }
    }

    companion object {
        /** A pasted setup code (or link). */
        const val EXTRA_CODE = "code"
        private const val REQUEST_LOCAL_NETWORK = 3

        /** The screen that's there now, and the code it's connecting with. */
        @SuppressLint("StaticFieldLeak")
        private var live: JoinActivity? = null
        private var connecting: String? = null

        /**
         * A join that was never answered, because Android closed the app while
         * its question was up: gives its place up, now that the app starts
         * afresh. Not while a screen still asks it.
         */
        fun releaseLeftOver(context: Context) {
            val settings = Settings(context.applicationContext)
            val json = settings.pendingJoin ?: return
            val left = Pending.from(json)
            if (left == null) {
                settings.pendingJoin = null
                return
            }
            if (live?.pending?.token == left.token || connecting != null) return
            release(settings, left, again = false)
        }

        /**
         * Removes the device that [p] made, best effort, and forgets it. If the
         * server can't be reached, it's kept to try [again] on the next start
         * (once: a server that's gone for good isn't asked for ever).
         */
        private fun release(settings: Settings, p: Pending, again: Boolean) {
            fun forget() {
                if (settings.pendingJoin?.let(Pending::from)?.token == p.token) settings.pendingJoin = null
            }
            Clips.run({}) {
                if (!again) forget()
                try {
                    settings.client(p.code, p.token).signOut()
                } catch (e: AppException) {
                    if (e.kind == AppException.Kind.UNREACHABLE) return@run ""
                }
                forget()
                ""
            }
        }
    }
}
