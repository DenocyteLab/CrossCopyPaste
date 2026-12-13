package com.crosscopypaste

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PersistableBundle
import android.widget.Toast
import java.util.concurrent.Executors

/** Clipboard access and the send/receive flows shared by the app, the tiles and the share target. */
object Clips {
    /** The result of an action, for the user; [error] says what kind of problem, if any. */
    data class Outcome(val ok: Boolean, val message: String, val error: AppException? = null)

    /** Receive's answer when no clip is waiting: not an error, but nothing to celebrate either. */
    const val NOTHING = "Nothing to receive. The clip may have expired."

    private val worker = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())

    /** The clipboard's text. Android only allows this while our app has focus. */
    fun read(context: Context): String? {
        val clip = context.getSystemService(ClipboardManager::class.java).primaryClip ?: return null
        if (clip.itemCount == 0) return null
        return clip.getItemAt(0).coerceToText(context)?.toString()?.takeIf { it.isNotEmpty() }
    }

    /** Puts [text] on the clipboard; false (and a problem report) if Android refused. */
    fun write(context: Context, text: String, sensitive: Boolean): Boolean {
        val clip = ClipData.newPlainText("CrossCopyPaste", text)
        if (sensitive && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            clip.description.extras = PersistableBundle().apply { putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true) }
        }
        return try {
            context.getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
            true
        } catch (e: RuntimeException) {
            Reports.problem(context, "clipboard-failed")
            false
        }
    }

    /** Encrypts and sends [text] in the background; [done] gets a message for the user, on the main thread. */
    fun send(context: Context, text: String, done: (Outcome) -> Unit) {
        val app = context.applicationContext
        val settings = Settings(app)
        if (!LocalNetwork.allowedFor(app, settings.serverUrl)) return done(Outcome(false, app.getString(R.string.local_network_needed)))
        run(done) {
            val sealed = withLimit(settings) { it.send(text) }
            settings.lastClip = LastClip(sent = true, from = null, fromApp = null, chars = sealed.chars, at = System.currentTimeMillis())
            "Sent ${ServerClient.charsLabel(sealed.chars)}"
        }
    }

    /**
     * Fetches and decrypts the waiting clip onto the clipboard; [done] gets a
     * message for the user. The clipboard is written on the main thread, before
     * that message: if Android refuses, the message says so.
     */
    fun receive(context: Context, done: (Outcome) -> Unit) {
        val app = context.applicationContext
        val settings = Settings(app)
        if (!LocalNetwork.allowedFor(app, settings.serverUrl)) return done(Outcome(false, app.getString(R.string.local_network_needed)))
        var got: String? = null
        run({ outcome ->
            val text = got
            if (text == null || write(app, text, settings.hidePreviews)) {
                done(outcome)
            } else {
                val chars = ServerClient.charsLabel(E2e.chars(text))
                done(Outcome(false, "Received $chars, but Android didn't let Cross Copy Paste put them on the clipboard. Try again."))
            }
        }) {
            val received = try {
                withLimit(settings) { it.receive() }
            } catch (e: DecryptException) {
                Reports.problem(app, "decrypt-failed")
                throw e
            }
            when (val r = received) {
                is Received.Clip -> {
                    got = r.text
                    val chars = E2e.chars(r.text)
                    settings.lastClip = LastClip(false, r.from, r.fromApp, chars, minOf(r.at, System.currentTimeMillis()))
                    "Received ${ServerClient.charsLabel(chars)}" + (r.from?.let { " from $it" } ?: "")
                }
                Received.Nothing -> NOTHING
            }
        }
    }

    /**
     * Runs [action] with a client that knows the plan's clip size, as the
     * server last said it. A clip that doesn't fit may fit now (the account
     * went Premium since, say): the server is asked once more before it's
     * refused.
     */
    private fun <T> withLimit(settings: Settings, action: (ServerClient) -> T): T = try {
        action(settings.client())
    } catch (e: ClipTooLargeException) {
        val now = settings.client().device().clipBytes
        if (now != 0L && now <= e.limit) throw e
        settings.clipBytes = now
        action(settings.client())
    }

    /**
     * Runs [work] off the main thread and hands its message (or its error)
     * back on it. One thing at a time; every request has a deadline
     * ([ServerClient.request]), so one server can't hold up the rest.
     */
    fun run(done: (Outcome) -> Unit, work: () -> String) {
        worker.execute {
            val outcome = try {
                Outcome(true, work())
            } catch (e: AppException) {
                Outcome(false, e.message ?: "Something went wrong.", e)
            } catch (e: Exception) {
                Outcome(false, "Something went wrong: ${e.message}")
            } catch (e: OutOfMemoryError) {
                // A clip as large as a server of your own allows, on a phone that gives apps little memory.
                Outcome(false, "This clip is too large for this phone.")
            } catch (e: StackOverflowError) {
                Outcome(false, "The server's answer wasn't what this app expects.")
            }
            main.post { done(outcome) }
        }
    }

    /**
     * A problem as the app words it: a title, and a line of detail where there
     * is one, as the home screen's status card and the send card show it. The
     * messages start with the problem itself, which the title already says,
     * so the detail is what follows. Others are a title alone.
     */
    fun problemWords(context: Context, outcome: Outcome): Pair<String, String?> {
        val settings = Settings(context)
        val title = when (outcome.error?.kind) {
            AppException.Kind.UNREACHABLE -> context.getString(R.string.status_unreachable, settings.host)
            AppException.Kind.REVOKED -> context.getString(if (settings.isCloud) R.string.status_signed_out else R.string.status_removed)
            AppException.Kind.UNTRUSTED -> context.getString(R.string.status_untrusted)
            AppException.Kind.DECRYPT -> context.getString(R.string.status_decrypt)
            // "Update Cross Copy Paste", and why: the whole message.
            AppException.Kind.TOO_OLD -> return context.getString(R.string.status_too_old) to outcome.message
            else -> return outcome.message to null
        }
        return title to outcome.message.substringAfter(". ", outcome.message)
    }

    fun toast(context: Context, msg: String) {
        Toast.makeText(context.applicationContext, msg, if (msg.length > 60) Toast.LENGTH_LONG else Toast.LENGTH_SHORT).show()
    }
}
