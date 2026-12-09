package com.crosscopypaste

import android.Manifest
import android.app.Activity
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.Rect
import android.graphics.Typeface
import android.os.Build
import android.text.InputType
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.style.StyleSpan
import android.view.KeyEvent
import android.view.View
import android.view.WindowInsets
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.ImageButton
import android.widget.ScrollView

/** Lets the background glow run behind the status and navigation bars (Android 11+). */
fun Activity.goEdgeToEdge() {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
    window.setDecorFitsSystemWindows(false)
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.VANILLA_ICE_CREAM) {
        @Suppress("DEPRECATION")
        window.statusBarColor = Color.TRANSPARENT
        @Suppress("DEPRECATION")
        window.navigationBarColor = Color.TRANSPARENT
    }
}

/** Nothing may be drawn over this screen, so that a tap is for what it shows (Android 12+). */
fun Activity.hideOverlays() {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) return
    if (checkSelfPermission(Manifest.permission.HIDE_OVERLAY_WINDOWS) == PackageManager.PERMISSION_GRANTED) window.setHideOverlayWindows(true)
}

/** Keeps content clear of the system bars, cutouts and keyboard. */
fun applyInsets(root: View) {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
    val (l, t, r, b) = listOf(root.paddingLeft, root.paddingTop, root.paddingRight, root.paddingBottom)
    root.setOnApplyWindowInsetsListener { v, insets ->
        val i = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout() or WindowInsets.Type.ime())
        v.setPadding(l + i.left, t + i.top, r + i.right, b + i.bottom)
        insets
    }
}

/**
 * Scrolls [target] (what's being typed in) above the keyboard whenever the
 * keyboard, or anything else, changes how much room there is. A ScrollView
 * doesn't do this itself: the keyboard's room is padding to it (see [applyInsets]).
 */
fun ScrollView.keepInView(target: () -> View?) {
    var room = -1
    addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ ->
        val now = height - paddingBottom
        if (now == room) return@addOnLayoutChangeListener
        room = now
        post { target()?.let(::scrollInto) }
    }
}

/** Scrolls just enough to show all of [view], or at least its top. */
fun ScrollView.scrollInto(view: View) {
    if (!view.isShown) return
    val r = Rect(0, 0, view.width, view.height)
    offsetDescendantRectToMyCoords(view, r)
    val gap = (12 * resources.displayMetrics.density).toInt()
    val below = r.bottom + gap - (scrollY + height - paddingBottom)
    val above = r.top - gap - (scrollY + paddingTop)
    val by = if (above < 0) above else below.coerceIn(0, above)
    if (by != 0) smoothScrollBy(0, by)
}

/** [template] (with one %1$s) filled in with [arg] in bold. */
fun boldArg(template: String, arg: CharSequence): CharSequence {
    val at = template.indexOf("%1\$s")
    if (at < 0) return template
    return SpannableStringBuilder(template.substring(0, at)).apply {
        val start = length
        append(arg)
        setSpan(StyleSpan(Typeface.BOLD), start, length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        append(template.substring(at + 4))
    }
}

/** The eye beside a password: shows what was typed, or hides it again. */
fun passwordToggle(field: EditText, button: ImageButton) {
    button.setOnClickListener {
        val shown = field.inputType and InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD == InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
        val at = field.selectionEnd
        field.inputType = InputType.TYPE_CLASS_TEXT or if (shown) InputType.TYPE_TEXT_VARIATION_PASSWORD else InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
        field.setSelection(at.coerceIn(0, field.text.length))
        button.setImageResource(if (shown) R.drawable.ic_eye else R.drawable.ic_eye_off)
        button.contentDescription = button.context.getString(if (shown) R.string.show_password else R.string.hide_password)
    }
}

/** [action] when the keyboard's Done (or a hardware Enter) is pressed in [field]. */
fun onDone(field: EditText, action: () -> Unit) {
    field.setOnEditorActionListener { _, id, event ->
        val enter = id == EditorInfo.IME_ACTION_DONE || (event?.keyCode == KeyEvent.KEYCODE_ENTER && event.action == KeyEvent.ACTION_DOWN)
        if (enter) action()
        enter
    }
}

fun Activity.hideKeyboard() {
    currentFocus?.let { getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(it.windowToken, 0) }
}
