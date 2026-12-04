package com.crosscopypaste

import android.annotation.SuppressLint
import android.app.Activity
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

/**
 * Adds this phone with a setup code: from the QR code (the web UI's join page
 * opens `ccopy://setup#<code>`) or pasted in the app. Shows who and where,
 * connects once with the new token, and only then saves it. Joining a Cloud
 * account, or leaving where the phone is now, is asked about first: a code can
 * be somebody else's, who could then read what this phone sends.
 */
class JoinActivity : Activity() {
    private lateinit var settings: Settings
    private var code: SetupCode? = null

    /** Connected, but not saved: the account is yet to be confirmed. */
    internal class Pending(val code: SetupCode, val token: String, val key: ByteArray, val device: DeviceInfo, val ownCa: ByteArray?)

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
        live = this
        connect = findViewById(R.id.connect)
        error = findViewById(R.id.join_error)

        findViewById<View>(R.id.close).setOnClickListener { finish() }
        findViewById<View>(R.id.cancel).setOnClickListener { finish() }
        connect.setOnClickListener { connect() }
        findViewById<View>(R.id.join_account_go).setOnClickListener { joinAccount() }
        findViewById<View>(R.id.join_account_cancel).setOnClickListener { finish() }
        findViewById<View>(R.id.done).setOnClickListener { done() }
        @Suppress("DEPRECATION")
        val kept = lastNonConfigurationInstance as? Pending
        if (kept != null) askAccount(kept) else load(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        release()
        load(intent)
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

    private fun load(intent: Intent?) {
        // The code is in the link's #fragment, or handed over by the app.
        val code = SetupCode.parse(intent?.dataString ?: intent?.getStringExtra(EXTRA_CODE))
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
            if (now != null) now.connected(outcome, p) else if (p != null) release(p)
        }) {
            // Swap the setup code's token for the phone's own and the content key;
            // the first request with it finishes its setup on the server, and the
            // code is dead.
            val claimed = settings.client(code).claim(phoneId(app))
            val key = CloudKeys.setupKey(code.secret, claimed.wrappedKey)
            val client = settings.client(code, claimed.token)
            got = Pending(code, claimed.token, key, client.device(), client.ownCa)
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

    /** Whose account it is gets asked for the Cloud's, and whenever the phone leaves another. */
    internal fun asksAccount(p: Pending): Boolean {
        if (p.code.url != CloudApi.CLOUD_URL) return settings.isSetUp && settings.serverUrl != p.code.url
        return !(settings.isSetUp && settings.isCloud && settings.account?.email == p.device.account?.email)
    }

    internal fun askAccount(p: Pending) {
        pending = p
        val cloud = p.code.url == CloudApi.CLOUD_URL
        findViewById<TextView>(R.id.join_account_email).text =
            p.device.account?.email?.takeIf { cloud && it.isNotEmpty() } ?: getString(R.string.join_own_server)
        findViewById<TextView>(R.id.join_account_host).text = p.code.host
        findViewById<TextView>(R.id.join_leaves).apply {
            text = getString(R.string.join_leaves, settings.account?.email?.ifEmpty { null } ?: settings.host)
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
        settings.saveSetup(p.code, p.token, p.key, p.device, p.ownCa)
        showResult(ok = true, R.string.join_done_title, getText(R.string.join_done_detail))
    }

    /** Not joining after all: this phone's place on the account is free again. */
    private fun release(p: Pending? = pending) {
        pending = null
        if (p != null) Clips.run({}) { settings.client(p.code, p.token).signOut(); "" }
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
    }
}
