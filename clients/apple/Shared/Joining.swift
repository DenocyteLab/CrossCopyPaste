import CrossCopyPasteCore
import Foundation

/// Connected with a setup code, but not saved yet. A code can be somebody
/// else's, who could then read what this device sends, so whose account it is
/// gets confirmed first.
struct Joining: Equatable, Sendable {
    let code: SetupCode
    let device: DeviceInfo
    let token: String
    let key: Data
    let ca: Data?

    /// Swaps the setup code's token for this device's own and the content key,
    /// and connects once with it (which finishes its setup on the server, and
    /// kills the code). Kept as unconfirmed until it's saved or released.
    static func connect(_ code: SetupCode) async throws -> Joining {
        let (device, token, key, ca) = try await Client.setUp(code, app: ClipActions.appLabel, claimKey: claimKey())
        _ = try? Store.update { $0.unconfirmed = DeviceSetup(url: code.url, token: token, key: Data(), name: "", via: nil, ca: ca) }
        return Joining(code: code, device: device, token: token, key: key, ca: ca)
    }

    /// This app's key for claiming setup codes, made and kept the first time.
    /// If it can't be kept, a new one each time only means that claiming again
    /// after a lost answer needs a new code.
    private static func claimKey() -> Data {
        guard let s = try? Store.read() else { return CloudKeys.newContentKey() }
        if let key = s.claimKey, key.count == 32 { return key }
        let key = CloudKeys.newContentKey() // 32 random bytes, like a content key
        _ = try? Store.update { $0.claimKey = key }
        return key
    }

    var isCloud: Bool { code.isCloud }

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

    /// Whether `setup` is this very account (or server) already, with the
    /// same certificate: a new one at the same address is leaving it.
    func staysWhere(_ setup: DeviceSetup?) -> Bool {
        guard let setup else { return false }
        return code.keeps(url: setup.url, ca: setup.ca, email: setup.account?.email, joinedCA: ca, joinedEmail: device.account?.email)
    }

    /// Whether `setup`'s server is this one, with another certificate: the
    /// question says that, in place of what this device leaves.
    func changesCertificate(of setup: DeviceSetup?) -> Bool {
        guard let setup else { return false }
        return code.changesCertificate(url: setup.url, ca: setup.ca, joinedCA: ca)
    }

    /// Saves it, in place of any earlier setup, which it then leaves. Throws
    /// if it can't be saved: then nothing changed (and it's for the caller
    /// to release it).
    func save() throws -> AppState {
        let old = try Store.read()
        var s = old
        s.setup = DeviceSetup(url: code.url, token: token, key: key, name: device.name.isEmpty ? code.name : device.name, via: device.via, ca: ca)
        s.setup?.account = device.account
        s.setup?.clipBytes = device.clipBytes
        s.setup?.reports = device.reports
        s.lastClip = nil
        s.unconfirmed = nil
        s.passkeyUnlock = nil
        try Store.save(s)
        CloudActions.leave(old, for: s)
        return s
    }

    /// Not joining after all: this device's place on the account is free again.
    func release() {
        _ = try? Store.update { if $0.unconfirmed?.token == token { $0.unconfirmed = nil } }
        let client = Client(server: code.url, token: token, app: ClipActions.appLabel, trusting: ca)
        Task { try? await client.signOut() }
    }

    /// One that was neither saved nor released, because the app was closed
    /// meanwhile: its place on the account is given up now.
    static func leaveUnconfirmed() {
        guard let left = Store.load().unconfirmed else { return }
        _ = try? Store.update { $0.unconfirmed = nil }
        let client = Client(server: left.url, token: left.token, app: ClipActions.appLabel, trusting: left.ca)
        Task { try? await client.signOut() }
    }
}
