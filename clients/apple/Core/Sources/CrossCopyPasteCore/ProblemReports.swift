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

    /// How many requests in a row must have failed to report it: one alone
    /// is a blip (and a dropped connection is tried again at once anyway).
    public static let outageTries = 2

    /// A request reached the server, or couldn't. True when a spell without
    /// it just ended that was an outage (`outageTries` failed requests or
    /// more): then report `.offline`.
    public func reached(_ ok: Bool, now: Date = Date()) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        let first = defaults.double(forKey: "reports.offline.first")
        let at = now.timeIntervalSince1970
        if !ok {
            if first == 0 {
                defaults.set(at, forKey: "reports.offline.first")
                defaults.set(1, forKey: "reports.offline.count")
            } else {
                defaults.set(defaults.integer(forKey: "reports.offline.count") + 1, forKey: "reports.offline.count")
            }
            defaults.set(at, forKey: "reports.offline.last")
            return false
        }
        guard first > 0 else { return false }
        let count = defaults.integer(forKey: "reports.offline.count")
        for key in ["reports.offline.first", "reports.offline.last", "reports.offline.count", "reports.offline"] {
            defaults.removeObject(forKey: key)
        }
        return count >= Self.outageTries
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
