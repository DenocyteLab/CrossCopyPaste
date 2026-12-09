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
    /// The largest clip the server takes, in bytes, as it last said.
    var clipBytes: Int64? = nil
    /// Whether the account's apps send problem reports, as the server last
    /// said: kept here, where the share sheet reads it too.
    var reports: Bool? = nil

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
    /// For passkeys that can't unlock by themselves: a key only this device
    /// has, which the Cloud keeps the content key wrapped with, and what this
    /// device calls itself to the Cloud, for each passkey by its ID. Kept when
    /// signing out, so the passkey alone signs in and unlocks again.
    var passkeyKey: Data?
    var passkeyDevices: [String: String]?
    /// What this app claims setup codes with (docs/protocol.md, Devices): 32
    /// random bytes made once, so claiming again after a lost answer, even
    /// after the app was closed, sends the same value, and nobody who copied
    /// the code can. Kept when signing out, like the passkey's key.
    var claimKey: Data?
    /// A passkey signed this device in, but couldn't unlock its clips: "Unlock
    /// Your Clips" asks for the password. Kept, so that if the app was closed
    /// meanwhile, it asks again, to unlock or to sign out (which frees the
    /// place the sign-in took).
    var passkeyUnlock: PasskeyUnlock?
    /// Connected with a setup code, but not saved: whose account it is was
    /// yet to be confirmed. If the app was closed meanwhile, it gives that
    /// place up when it starts (`Joining.leaveUnconfirmed`).
    var unconfirmed: DeviceSetup?

    /// What the plans give: as the server last said, or until it has, as when
    /// this version was made, so that the welcome is whole from the start.
    var plans: CloudPlans { cloudPlans ?? .usual }
}

/// The Keychain refused: this device's setup couldn't be saved (or read, to
/// save over it), so nothing was changed.
struct NotSaved: LocalizedError {
    var errorDescription: String? { "This \(ThisDevice.name)'s setup couldn't be saved. Nothing was changed. Try again." }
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

    /// What's saved: an empty state when nothing is yet (or what's there is
    /// another version's). Throws when the Keychain can't be read (on the Mac,
    /// a prompt that was denied), so that nothing is saved over it.
    static func read() throws -> AppState {
        var q = query()
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        if status == errSecItemNotFound { return AppState() }
        guard status == errSecSuccess, let data = result as? Data else { throw NotSaved() }
        return (try? JSONDecoder().decode(AppState.self, from: data)) ?? AppState()
    }

    /// For showing: an empty state if it can't be read.
    static func load() -> AppState {
        (try? read()) ?? AppState()
    }

    /// Throws when the Keychain refused, so that nothing carries on as if it
    /// had been saved.
    static func save(_ state: AppState) throws {
        let data = try JSONEncoder().encode(state)
        var attributes: [String: Any] = [kSecValueData as String: data]
        #if os(iOS)
        // Readable after the first unlock, also while the phone is locked,
        // when Shortcuts actions may run; never restored to another device.
        attributes[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        #endif
        var status = SecItemUpdate(query() as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            let add = query().merging(attributes) { $1 }
            status = SecItemAdd(add as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw NotSaved() }
    }

    /// Reads what's saved, changes it and saves it: never over what couldn't
    /// be read. Returns what's saved now.
    @discardableResult
    static func update(_ change: (inout AppState) -> Void) throws -> AppState {
        var state = try read()
        change(&state)
        try save(state)
        return state
    }
}
