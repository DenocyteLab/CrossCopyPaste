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
        status = .ready
        show(Banner(title: "Signed in", detail: "Try it: copy something on another device, then tap Receive."))
    }

    /// Signs out: this iPhone leaves the account's devices, freeing its place.
    func signOut() async {
        signingOut = true
        defer { signingOut = false }
        do {
            state = try await CloudActions.signOut(state)
            status = .idle
            show(Banner(title: "Signed out", detail: "This iPhone's place on your plan is free."))
        } catch {
            showError(error)
        }
    }

    /// Deletes the account, after the password.
    func deleteAccount(password: String) async {
        do {
            state = try await CloudActions.deleteAccount(state, password: password)
            status = .idle
            show(Banner(title: "Your account was deleted"))
        } catch {
            show(Banner(title: "Your account wasn't deleted", detail: (error as? AppError)?.title ?? error.localizedDescription, ok: false))
        }
    }

    /// Signed out elsewhere: forget this iPhone's setup and sign in again.
    func signInAgain() {
        var s = Store.load()
        s.setup = nil
        s.lastClip = nil
        Store.save(s)
        state = s
        status = .idle
    }

    func reload() {
        state = Store.load()
    }

    // MARK: - Setting up

    func open(_ url: URL) {
        if url.host() == "unlock" {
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
        guard let code = SetupCode.parse(UIPasteboard.general.string) else { return false }
        joining = code
        return true
    }

    /// Connected, and confirmed: saves this iPhone's setup.
    func join(_ joined: Joining) {
        state = joined.save()
        settingUpAgain = false
        status = .ready
    }

    // MARK: - Using it

    /// Checks the connection, and picks up a rename made in the web UI.
    func check() async {
        guard state.setup != nil, !busy else { return }
        if status != .ready { status = .checking }
        do {
            let me = try await ClipActions.client(state).device()
            ProblemReports.shared.allowed(me.reports)
            var s = Store.load()
            if s.setup != nil {
                let name = me.name.isEmpty ? s.setup?.name : me.name
                let via = me.via ?? s.setup?.via
                let account = me.account ?? s.setup?.account
                if s.setup?.name != name || s.setup?.via != via || s.setup?.account != account {
                    s.setup?.name = name ?? ""
                    s.setup?.via = via
                    s.setup?.account = account
                    Store.save(s)
                }
            }
            state = s
            status = .ready
        } catch let error as AppError {
            status = .problem(error)
        } catch {
            status = .problem(.message(error.localizedDescription))
        }
    }

    func send() async {
        guard let text = UIPasteboard.general.string, !text.isEmpty else {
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
        var s = Store.load()
        s.setup?.name = me.name
        if let via = me.via { s.setup?.via = via }
        Store.save(s)
        state = s
        show(Banner(title: "Renamed to \(me.name)"))
    }

    func setKeepLocal(_ on: Bool) {
        var s = Store.load()
        s.keepLocal = on
        Store.save(s)
        state = s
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
            case .revoked, .unreachable, .untrusted, .suspended: status = .problem(e)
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
        } catch {
            showError(error)
        }
    }
}
