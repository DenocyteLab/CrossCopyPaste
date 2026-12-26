import Foundation
import ServiceManagement

/// "Open at login": macOS's own login item, where macOS takes it. It ties the
/// item to whoever signed the copy that first asked, and refuses one signed by
/// anyone else ("Operation not permitted"; + in Login Items doesn't help), so
/// going from the notarized app to one that isn't would be stuck. Then a launch
/// agent of the user's opens the app instead, from the next login on.
enum LoginItem {
    private static var label: String { (Bundle.main.bundleIdentifier ?? "com.crosscopypaste") + ".login" }

    /// In the user's own Library, where launchd looks at login.
    private static var agent: URL {
        FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/LaunchAgents/\(label).plist")
    }

    /// In the background, and through `open`, so the app isn't launchd's own
    /// job: quitting and updating it work as ever.
    private static var arguments: [String] { ["/usr/bin/open", "-g", Bundle.main.bundlePath] }

    private static var hasAgent: Bool { FileManager.default.fileExists(atPath: agent.path) }

    /// The agent is there, but was switched off in System Settings.
    static var switchedOff: Bool { hasAgent && SMAppService.statusForLegacyPlist(at: agent) == .requiresApproval }

    static var isOn: Bool {
        if SMAppService.mainApp.status == .enabled { return true }
        // One that opens a copy somewhere else (the app was moved) doesn't count.
        guard let kept = NSDictionary(contentsOf: agent)?["ProgramArguments"] as? [String], kept == arguments else { return false }
        return !switchedOff
    }

    static func turnOn() throws {
        try? SMAppService.mainApp.register()
        if SMAppService.mainApp.status == .enabled {
            // Never both, though a second start would only show the first.
            if hasAgent { try? FileManager.default.removeItem(at: agent) }
            return
        }
        let job: [String: Any] = [
            "Label": label,
            "ProgramArguments": arguments,
            "RunAtLoad": true,
            "LimitLoadToSessionType": "Aqua",
        ]
        let data = try PropertyListSerialization.data(fromPropertyList: job, format: .xml, options: 0)
        // A new Mac account may not have the folder yet.
        try FileManager.default.createDirectory(at: agent.deletingLastPathComponent(), withIntermediateDirectories: true)
        try data.write(to: agent, options: .atomic)
    }

    static func turnOff() throws {
        if hasAgent { try FileManager.default.removeItem(at: agent) }
        if SMAppService.mainApp.status == .enabled { try SMAppService.mainApp.unregister() }
    }
}
