import UIKit

/// Reading the clipboard. iOS asks "Allow Paste?" when an app reads it, and
/// only after it has asked once does Settings list Paste from Other Apps for
/// the app. So the app remembers its first read: the paste guide, which
/// points to that setting, shows from then on. Reading happens in the app,
/// even from Control Center: only the app in front can read the clipboard.
enum Clipboard {
    /// The app's own setting that says it has read the clipboard.
    static let readMark = "readClipboard"

    /// The clipboard's text, read because the person asked for it (iOS may
    /// ask them first).
    static func text() -> String? {
        UserDefaults.standard.set(true, forKey: readMark)
        return UIPasteboard.general.string
    }
}
