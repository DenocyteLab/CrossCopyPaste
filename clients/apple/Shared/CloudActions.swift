import CrossCopyPasteCore
import Foundation
#if canImport(UIKit)
import UIKit
#endif

/// Cross Copy Paste Cloud for the iPhone and Mac apps: signing in, creating
/// an account, signing out, and the Account page. The keys are made on
/// this device (CrossCopyPasteCore's CloudAPI); only the device's own token and the
/// content key are kept, in the Keychain, as for a setup code.
enum CloudActions {
    static var api: CloudAPI { CloudAPI(app: ClipActions.appLabel) }

    /// This device's name in the account's device list.
    @MainActor
    static var deviceName: String {
        #if canImport(UIKit)
        // Since iOS 16 apps get only "iPhone" (its model, not the name you
        // gave it): then Apple's name for the model, like "iPhone 17 Pro".
        var name = UIDevice.current.name
        if name == UIDevice.current.model, let model = DeviceModels.thisDevice { name = model }
        #else
        let name = Host.current().localizedName ?? ""
        #endif
        // A Mac's own name can be long: the server would cut it anyway.
        return name.isEmpty ? ThisDevice.name : DeviceName.cut(name)
    }

    /// Signs this device in as one of the account's devices, and saves it.
    @MainActor
    static func signIn(email: String, password: String) async throws -> AppState {
        let session = try await api.signIn(email: email, password: password, deviceName: deviceName)
        return try await save(session, email: email)
    }

    /// How signing in with a passkey ended.
    enum PasskeyOutcome {
        case signedIn(AppState)
        /// The passkey can't unlock the clips: the password, once (`unlock`).
        case unlock(PasskeyUnlock)
    }

    /// Signs this device in with one of the site's passkeys. With PRF, or the
    /// key this device kept for that passkey, it's unlocked too. Otherwise
    /// what's waiting for the password is kept (`AppState.passkeyUnlock`).
    @MainActor
    static func signInWithPasskey() async throws -> PasskeyOutcome {
        let answer = try await PasskeyRequest.ask(try await api.passkeyOptions())
        let kept = Store.load()
        let key = kept.passkeyKey
        let result = try await api.passkeySignIn(answer, deviceName: deviceName, browser: kept.passkeyDevices?[answer.credentialId]) { wrapped in
            guard let key else { throw AppError.notSetUp }
            return try CloudKeys.unwrap(wrapped, with: key)
        }
        switch result {
        case .done(let session, let email):
            return .signedIn(try await save(session, email: email))
        case .unlock(let pending):
            // In place of one still waiting, if any: that one gives its place up.
            var earlier: PasskeyUnlock?
            let saved = try? Store.update {
                earlier = $0.passkeyUnlock
                $0.passkeyUnlock = pending
            }
            if saved != nil, let earlier, earlier.token != pending.token { signOut(token: earlier.token) }
            return .unlock(pending)
        }
    }

    /// The password, once, for a passkey that can't unlock by itself. Then the
    /// Cloud keeps the content key wrapped with a key only this device has, so
    /// the passkey alone is enough here next time.
    @MainActor
    static func unlock(_ pending: PasskeyUnlock, password: String) async throws -> AppState {
        let session = try await api.unlock(pending, password: password)
        // Not saved: the sign-in stays, to unlock again or to sign out.
        _ = try await save(session, email: pending.email, release: false)
        await rememberPasskey(pending.credentialId, contentKey: session.contentKey)
        return Store.load()
    }

    /// Back to signing in without unlocking: the passkey's sign-in made this
    /// device one of the account's, so this frees its place again.
    static func leaveUnlock(_ pending: PasskeyUnlock) {
        _ = try? Store.update { if $0.passkeyUnlock?.token == pending.token { $0.passkeyUnlock = nil } }
        signOut(token: pending.token)
    }

    /// At start: a passkey's sign-in that was waiting for the password when
    /// the app was closed, on a device that's set up (it was signing in from
    /// its own server's setup), gives its place up. Without a setup, the
    /// sign-in asks again instead. True if there was one.
    @discardableResult
    static func leaveUnlockIfSetUp() -> Bool {
        let s = Store.load()
        guard s.setup != nil, let pending = s.passkeyUnlock else { return false }
        leaveUnlock(pending)
        return true
    }

    /// Best effort: without it, the password is asked again next time.
    private static func rememberPasskey(_ credentialId: String, contentKey: Data) async {
        guard let kept = try? Store.read() else { return }
        let key = kept.passkeyKey ?? CloudKeys.newContentKey()
        let me = Base64URL.encode(CloudKeys.newContentKey().prefix(16))
        do {
            let wrapped = try CloudKeys.wrap(contentKey, with: key)
            try await ClipActions.client(kept).rememberPasskey(credentialId: credentialId, browser: me, wrapped: wrapped)
        } catch {
            return
        }
        // Read again, as it is now; never over what couldn't be read.
        _ = try? Store.update {
            $0.passkeyKey = key
            $0.passkeyDevices = ($0.passkeyDevices ?? [:]).merging([credentialId: me]) { $1 }
        }
    }

    /// Step 1 of creating an account: a code is emailed. Returns the attempt
    /// that finishing sends. A new code sends the one there is (`attempt`),
    /// so the earlier codes still work; keep what's returned.
    static func startSignUp(email: String, attempt: String? = nil) async throws -> String {
        try await api.startSignUp(email: email, attempt: attempt)
    }

    /// Step 3: creates the account (its keys made here), with this device as its first.
    @MainActor
    static func finishSignUp(email: String, attempt: String, code: String, password: String) async throws -> AppState {
        let session = try await api.finishSignUp(email: email, attempt: attempt, code: code, password: password, deviceName: deviceName)
        return try await save(session, email: email)
    }

    /// Removes this device from the account (freeing its place) and forgets
    /// it. When the Cloud can't be reached, or the app is too old for it, it's
    /// forgotten here all the same: `freed` is false, as its place stays taken
    /// until it's removed on the web.
    static func signOut(_ state: AppState) async throws -> (state: AppState, freed: Bool) {
        var freed = true
        do {
            try await ClipActions.client(state).signOut()
        } catch AppError.revoked {
            // Removed already: forgetting it is all that's left.
        } catch AppError.unreachable, AppError.tooOld {
            freed = false
        }
        return (forget(), freed)
    }

    // MARK: - The Account page

    /// How someone confirms it's them, for a change: the password, or one of
    /// the account's passkeys (Apple's sheet).
    enum Confirmation {
        case password(String)
        case passkey
    }

    /// A fresh proof, the password's or a passkey's. Closing the passkey's
    /// sheet throws `PasskeyCancelled`.
    @MainActor
    static func proof(_ state: AppState, _ how: Confirmation, for purpose: ProofPurpose) async throws -> Proof {
        switch how {
        case .password(let password):
            return try await api.proof(email: try email(state), password: password, for: purpose)
        case .passkey:
            let options = try await ClipActions.client(state).passkeyConfirmOptions(for: purpose)
            return .passkey(try await PasskeyRequest.ask(options))
        }
    }

    /// The password's sign-in key, kept while a change is made: it signs a
    /// fresh challenge when the change is sent (`proof(_:keys:for:)`).
    static func signingKeys(_ state: AppState, password: String) async throws -> CloudKeys.Keys {
        try await api.signingKeys(email: try email(state), password: password)
    }

    static func proof(_ state: AppState, keys: CloudKeys.Keys, for purpose: ProofPurpose) async throws -> Proof {
        try await api.proof(email: try email(state), keys: keys, for: purpose)
    }

    /// The account's address, as last heard (the Account page asks again as it opens).
    private static func email(_ state: AppState) throws -> String {
        guard let email = state.setup?.account?.email, !email.isEmpty else { throw AppError.notSetUp }
        return email
    }

    static func passkeys(_ state: AppState) async throws -> PasskeyList {
        try await ClipActions.client(state).passkeys()
    }

    /// The new password's keys are made here; the content key stays, and so
    /// does every device. The Cloud forgets the keys it kept for passkeys
    /// that can't unlock by themselves, so this device forgets its own too:
    /// the next sign-in with such a passkey asks for the password once.
    static func changePassword(_ state: AppState, to password: String, proof: Proof) async throws {
        try await ClipActions.client(state).changePassword(to: password, proof: proof)
        _ = try? Store.update {
            $0.passkeyKey = nil
            $0.passkeyDevices = nil
        }
    }

    static func changeEmail(_ state: AppState, to email: String, proof: Proof) async throws -> EmailChange {
        try await ClipActions.client(state).changeEmail(to: email, proof: proof)
    }

    static func sendEmailChangeAgain(_ state: AppState) async throws -> EmailChange {
        try await ClipActions.client(state).sendEmailChangeAgain()
    }

    static func cancelEmailChange(_ state: AppState) async throws {
        try await ClipActions.client(state).cancelEmailChange()
    }

    /// Adds a passkey, after the proof: Apple's sheet makes it, with PRF if
    /// it can, so that it unlocks the clips by itself.
    @MainActor
    static func addPasskey(_ state: AppState, proof: Proof) async throws {
        let client = try ClipActions.client(state)
        let options = try await client.passkeyCreationOptions(proof: proof)
        try await client.addPasskey(try await PasskeyRequest.create(options))
    }

    /// Removes a passkey, and what this device kept for it.
    static func removePasskey(_ state: AppState, _ passkey: Passkey) async throws {
        try await ClipActions.client(state).removePasskey(id: passkey.id)
        _ = try? Store.update {
            $0.passkeyDevices?[passkey.credentialId] = nil
            if $0.passkeyDevices?.isEmpty == true {
                $0.passkeyDevices = nil
                $0.passkeyKey = nil
            }
        }
    }

    /// Deletes the account, after a fresh proof.
    static func deleteAccount(_ state: AppState, proof: Proof) async throws -> AppState {
        try await ClipActions.client(state).deleteAccount(proof)
        return forget(deleted: true)
    }

    /// What the plans give, kept for the welcome; nil when the Cloud can't be reached.
    static func loadPlans() async -> AppState? {
        guard let plans = await api.plans() else { return nil }
        return try? Store.update { $0.cloudPlans = CloudPlans(free: plans.free, premium: plans.premium) }
    }

    /// A page of crosscopypaste.com: "/account", "/app", "/reset".
    static func page(_ path: String) -> URL {
        URL(string: CloudAPI.url.absoluteString + path)!
    }

    /// The setup for a new session, then what the account is (best effort:
    /// the app asks again when it checks the connection). Throws if it can't
    /// be saved: then the earlier setup stays, and unless `release` is false
    /// (a passkey's sign-in, which can be unlocked again or left), the new
    /// device signs out again, so it holds no place nobody can use.
    private static func save(_ session: CloudSession, email: String, release: Bool = true) async throws -> AppState {
        let old: AppState
        var s: AppState
        do {
            old = try Store.read()
            s = old
            var setup = DeviceSetup(url: CloudAPI.url, token: session.token, key: session.contentKey, name: session.name, via: "web")
            setup.account = AccountInfo(email: email, plan: "", limits: Limits(clipBytes: 0, devices: 0), deviceCount: 0, premium: nil)
            s.setup = setup
            s.lastClip = nil
            s.unconfirmed = nil
            s.passkeyUnlock = nil
            try Store.save(s)
        } catch {
            if release { signOut(token: session.token) }
            throw error
        }
        leave(old, for: s)
        if let me = try? await ClipActions.client(s).device() {
            ProblemReports.shared.allowed(me.reports)
            // Onto this setup only, if it's still the one saved.
            let now = try? Store.update {
                guard $0.setup?.token == session.token else { return }
                if let account = me.account { $0.setup?.account = account }
                if !me.name.isEmpty { $0.setup?.name = me.name }
                $0.setup?.clipBytes = me.clipBytes
                $0.setup?.reports = me.reports
            }
            if let now { s = now }
        }
        return s
    }

    /// Gives up, best effort, the places this device held before `now`: where
    /// it was set up (its owner sees it, and can remove it), a passkey's
    /// sign-in that was never unlocked, and a setup code's that was never
    /// confirmed, unless one of them is what's saved now.
    static func leave(_ old: AppState, for now: AppState) {
        var places = [old.setup, old.unconfirmed].compactMap { $0 }
        if let pending = old.passkeyUnlock {
            places.append(DeviceSetup(url: CloudAPI.url, token: pending.token, key: Data(), name: ""))
        }
        for place in places where place.token != now.setup?.token {
            let client = Client(server: place.url, token: place.token, app: ClipActions.appLabel, trusting: place.ca)
            Task { try? await client.signOut() }
        }
    }

    /// Signs a device of the Cloud's out, by its token, best effort.
    private static func signOut(token: String) {
        let client = Client(server: CloudAPI.url, token: token, app: ClipActions.appLabel)
        Task { try? await client.signOut() }
    }

    /// Forgets this device's setup. `deleted`: the account is gone, and with
    /// it its passkeys, so the key this device kept for them goes too.
    static func forget(deleted: Bool = false) -> AppState {
        let forgotten = try? Store.update {
            $0.setup = nil
            $0.lastClip = nil
            if deleted {
                $0.passkeyKey = nil
                $0.passkeyDevices = nil
            }
        }
        return forgotten ?? Store.load()
    }
}
