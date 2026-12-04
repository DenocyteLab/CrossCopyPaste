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
            val sealed = settings.client().send(text)
            settings.lastClip = LastClip(sent = true, from = null, fromApp = null, chars = sealed.chars, at = System.currentTimeMillis())
            "Sent ${ServerClient.charsLabel(sealed.chars)}"
        }
    }

    /** Fetches and decrypts the waiting clip onto the clipboard; [done] gets a message for the user. */
    fun receive(context: Context, done: (Outcome) -> Unit) {
        val app = context.applicationContext
        val settings = Settings(app)
        if (!LocalNetwork.allowedFor(app, settings.serverUrl)) return done(Outcome(false, app.getString(R.string.local_network_needed)))
        run(done) {
            val received = try {
                settings.client().receive()
            } catch (e: DecryptException) {
                Reports.problem(app, "decrypt-failed")
                throw e
            }
            when (val r = received) {
                is Received.Clip -> {
                    main.post { write(app, r.text, settings.hidePreviews) }
                    val chars = E2e.chars(r.text)
                    settings.lastClip = LastClip(false, r.from, r.fromApp, chars, minOf(r.at, System.currentTimeMillis()))
                    "Received ${ServerClient.charsLabel(chars)}" + (r.from?.let { " from $it" } ?: "")
                }
                Received.Nothing -> NOTHING
            }
        }
    }

    /** Runs [work] off the main thread and hands its message (or its error) back on it. */
    fun run(done: (Outcome) -> Unit, work: () -> String) {
        worker.execute {
            val outcome = try {
                Outcome(true, work())
            } catch (e: AppException) {
                Outcome(false, e.message ?: "Something went wrong.", e)
            } catch (e: Exception) {
                Outcome(false, "Something went wrong: ${e.message}")
            }
            main.post { done(outcome) }
        }
    }

    fun toast(context: Context, msg: String) {
        Toast.makeText(context.applicationContext, msg, if (msg.length > 60) Toast.LENGTH_LONG else Toast.LENGTH_SHORT).show()
    }
}
