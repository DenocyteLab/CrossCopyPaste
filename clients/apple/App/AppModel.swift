import CrossCopyPasteCore
import Observation
import SwiftUI
import UIKit

/// The app's state and what its buttons do.
@MainActor
@Observable
final class AppModel {
    private(set) var state = Store.load()
    /// "Set Up Again" was tapped: show the setup steps although this iPhone is set up.
    var settingUpAgain = false
    /// "Use Your Own Server" was chosen on the welcome: show the setup steps.
    var ownServer = false
    /// "Sign In to Cross Copy Paste Cloud" on a self-hosted Home: the Cloud's
    /// sign-in, over Home. Signing in replaces the setup, and the server is told.
    var signingInToCloud = false
    private(set) var signingOut = false
    /// A setup code waiting to be confirmed (the join sheet).
    var joining: SetupCode?
    /// A browser asking to be unlocked (the unlock sheet).
    var unlocking: PhoneUnlock?
    private(set) var status: Status = .idle
    private(set) var banner: Banner?
    private(set) var busy = false

    enum Status: Equatable {
        case idle
        case checking
        case ready
        case problem(AppError)
    }

    /// A message that slides in at the top and goes away by itself.
    struct Banner: Identifiable, Equatable {
        let id = UUID()
        let title: String
        var detail: String?
        var ok = true
    }

    init() {
        let installed = AppModel.forgetEarlierInstall()
        // Closed while asking whose account a setup code was for.
        Joining.leaveUnconfirmed()
        // Closed while a passkey's sign-in waited for the password, on an
        // iPhone set up with its own server: that sign-in gives its place up.
        let left = CloudActions.leaveUnlockIfSetUp()
        if installed || left { state = Store.load() }
    }

    /// The first start after the app was installed. The Keychain keeps what an
    /// earlier install saved, though deleting the app should have ended it:
    /// the places it held are given up, best effort, and it's forgotten. The
    /// mark that says it's done is in the app's own settings, which go with
    /// the app. True if something was forgotten.
    private static func forgetEarlierInstall() -> Bool {
        let mark = "installed"
        guard !UserDefaults.standard.bool(forKey: mark) else { return false }
        // Not readable now: next time.
        guard let old = try? Store.read() else { return false }
        let empty = AppState()
        if old != empty {
            do { try Store.save(empty) } catch { return false }
            CloudActions.leave(old, for: empty)
        }
        UserDefaults.standard.set(true, forKey: mark)
        return old != empty
    }

    var showsHome: Bool { state.setup != nil && !settingUpAgain }

    /// Signed in to Cross Copy Paste Cloud.
    var isCloud: Bool { state.setup?.isCloud == true }

    // MARK: - Cross Copy Paste Cloud

    /// What the plans give, for the welcome.
    func loadPlans() async {
        if let s = await CloudActions.loadPlans() { state = s }
    }

    /// Signed in, or an account was created: show the home screen.
    func signedIn(_ s: AppState) {
        state = s
        ownServer = false
        settingUpAgain = false
        signingInToCloud = false
        status = .ready
        show(Banner(title: "Signed in", detail: "Try it: copy something on another device, then tap Receive."))
    }

    /// Signs out: this iPhone leaves the account's devices, freeing its place.
    func signOut() async {
        signingOut = true
        defer { signingOut = false }
        do {
            let out = try await CloudActions.signOut(state)
            state = out.state
            status = .idle
            show(Banner(title: "Signed out", detail: out.freed ? "This iPhone's place on your plan is free." : "Its place on your plan stays taken until you remove it at crosscopypaste.com."))
        } catch {
            showError(error)
        }
    }

    /// Deletes the account, after the password or a passkey.
    func deleteAccount(_ how: CloudActions.Confirmation) async {
        do {
            let proof = try await CloudActions.proof(state, how, for: .deleteAccount)
            state = try await CloudActions.deleteAccount(state, proof: proof)
            status = .idle
            show(Banner(title: "Your account was deleted"))
        } catch is PasskeyCancelled {
            // Closed: nothing to say.
        } catch {
            show(Banner(title: "Your account wasn't deleted", detail: (error as? AppError)?.title ?? error.localizedDescription, ok: false))
        }
    }

    /// Signed out elsewhere: forget this iPhone's setup and sign in again.
    func signInAgain() {
        state = CloudActions.forget()
        status = .idle
    }

    func reload() {
        state = Store.load()
    }

    /// "Self-Hosting? Use Your Own Server": the setup code steps. From the
    /// Cloud's sign-in over a self-hosted Home, that's setting up again.
    func useOwnServer() {
        if signingInToCloud {
            signingInToCloud = false
            settingUpAgain = true
        } else {
            ownServer = true
        }
    }

    // MARK: - Setting up

    /// A link: https://crosscopypaste.com/join#… or /approve#… (which open the
    /// app itself), or ccopy://setup#… or ccopy://unlock#… (the pages' buttons).
    func open(_ url: URL) {
        if url.host() == "unlock" || url.path() == "/approve" {
            if !isCloud {
                show(Banner(title: "Sign in on this iPhone first", detail: "Then scan the code in the browser again.", ok: false))
            } else if let unlock = PhoneUnlock.parse(url.absoluteString) {
                unlocking = unlock
            } else {
                show(Banner(title: "This link is incomplete", detail: "Scan the code in the browser again.", ok: false))
            }
        } else if let code = SetupCode.parse(url.absoluteString) {
            joining = code
        } else {
            show(Banner(title: "This setup link is incomplete", detail: "Scan the QR code again, or add the device again in the web UI.", ok: false))
        }
    }

    /// Reads a setup code from the clipboard; false if there isn't one.
    func pasteSetupCode() -> Bool {
        guard let code = SetupCode.parse(Clipboard.text()) else { return false }
        joining = code
        return true
    }

    /// Connected, and confirmed: saves this iPhone's setup. Throws if it
    /// couldn't be saved.
    func join(_ joined: Joining) throws {
        state = try joined.save()
        settingUpAgain = false
        status = .ready
    }

    // MARK: - Using it

    /// Checks the connection, and picks up a rename made in the web UI.
    func check() async {
        guard let asked = state.setup, !busy else { return }
        if status != .ready { status = .checking }
        do {
            let me = try await ClipActions.client(state).device()
            ProblemReports.shared.allowed(me.reports)
            var s = Store.load()
            // Only onto the setup that was asked about: a join or sign-in may
            // have replaced it meanwhile.
            if var setup = s.setup, setup.token == asked.token {
                if !me.name.isEmpty { setup.name = me.name }
                if let via = me.via { setup.via = via }
                if let account = me.account { setup.account = account }
                if me.clipBytes > 0 { setup.clipBytes = me.clipBytes }
                setup.reports = me.reports
                if setup != s.setup {
                    s.setup = setup
                    try? Store.save(s)
                }
            }
            state = s
            status = .ready
        } catch is CancellationError {
            // Stopped waiting (the app went away): nothing to show.
        } catch let error as AppError {
            status = .problem(error)
        } catch {
            status = .problem(.message(error.localizedDescription))
        }
    }

    func send() async {
        guard let text = Clipboard.text(), !text.isEmpty else {
            show(Banner(title: "Nothing to send", detail: "The clipboard doesn't contain any text.", ok: false))
            return
        }
        await run { try await ClipActions.send(text) }
    }

    func receive() async {
        await run { try await ClipActions.receive() }
    }

    func rename(to name: String) async throws {
        let me = try await ClipActions.client(state).rename(to: name)
        let renamed = try? Store.update {
            $0.setup?.name = me.name
            if let via = me.via { $0.setup?.via = via }
        }
        state = renamed ?? Store.load()
        show(Banner(title: "Renamed to \(me.name)"))
    }

    func setKeepLocal(_ on: Bool) {
        state = (try? Store.update { $0.keepLocal = on }) ?? Store.load()
    }

    func show(_ banner: Banner) {
        self.banner = banner
        Task {
            try? await Task.sleep(for: .seconds(banner.ok ? 3 : 6))
            if self.banner?.id == banner.id { self.banner = nil }
        }
    }

    func dismissBanner() {
        banner = nil
    }

    func showError(_ error: Error) {
        if let e = error as? AppError {
            switch e {
            case .revoked, .unreachable, .untrusted, .suspended, .tooOld: status = .problem(e)
            default: break
            }
            show(Banner(title: e.title(cloud: isCloud), detail: e.detail(cloud: isCloud), ok: false))
        } else {
            show(Banner(title: error.localizedDescription, ok: false))
        }
    }

    /// What a Control Center button or shortcut that opened the app did.
    func showResult(_ result: Result<ClipOutcome, Error>) {
        reload()
        switch result {
        case .success(let outcome):
            status = .ready
            show(Banner(title: outcome.title, detail: outcome.detail))
        case .failure(let error):
            showError(error)
        }
    }

    private func run(_ work: () async throws -> ClipOutcome) async {
        busy = true
        defer { busy = false }
        do {
            let outcome = try await work()
            reload()
            status = .ready
            show(Banner(title: outcome.title, detail: outcome.detail))
        } catch is CancellationError {
            // Stopped waiting: nothing to show.
        } catch {
            showError(error)
        }
    }
}
