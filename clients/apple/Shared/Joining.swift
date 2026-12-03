import CrossCopyPasteCore
import Foundation

/// Connected with a setup code, but not saved yet. A code can be somebody
/// else's, who could then read what this device sends, so whose account it is
/// gets confirmed first.
struct Joining: Equatable, Sendable {
    let code: SetupCode
    let device: DeviceInfo
    let token: String
    let ca: Data?

    /// Swaps the setup code's token for this device's own and connects once
    /// with it (which finishes its setup on the server, and kills the code).
    static func connect(_ code: SetupCode, trusting chosen: Data? = nil) async throws -> Joining {
        let (device, token, ca) = try await Client.setUp(code, app: ClipActions.appLabel, trusting: chosen)
        return Joining(code: code, device: device, token: token, ca: ca)
    }

    var isCloud: Bool { code.url == CloudAPI.url }

    /// The account's address. Only the Cloud names one: another server could claim any.
    var account: String {
        guard isCloud, let email = device.account?.email, !email.isEmpty else { return "Your own server" }
        return email
    }

    /// What this device leaves by joining; nil if it isn't set up.
    static func leaves(_ setup: DeviceSetup?) -> String? {
        guard let setup else { return nil }
        guard setup.isCloud, let email = setup.account?.email, !email.isEmpty else { return setup.host }
        return email
    }

    /// Whether `setup` is this very account (or server) already.
    func staysWhere(_ setup: DeviceSetup?) -> Bool {
        guard let setup, setup.url == code.url else { return false }
        return !isCloud || setup.account?.email == device.account?.email
    }

    /// Saves it, in place of any earlier setup.
    func save() -> AppState {
        var s = Store.load()
        s.setup = DeviceSetup(url: code.url, token: token, key: code.key, name: device.name.isEmpty ? code.name : device.name, via: device.via, ca: ca)
        s.setup?.account = device.account
        s.lastClip = nil
        Store.save(s)
        return s
    }

    /// Not joining after all: this device's place on the account is free again.
    func release() {
        Task {
            try? await Client(server: code.url, token: token, key: code.key, app: ClipActions.appLabel, trusting: ca).signOut()
        }
    }
}
