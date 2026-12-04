import CrossCopyPasteCore
import Foundation
#if canImport(UIKit)
import UIKit
#endif

/// Cross Copy Paste Cloud for the iPhone and Mac apps: signing in, creating
/// an account, signing out and deleting the account. The keys are made on
/// this device (CrossCopyPasteCore's CloudAPI); only the device's own token and the
/// content key are kept, in the Keychain, as for a setup code.
enum CloudActions {
    static var api: CloudAPI { CloudAPI(app: ClipActions.appLabel) }

    /// This device's name in the account's device list.
    @MainActor
    static var deviceName: String {
        #if canImport(UIKit)
        let name = UIDevice.current.name
        #else
        let name = Host.current().localizedName ?? ""
        #endif
        return name.isEmpty ? ThisDevice.name : name
    }

    /// Signs this device in as one of the account's devices, and saves it.
    @MainActor
    static func signIn(email: String, password: String) async throws -> AppState {
        let session = try await api.signIn(email: email, password: password, deviceName: deviceName)
        return await save(session, email: email)
    }

    /// Step 1 of creating an account: a code is emailed.
    static func startSignUp(email: String) async throws {
        try await api.startSignUp(email: email)
    }

    /// Step 3: creates the account (its keys made here), with this device as its first.
    @MainActor
    static func finishSignUp(email: String, code: String, password: String) async throws -> AppState {
        let session = try await api.finishSignUp(email: email, code: code, password: password, deviceName: deviceName)
        return await save(session, email: email)
    }

    /// Removes this device from the account (freeing its place) and forgets it.
    static func signOut(_ state: AppState) async throws -> AppState {
        do {
            try await ClipActions.client(state).signOut()
        } catch AppError.revoked {
            // Removed already: forgetting it is all that's left.
        }
        return forget()
    }

    /// Deletes the account, after a fresh signature from the password.
    static func deleteAccount(_ state: AppState, password: String) async throws -> AppState {
        guard let email = state.setup?.account?.email else { throw AppError.notSetUp }
        let signed = try await api.signedToDelete(email: email, password: password)
        try await ClipActions.client(state).deleteAccount(signed)
        return forget()
    }

    /// What the plans give, kept for the welcome; nil when the Cloud can't be reached.
    static func loadPlans() async -> AppState? {
        guard let plans = await api.plans() else { return nil }
        var s = Store.load()
        s.cloudPlans = CloudPlans(free: plans.free, premium: plans.premium)
        Store.save(s)
        return s
    }

    /// A page of crosscopypaste.com: "/account", "/app", "/reset".
    static func page(_ path: String) -> URL {
        URL(string: CloudAPI.url.absoluteString + path)!
    }

    /// The setup for a new session, then what the account is (best effort:
    /// the app asks again when it checks the connection).
    private static func save(_ session: CloudSession, email: String) async -> AppState {
        var s = Store.load()
        let old = s
        var setup = DeviceSetup(url: CloudAPI.url, token: session.token, key: session.contentKey, name: session.name, via: "web")
        setup.account = AccountInfo(email: email, plan: "", limits: Limits(clipBytes: 0, devices: 0), deviceCount: 0, premium: nil)
        s.setup = setup
        s.lastClip = nil
        Store.save(s)
        leave(old)
        if let me = try? await ClipActions.client(s).device() {
            ProblemReports.shared.allowed(me.reports)
            if let account = me.account { s.setup?.account = account }
            if !me.name.isEmpty { s.setup?.name = me.name }
            Store.save(s)
        }
        return s
    }

    /// Gives up this device's place where it was set up before, best effort: its
    /// owner sees it, and can remove it.
    static func leave(_ old: AppState) {
        guard let client = try? ClipActions.client(old) else { return }
        Task { try? await client.signOut() }
    }

    private static func forget() -> AppState {
        var s = Store.load()
        s.setup = nil
        s.lastClip = nil
        Store.save(s)
        return s
    }
}
