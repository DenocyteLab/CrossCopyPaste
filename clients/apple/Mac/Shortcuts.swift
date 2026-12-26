import AppKit
import ApplicationServices
import Carbon.HIToolbox
import UserNotifications

/// What a keyboard shortcut does, in the order the Settings window lists them.
enum ShortcutAction: String, CaseIterable, Codable {
    case sendSelection
    case receivePaste
    case sendClipboard
    case receive

    var title: String {
        switch self {
        case .sendSelection: "Send selection"
        case .receivePaste: "Receive and paste"
        case .sendClipboard: "Send clipboard"
        case .receive: "Receive"
        }
    }

    var detail: String {
        switch self {
        case .sendSelection: "Sends what you’ve selected"
        case .receivePaste: "Pastes the latest clip where you are"
        case .sendClipboard: "Sends the clipboard as it is"
        case .receive: "Latest clip to the clipboard"
        }
    }

    /// Presses ⌘C or ⌘V in the app in front, which macOS allows once it's turned on (Keystrokes).
    var pressesKeys: Bool { self == .sendSelection || self == .receivePaste }
}

/// A key with modifiers, as Carbon's hot keys take them.
struct Shortcut: Codable, Equatable {
    var keyCode: UInt32
    /// Carbon modifier flags (cmdKey, optionKey, controlKey, shiftKey).
    var modifiers: UInt32

    static let defaults: [ShortcutAction: Shortcut] = {
        let all = UInt32(controlKey | optionKey | cmdKey)
        return [
            .sendSelection: Shortcut(keyCode: UInt32(kVK_ANSI_C), modifiers: all),
            .receivePaste: Shortcut(keyCode: UInt32(kVK_ANSI_V), modifiers: all),
            .sendClipboard: Shortcut(keyCode: UInt32(kVK_ANSI_S), modifiers: all),
            .receive: Shortcut(keyCode: UInt32(kVK_ANSI_R), modifiers: all),
        ]
    }()

    /// From a key press in a shortcut box; nil without ⌘, ⌃ or ⌥ (a plain
    /// letter would be typed everywhere), or for a key it can't name.
    init?(event: NSEvent) {
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        guard !flags.intersection([.command, .control, .option]).isEmpty,
              Self.keyNames[Int(event.keyCode)] != nil
        else { return nil }
        var modifiers: UInt32 = 0
        if flags.contains(.control) { modifiers |= UInt32(controlKey) }
        if flags.contains(.option) { modifiers |= UInt32(optionKey) }
        if flags.contains(.shift) { modifiers |= UInt32(shiftKey) }
        if flags.contains(.command) { modifiers |= UInt32(cmdKey) }
        self.init(keyCode: UInt32(event.keyCode), modifiers: modifiers)
    }

    init(keyCode: UInt32, modifiers: UInt32) {
        self.keyCode = keyCode
        self.modifiers = modifiers
    }

    /// "⌃⌥⌘C", in the order macOS writes them.
    var label: String {
        var s = ""
        if modifiers & UInt32(controlKey) != 0 { s += "⌃" }
        if modifiers & UInt32(optionKey) != 0 { s += "⌥" }
        if modifiers & UInt32(shiftKey) != 0 { s += "⇧" }
        if modifiers & UInt32(cmdKey) != 0 { s += "⌘" }
        return s + (Self.keyNames[Int(keyCode)] ?? "?")
    }

    private static let keyNames: [Int: String] = {
        var names: [Int: String] = [
            kVK_ANSI_A: "A", kVK_ANSI_B: "B", kVK_ANSI_C: "C", kVK_ANSI_D: "D", kVK_ANSI_E: "E", kVK_ANSI_F: "F",
            kVK_ANSI_G: "G", kVK_ANSI_H: "H", kVK_ANSI_I: "I", kVK_ANSI_J: "J", kVK_ANSI_K: "K", kVK_ANSI_L: "L",
            kVK_ANSI_M: "M", kVK_ANSI_N: "N", kVK_ANSI_O: "O", kVK_ANSI_P: "P", kVK_ANSI_Q: "Q", kVK_ANSI_R: "R",
            kVK_ANSI_S: "S", kVK_ANSI_T: "T", kVK_ANSI_U: "U", kVK_ANSI_V: "V", kVK_ANSI_W: "W", kVK_ANSI_X: "X",
            kVK_ANSI_Y: "Y", kVK_ANSI_Z: "Z",
            kVK_ANSI_0: "0", kVK_ANSI_1: "1", kVK_ANSI_2: "2", kVK_ANSI_3: "3", kVK_ANSI_4: "4",
            kVK_ANSI_5: "5", kVK_ANSI_6: "6", kVK_ANSI_7: "7", kVK_ANSI_8: "8", kVK_ANSI_9: "9",
            kVK_ANSI_Minus: "-", kVK_ANSI_Equal: "=", kVK_ANSI_LeftBracket: "[", kVK_ANSI_RightBracket: "]",
            kVK_ANSI_Semicolon: ";", kVK_ANSI_Quote: "'", kVK_ANSI_Comma: ",", kVK_ANSI_Period: ".",
            kVK_ANSI_Slash: "/", kVK_ANSI_Backslash: "\\", kVK_ANSI_Grave: "`",
            kVK_Space: "Space", kVK_Return: "↩", kVK_Tab: "⇥",
            kVK_LeftArrow: "←", kVK_RightArrow: "→", kVK_UpArrow: "↑", kVK_DownArrow: "↓",
        ]
        let fKeys = [kVK_F1, kVK_F2, kVK_F3, kVK_F4, kVK_F5, kVK_F6, kVK_F7, kVK_F8, kVK_F9, kVK_F10, kVK_F11, kVK_F12]
        for (i, key) in fKeys.enumerated() { names[key] = "F\(i + 1)" }
        return names
    }()
}

/// System-wide shortcuts through Carbon's hot keys, which need no permission.
@MainActor
final class HotKeys {
    private var registered: [EventHotKeyRef] = []
    private var handler: EventHandlerRef?
    private let onPress: (ShortcutAction) -> Void

    init(onPress: @escaping (ShortcutAction) -> Void) {
        self.onPress = onPress
        var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        InstallEventHandler(GetApplicationEventTarget(), { _, event, context in
            var id = EventHotKeyID()
            let status = GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID),
                                           nil, MemoryLayout<EventHotKeyID>.size, nil, &id)
            guard status == OSStatus(noErr), let context else { return status }
            let hotKeys = Unmanaged<HotKeys>.fromOpaque(context).takeUnretainedValue()
            let index = Int(id.id)
            // Carbon delivers hot keys on the main thread.
            MainActor.assumeIsolated { hotKeys.pressed(index) }
            return OSStatus(noErr)
        }, 1, &spec, Unmanaged.passUnretained(self).toOpaque(), &handler)
    }

    /// Registers the shortcuts (none while `paused`). Returns what couldn't
    /// be registered because another app uses it, or nil.
    func register(_ shortcuts: [ShortcutAction: Shortcut], paused: Bool) -> String? {
        registered.forEach { UnregisterEventHotKey($0) }
        registered = []
        guard !paused else { return nil }
        var taken: [String] = []
        for (index, action) in ShortcutAction.allCases.enumerated() {
            guard let shortcut = shortcuts[action] else { continue }
            var ref: EventHotKeyRef?
            let id = EventHotKeyID(signature: OSType(0x436F_7079), id: UInt32(index)) // "Copy"
            if RegisterEventHotKey(shortcut.keyCode, shortcut.modifiers, id, GetApplicationEventTarget(), 0, &ref) == OSStatus(noErr), let ref {
                registered.append(ref)
            } else {
                taken.append(shortcut.label)
            }
        }
        guard !taken.isEmpty else { return nil }
        return "\(taken.joined(separator: " and ")) \(taken.count == 1 ? "is" : "are") used by another app. Choose other keys."
    }

    private func pressed(_ index: Int) {
        guard ShortcutAction.allCases.indices.contains(index) else { return }
        onPress(ShortcutAction.allCases[index])
    }
}

/// Copy and paste in the app in front, for Send selection and Receive and
/// paste: macOS allows this once the person turns Cross Copy Paste on in
/// Privacy & Security. The page's name depends on the macOS: Accessibility
/// up to macOS 26, Device Control and Data Access in macOS 27, and System &
/// App Protection Override from 27.3; the settings link opens whichever it is.
enum Keystrokes {
    static var allowed: Bool { AXIsProcessTrusted() }

    /// Whether macOS shows a prompt when an app asks. From 27.3 it doesn't, nor
    /// puts the app on the page's list: the person adds it there with +.
    static var macOSAsks: Bool {
        if #available(macOS 27.3, *) { return false }
        return true
    }

    /// Whether macOS's own prompt has come up. It puts the app on the page's
    /// list, and macOS shows it once, so after that the button opens the page.
    private static let askedKey = "askedToPressKeys"

    /// Shows macOS's own prompt, which puts the app on the list and offers to
    /// open System Settings. Where there's none, opens the page, once: a
    /// shortcut shouldn't bring System Settings up each time it's pressed.
    static func askToAllow() {
        let asked = UserDefaults.standard.bool(forKey: askedKey)
        UserDefaults.standard.set(true, forKey: askedKey)
        guard macOSAsks else {
            if !asked { openPage() }
            return
        }
        _ = AXIsProcessTrustedWithOptions(["AXTrustedCheckOptionPrompt": true] as CFDictionary)
    }

    /// The first time, macOS's own prompt, with its Open System Settings;
    /// after that, the page itself. Never both: the prompt would come up over
    /// the page it offers to open. Where there's no prompt, always the page.
    static func openSettings() {
        guard !macOSAsks || UserDefaults.standard.bool(forKey: askedKey) else {
            askToAllow()
            return
        }
        openPage()
    }

    private static func openPage() {
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility") {
            NSWorkspace.shared.open(url)
        }
    }

    /// Presses ⌘ and `key` once the shortcut's own keys are let go, so the app
    /// in front sees ⌘C, not ⌃⌥⌘C.
    static func pressCommand(_ key: CGKeyCode) async {
        let held: CGEventFlags = [.maskCommand, .maskAlternate, .maskControl, .maskShift]
        for _ in 0 ..< 50 where !CGEventSource.flagsState(.combinedSessionState).intersection(held).isEmpty {
            try? await Task.sleep(for: .milliseconds(20))
        }
        let source = CGEventSource(stateID: .combinedSessionState)
        for down in [true, false] {
            let event = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: down)
            event?.flags = .maskCommand
            event?.post(tap: .cghidEventTap)
        }
    }
}

/// Notifications under the app's name, hidden again after the time chosen in
/// Settings, so clips' notifications don't pile up.
@MainActor
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    static let shared = Notifier()

    /// What the update notification's Update button does (with its version,
    /// for a click that starts the app), and a click on it.
    var update: ((String) -> Void)?
    var showPanel: (() -> Void)?
    nonisolated private static let updateKind = "update"

    func setUp() {
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        center.requestAuthorization(options: [.alert]) { _, _ in }
        let update = UNNotificationAction(identifier: Self.updateKind, title: "Update", options: [])
        center.setNotificationCategories([UNNotificationCategory(identifier: Self.updateKind, actions: [update], intentIdentifiers: [], options: [])])
    }

    /// A new version is out (Updater): once per version, and it stays in
    /// Notification Center until it's used.
    func showUpdate(_ version: String) {
        let content = UNMutableNotificationContent()
        content.title = "Cross Copy Paste \(version) is available"
        content.body = "Update now: it restarts in a few seconds and keeps your settings."
        content.categoryIdentifier = Self.updateKind
        content.userInfo = [Self.versionKey: version]
        UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "update-\(version)", content: content, trigger: nil))
    }

    nonisolated private static let versionKey = "version"

    /// Takes the update notification away: once an update starts, and when
    /// the app starts (a copy that was updated, or restarted, no longer has
    /// what it was about; the panel still offers it).
    func clearUpdates() {
        let center = UNUserNotificationCenter.current()
        center.getDeliveredNotifications { delivered in
            let ids = delivered.map(\.request.identifier).filter { $0.hasPrefix("update-") }
            if !ids.isEmpty { center.removeDeliveredNotifications(withIdentifiers: ids) }
        }
    }

    /// Update starts the update; a click on the notification opens the panel,
    /// where it's offered too.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                            withCompletionHandler completionHandler: @escaping () -> Void) {
        let kind = response.notification.request.content.categoryIdentifier
        let action = response.actionIdentifier
        let version = response.notification.request.content.userInfo[Self.versionKey] as? String
        completionHandler()
        guard kind == Self.updateKind else { return }
        Task { @MainActor in
            if action == Self.updateKind, let version {
                Notifier.shared.update?(version)
            } else if action == UNNotificationDefaultActionIdentifier {
                Notifier.shared.showPanel?()
            }
        }
    }

    func show(title: String, body: String, hideAfter seconds: Int) {
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        let id = UUID().uuidString
        let center = UNUserNotificationCenter.current()
        center.add(UNNotificationRequest(identifier: id, content: content, trigger: nil))
        Task {
            try? await Task.sleep(for: .seconds(seconds))
            center.removeDeliveredNotifications(withIdentifiers: [id])
        }
    }

    /// Show them even while the panel or a window is open.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                            withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .list])
    }
}
