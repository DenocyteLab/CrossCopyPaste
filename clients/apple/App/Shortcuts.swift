import AppIntents

/// Ready-made shortcuts: they show up in Shortcuts, Spotlight and Siri as soon
/// as the app is installed, with no setting up.
struct AppShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(
            intent: ReceiveClipIntent(),
            phrases: ["Receive a clip with \(.applicationName)", "Paste from my devices with \(.applicationName)"],
            shortTitle: "Receive Clip",
            systemImageName: "arrow.down.doc"
        )
        AppShortcut(
            intent: SendClipboardIntent(),
            phrases: ["Send my clipboard with \(.applicationName)", "Copy to my devices with \(.applicationName)"],
            shortTitle: "Send Clipboard",
            systemImageName: "arrow.up.doc"
        )
    }

    static let shortcutTileColor: ShortcutTileColor = .orange
}
