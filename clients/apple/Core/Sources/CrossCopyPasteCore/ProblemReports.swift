import Foundation

/// Problem reports: when something goes wrong here, the server hears what kind
/// of problem it was (never what was copied), unless the account turned them
/// off on its Account page. At most one of each kind every 10 minutes. A
/// spell without the server is reported once it can be reached again.
public final class ProblemReports: @unchecked Sendable {
    public enum Kind: String, Sendable {
        case decryptFailed = "decrypt-failed"
        case offline
        case clipboardFailed = "clipboard-failed"
    }

    /// The apps' own.
    public static let shared = ProblemReports()

    private let defaults: UserDefaults
    private let lock = NSLock()

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    /// The account's choice, from its latest device info.
    public func allowed(_ on: Bool) {
        defaults.set(!on, forKey: "reports.off")
    }

    /// Whether to report a kind of problem now. If so, it counts as reported.
    public func due(_ kind: Kind, now: Date = Date()) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if defaults.bool(forKey: "reports.off") { return false }
        let key = "reports.last.\(kind.rawValue)"
        let last = defaults.double(forKey: key)
        if last > 0, now.timeIntervalSince1970 - last < 10 * 60 { return false }
        defaults.set(now.timeIntervalSince1970, forKey: key)
        return true
    }

    /// A request reached the server, or couldn't. True when a spell without
    /// it just ended: then report `.offline`.
    public func reached(_ ok: Bool) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        let wasOffline = defaults.bool(forKey: "reports.offline")
        if ok != wasOffline { return false }
        defaults.set(!ok, forKey: "reports.offline")
        return ok
    }

    /// Sends a report with `client`, if one is due. Never fails.
    public func report(_ kind: Kind, with client: Client) async {
        guard due(kind) else { return }
        try? await client.report(kind.rawValue, system: Self.system)
    }

    /// This system, as reports name it: "iOS 26.1", "macOS 26.1".
    public static var system: String {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        #if os(iOS)
        let name = "iOS"
        #elseif os(macOS)
        let name = "macOS"
        #else
        let name = "Linux"
        #endif
        return "\(name) \(v.majorVersion).\(v.minorVersion)"
    }
}
