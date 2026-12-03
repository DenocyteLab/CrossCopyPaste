import CrossCopyPasteCore
import Foundation
import Security

/// This iPhone's setup, as saved in the Keychain.
struct DeviceSetup: Codable, Equatable {
    var url: URL
    var token: String
    var key: Data
    var name: String
    /// How it reaches the server, as the server last said: "local" or "web".
    var via: String?
    /// The server's own CA certificate (DER), trusted after checking its
    /// fingerprint (set up at the server's home address).
    var ca: Data?
    /// On Cross Copy Paste Cloud: the account, as the server last said.
    var account: AccountInfo? = nil

    var host: String { Client.host(of: url) }

    /// Signed in to Cross Copy Paste Cloud, not set up with your own server.
    var isCloud: Bool { url == CloudAPI.url }
}

/// What the Cloud's plans give, as it last said: for the welcome.
struct CloudPlans: Codable, Equatable {
    var free: Limits
    var premium: Limits

    static let usual = CloudPlans(free: Limits(clipBytes: 16 << 10, devices: 3), premium: Limits(clipBytes: 1 << 20, devices: 24))
}

/// The last clip this iPhone sent (`sent`) or received, and when it was sent.
struct LastClip: Codable, Equatable {
    var sent: Bool
    var from: String?
    var fromApp: String?
    var chars: Int
    var at: Date
}

/// Everything the app and its extensions share. It's small, so it lives in
/// one Keychain item: the device token and content key never touch a plain
/// file, and the Control Center buttons and share sheet can read it too
/// (through the Keychain group they share).
struct AppState: Codable, Equatable {
    var setup: DeviceSetup?
    var lastClip: LastClip?
    /// Received clips are marked local-only, so they don't sync to your other
    /// Apple devices through Universal Clipboard.
    var keepLocal: Bool = true
    var cloudPlans: CloudPlans?

    /// What the plans give: as the server last said, or until it has, as when
    /// this version was made, so that the welcome is whole from the start.
    var plans: CloudPlans { cloudPlans ?? .usual }

    init() {}

    // Missing keys (from an older version) take their defaults instead of
    // failing the whole decode, which would lose the setup.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        setup = try c.decodeIfPresent(DeviceSetup.self, forKey: .setup)
        lastClip = try c.decodeIfPresent(LastClip.self, forKey: .lastClip)
        keepLocal = try c.decodeIfPresent(Bool.self, forKey: .keepLocal) ?? true
        cloudPlans = try? c.decodeIfPresent(CloudPlans.self, forKey: .cloudPlans)
    }
}

enum Store {
    private static let service = "CrossCopyPaste"
    private static let account = "state"

    // No access group is named: the default is the first in the target's
    // keychain-access-groups entitlement, which the app and its extensions share.
    private static func query() -> [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
    }

    static func load() -> AppState {
        var q = query()
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &result) == errSecSuccess,
              let data = result as? Data,
              let state = try? JSONDecoder().decode(AppState.self, from: data)
        else { return AppState() }
        return state
    }

    static func save(_ state: AppState) {
        guard let data = try? JSONEncoder().encode(state) else { return }
        var attributes: [String: Any] = [kSecValueData as String: data]
        #if os(iOS)
        // Readable by the Control Center buttons while the phone is locked
        // (after the first unlock), never restored to another device.
        attributes[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        #endif
        let status = SecItemUpdate(query() as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            let add = query().merging(attributes) { $1 }
            SecItemAdd(add as CFDictionary, nil)
        }
    }
}
