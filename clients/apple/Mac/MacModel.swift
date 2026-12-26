import AppKit
import CrossCopyPasteCore
import Carbon.HIToolbox
import Observation
import ServiceManagement

/// What the panel, the Settings window and the setup window show, and what
/// their buttons (and the keyboard shortcuts) do.
@MainActor
@Observable
final class MacModel {
    private(set) var state = Store.load()
    private(set) var status: Status = .idle
    private(set) var sending = false
    private(set) var receiving = false
    private(set) var settings = MacSettings.load()
    /// Shortcuts another app already uses, to say so in Settings.
    var shortcutProblem: String?
    /// A shortcut box is waiting for keys: the shortcuts are off meanwhile.
    private(set) var recordingShortcut = false
    private(set) var opensAtLogin = LoginItem.isOn
    private(set) var keystrokesAllowed = Keystrokes.allowed
    /// A newer version, from the website's disk image (Updater).
    let updater = Updater()

    // Setting up.
    var setupText = ""
    private(set) var connecting = false
    private(set) var setupError: String?
    /// Connected with a code, but not saved: the account is yet to be confirmed.
    private(set) var joining: Joining?
    /// "Use Your Own Server" in the setup window: a setup code instead of the Cloud.
    var ownServer = false
    /// A passkey signed this Mac in but can't unlock its clips: the setup
    /// window asks for the password, once. Kept (AppState.passkeyUnlock), so
    /// it asks again if the app was closed meanwhile.
    var unlocking: PasskeyUnlock?
    private(set) var signingOut = false

    init() {
        unlocking = state.passkeyUnlock
    }

    /// At start: a passkey's sign-in that waited for the password when the
    /// app was quit, on a Mac that's set up, gives its place up.
    func leaveWaitingUnlock() {
        guard CloudActions.leaveUnlockIfSetUp() else { return }
        unlocking = nil
        reload()
    }

    enum Status: Equatable {
        case idle
        case checking
        case ready
        case problem(AppError)
    }

    // Set by the app delegate.
    @ObservationIgnored var openSettings: () -> Void = {}
    @ObservationIgnored var openSetup: () -> Void = {}
    @ObservationIgnored var closeSetup: () -> Void = {}
    @ObservationIgnored var showPanel: () -> Void = {}
    @ObservationIgnored var closePanel: () -> Void = {}
    @ObservationIgnored var shortcutsChanged: () -> Void = {}
    @ObservationIgnored private var checker: Timer?
    @ObservationIgnored private var wakeObserver: NSObjectProtocol?

    var isSetUp: Bool { state.setup != nil }
    /// Signed in to Cross Copy Paste Cloud.
    var isCloud: Bool { state.setup?.isCloud == true }
    /// Where clips go: crosscopypaste.com (the Cloud), or the server's address.
    var host: String { state.setup?.host ?? "" }
    /// How this Mac reaches its own server ("local" or "web"); none on the Cloud.
    var via: String? { isCloud ? nil : state.setup?.via }
    var name: String { state.setup?.name ?? "This Mac" }

    var hasProblem: Bool {
        if case .problem = status { return true }
        return false
    }

    /// What the menu bar icon's badge says: the same badges as the Windows
    /// tray icon. A clip on its way, then ✓ or ! for a moment; otherwise what
    /// lasts: a red ! while something needs you, an orange dot while the
    /// server can't be reached.
    enum Badge: Equatable { case none, sending, receiving, ok, failed, offline, attention }

    var badge: Badge {
        if sending { return .sending }
        if receiving { return .receiving }
        if let flash { return flash }
        guard case .problem(let e) = status else { return .none }
        switch e {
        case .unreachable: return .offline
        case .revoked, .untrusted, .suspended, .tooOld: return .attention
        default: return .none
        }
    }

    /// The ✓ or ! after a send or receive, while it shows: 2 and 3 seconds.
    private(set) var flash: Badge?
    @ObservationIgnored private var flashEnds: Task<Void, Never>?

    private func show(_ badge: Badge) {
        flashEnds?.cancel()
        flash = badge
        flashEnds = Task { [weak self] in
            try? await Task.sleep(for: .seconds(badge == .ok ? 2 : 3))
            guard !Task.isCancelled else { return }
            self?.flash = nil
        }
    }

    /// While the server can't be reached: look again each minute, so the
    /// orange dot goes as soon as it's back.
    @ObservationIgnored private var recheck: Task<Void, Never>?

    private func recheckWhileUnreachable() {
        guard recheck == nil, case .problem(.unreachable) = status else { return }
        recheck = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                guard let self, case .problem(.unreachable) = self.status else { break }
                await self.check(quietly: true)
            }
            self?.recheck = nil
        }
    }

    /// Shown in place of Send and Receive: this Mac can't use the server until
    /// it's set up again, or updated.
    var blockingProblem: AppError? {
        if case .problem(let e) = status, e == .revoked || e.isUntrusted || e.isTooOld { return e }
        return nil
    }

    // MARK: - Setting up

    /// A setup link, https://crosscopypaste.com/join#… or ccopy://setup#…: fill
    /// in the code and show the setup window. Others (unlocking a browser) are
    /// for phones.
    func open(_ url: URL) {
        guard SetupCode.parse(url.absoluteString) != nil else { return }
        cancelJoin()
        setupText = url.absoluteString
        setupError = nil
        ownServer = true
        openSetup()
    }

    /// "Sign In to Cross Copy Paste Cloud…" on a Mac set up with its own
    /// server: the setup window's sign-in (and Create Account). Signing in
    /// replaces the setup, and the server is told.
    func signInToCloud() {
        cancelJoin()
        setupError = nil
        ownServer = false
        openSetup()
    }

    func setUpAgain() {
        cancelJoin()
        setupError = nil
        if isCloud, case .problem(.revoked) = status {
            // Signed out elsewhere: forget this Mac's setup and sign in again.
            forget()
        }
        ownServer = !isCloud && isSetUp
        openSetup()
    }

    // MARK: - Cross Copy Paste Cloud

    /// Signed in, or an account was created.
    func signedIn(_ s: AppState) {
        state = s
        // Any passkey's sign-in that waited for the password gave its place up.
        unlocking = nil
        status = .ready
        ownServer = false
        closeSetup()
        showPanel()
        let receive = settings.shortcuts[.receive].map { ", then press \($0.label)" } ?? ""
        notify("This Mac is signed in", "Try it: copy something on another device\(receive).")
    }

    /// Signs out: this Mac leaves the account's devices, freeing its place.
    func signOut() async {
        signingOut = true
        defer { signingOut = false }
        do {
            let out = try await CloudActions.signOut(state)
            state = out.state
            status = .idle
            notify("Signed out", out.freed ? "This Mac's place on your plan is free." : "Its place on your plan stays taken until you remove it at crosscopypaste.com.")
        } catch {
            fail(error)
        }
    }

    /// Deletes the account, after the password or a passkey. Throws what
    /// went wrong (`PasskeyCancelled` if the passkey's sheet was closed).
    func deleteAccount(_ how: CloudActions.Confirmation) async throws {
        let proof = try await CloudActions.proof(state, how, for: .deleteAccount)
        state = try await CloudActions.deleteAccount(state, proof: proof)
        status = .idle
        notify("Your account was deleted", "")
    }

    private func forget() {
        state = CloudActions.forget()
        status = .idle
    }

    func connect() async {
        guard let code = SetupCode.parse(setupText) else {
            setupError = "That isn't a setup code. Copy it from the web UI's Add device window: it starts with ccopy2-"
            return
        }
        guard !code.isExpired else {
            setupError = "This setup code has expired. Add this Mac again in the web UI for a new one."
            return
        }
        await connect(code)
    }

    /// Connects once with the code; joins once the account is confirmed.
    private func connect(_ code: SetupCode) async {
        connecting = true
        setupError = nil
        defer { connecting = false }
        do {
            let got = try await Joining.connect(code)
            setupText = ""
            if got.staysWhere(state.setup) { finish(got) } else { joining = got }
        } catch {
            setupError = message(error)
        }
    }

    /// "Join this account": saves this Mac's setup.
    func join() {
        guard let joining else { return }
        self.joining = nil
        finish(joining)
    }

    /// Not joining after all: this Mac's place on the account is free again.
    func cancelJoin() {
        joining?.release()
        joining = nil
    }

    private func finish(_ joined: Joining) {
        do {
            state = try joined.save()
            // A passkey's sign-in that waited for the password gave its place up.
            unlocking = nil
        } catch {
            // Not saved: nothing changed, and its place is given up again.
            joined.release()
            ownServer = true
            setupError = message(error)
            return
        }
        status = .ready
        closeSetup()
        showPanel()
        let receive = settings.shortcuts[.receive].map { ", then press \($0.label)" } ?? ""
        notify("This Mac is set up", "Try it: copy something on another device\(receive).")
    }

    // MARK: - Sending and receiving

    func run(_ action: ShortcutAction) {
        Task {
            switch action {
            case .sendSelection: await sendSelection()
            case .receivePaste: await receiveAndPaste()
            case .sendClipboard: await sendClipboard()
            case .receive: await receive()
            }
        }
    }

    func sendClipboard() async {
        guard let text = NSPasteboard.general.string(forType: .string), !text.isEmpty else {
            notify("Nothing to send", "The clipboard doesn't contain any text.", problem: true)
            return
        }
        await send(text)
    }

    /// Copies what's selected in the app in front (by pressing ⌘C there), then sends it.
    func sendSelection() async {
        guard allowKeystrokes() else { return }
        let pasteboard = NSPasteboard.general
        let before = pasteboard.changeCount
        await Keystrokes.pressCommand(CGKeyCode(kVK_ANSI_C))
        for _ in 0 ..< 40 where pasteboard.changeCount == before {
            try? await Task.sleep(for: .milliseconds(20))
        }
        guard pasteboard.changeCount != before, let text = pasteboard.string(forType: .string), !text.isEmpty else {
            notify("Nothing selected", "Select some text, then press the shortcut again.", problem: true)
            return
        }
        await send(text)
    }

    /// Receives the latest clip, then pastes it in the app in front (by pressing ⌘V there).
    func receiveAndPaste() async {
        guard allowKeystrokes() else { return }
        if await receive() {
            await Keystrokes.pressCommand(CGKeyCode(kVK_ANSI_V))
        }
    }

    private func send(_ text: String) async {
        guard !sending else { return }
        sending = true
        defer { sending = false }
        do {
            let outcome = try await ClipActions.send(text)
            reload()
            status = .ready
            show(.ok)
            notify(outcome.title, outcome.detail)
        } catch {
            fail(error)
        }
    }

    /// The latest clip onto the clipboard; true if there was one.
    @discardableResult
    func receive() async -> Bool {
        guard !receiving else { return false }
        receiving = true
        defer { receiving = false }
        do {
            let outcome = try await ClipActions.receive()
            reload()
            status = .ready
            if outcome.text != nil { show(.ok) }
            notify(outcome.title, outcome.detail)
            guard outcome.text != nil else { return false }
            clearClipboardLater()
            return true
        } catch {
            fail(error)
            return false
        }
    }

    /// "Clear the clipboard after receiving": only if it still holds the clip.
    private func clearClipboardLater() {
        let seconds = settings.clearAfter
        guard seconds > 0 else { return }
        let count = NSPasteboard.general.changeCount
        Task {
            try? await Task.sleep(for: .seconds(seconds))
            if NSPasteboard.general.changeCount == count { NSPasteboard.general.clearContents() }
        }
    }

    private func allowKeystrokes() -> Bool {
        keystrokesAllowed = Keystrokes.allowed
        if keystrokesAllowed { return true }
        Keystrokes.askToAllow()
        let how = Keystrokes.macOSAsks ? "Turn it on in Privacy & Security, then press it again." : "The steps are in this app's Settings."
        notify("Allow Cross Copy Paste in System Settings", "It copies and pastes in the app you're using for this shortcut. \(how)", problem: true)
        return false
    }

    // MARK: - This Mac

    /// Check for Updates… in the panel: asks the server now.
    func checkForUpdates() async {
        guard let client = try? ClipActions.client(state) else { return }
        await updater.checkNow(client)
    }

    /// Checks the connection, and picks up a rename made in the web UI.
    /// Quietly: the status stays as it is until there's an answer (the
    /// minute's look while the server can't be reached).
    func check(quietly: Bool = false) async {
        guard let asked = state.setup, !sending, !receiving else { return }
        if status != .ready && !quietly { status = .checking }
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
        } catch let error as AppError {
            status = .problem(error)
            recheckWhileUnreachable()
        } catch {
            status = .problem(.message(error.localizedDescription))
        }
        // A newer version, every six hours at most (across restarts and
        // wakes too), only once the server has answered: also while this one
        // is too old for it, as the status still answers then (and asks at once).
        var tooOld = false
        if case .problem(let error) = status { tooOld = error.isTooOld }
        if status == .ready || tooOld, let client = try? ClipActions.client(state) {
            await updater.check(client, tooOld: tooOld)
        }
    }

    /// Checks now and then, and after the Mac wakes up.
    func startChecking() {
        checker?.invalidate()
        checker = Timer.scheduledTimer(withTimeInterval: 300, repeats: true) { [weak self] _ in
            Task { @MainActor in await self?.check() }
        }
        wakeObserver = NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in
                try? await Task.sleep(for: .seconds(5))
                await self?.check()
            }
        }
    }

    func rename(to name: String) async -> String? {
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, name != state.setup?.name else { return nil }
        do {
            let me = try await ClipActions.client(state).rename(to: name)
            let renamed = try? Store.update {
                $0.setup?.name = me.name
                if let via = me.via { $0.setup?.via = via }
            }
            state = renamed ?? Store.load()
            return nil
        } catch {
            return message(error)
        }
    }

    // MARK: - Settings

    func update(_ change: (inout MacSettings) -> Void) {
        let before = settings.shortcuts
        change(&settings)
        settings.save()
        if settings.shortcuts != before { shortcutsChanged() }
    }

    /// Received clips are marked private (so clipboard managers skip them),
    /// and kept off Universal Clipboard, unless this is on. The iPhone's
    /// "Keep clips on this iPhone" in reverse.
    var clipboardManagersKeepClips: Bool {
        get { !state.keepLocal }
        set {
            state = (try? Store.update { $0.keepLocal = !newValue }) ?? Store.load()
        }
    }

    func setOpensAtLogin(_ on: Bool) {
        do {
            if on { try LoginItem.turnOn() } else { try LoginItem.turnOff() }
            if on, LoginItem.switchedOff {
                SMAppService.openSystemSettingsLoginItems()
                notify("Allow Cross Copy Paste to open at login", "It's switched off in System Settings, under General, Login Items. Turn it on there.", problem: true)
            }
        } catch {
            notify("Couldn't change Open at login", error.localizedDescription, problem: true)
        }
        opensAtLogin = LoginItem.isOn
    }

    /// While a shortcut box waits for keys, the shortcuts are off, so pressing
    /// one that's in use records it instead of sending or receiving.
    func setRecordingShortcut(_ on: Bool) {
        recordingShortcut = on
        shortcutsChanged()
    }

    func refreshPermissions() {
        keystrokesAllowed = Keystrokes.allowed
        opensAtLogin = LoginItem.isOn
    }

    /// While Settings says copying and pasting isn't allowed yet: macOS
    /// doesn't tell an app when it's turned on, and closing System Settings
    /// doesn't always bring a menu bar app to the front, so it looks once a
    /// second, for 10 minutes at most (then on coming to the front, as before).
    func watchKeystrokes() async {
        for _ in 0 ..< 600 where !keystrokesAllowed {
            try? await Task.sleep(for: .seconds(1))
            if Task.isCancelled { return }
            keystrokesAllowed = Keystrokes.allowed
        }
    }

    // MARK: - Helpers

    private func reload() {
        state = Store.load()
    }

    private func fail(_ error: Error) {
        show(.failed)
        if let e = error as? AppError {
            switch e {
            case .revoked, .unreachable, .untrusted, .suspended, .tooOld: status = .problem(e)
            default: break
            }
            recheckWhileUnreachable()
            notify(e.title(cloud: isCloud), e.detail(cloud: isCloud) ?? "", problem: true)
        } else {
            notify(error.localizedDescription, "", problem: true)
        }
    }

    func message(_ error: Error) -> String {
        (error as? AppError)?.errorDescription ?? error.localizedDescription
    }

    /// A notification, when they're on (problems always show). Hidden after
    /// the time chosen in Settings; problems stay at least 10 seconds.
    private func notify(_ title: String, _ body: String, problem: Bool = false) {
        guard settings.notify || problem else { return }
        Notifier.shared.show(title: title, body: body, hideAfter: problem ? max(10, settings.hideAfter) : settings.hideAfter)
    }
}

private extension AppError {
    var isUntrusted: Bool {
        if case .untrusted = self { return true }
        return false
    }

    var isTooOld: Bool {
        if case .tooOld = self { return true }
        return false
    }
}

/// The options in the Settings window, kept in UserDefaults (nothing secret:
/// the token and key are in the Keychain).
struct MacSettings: Codable, Equatable {
    var notify = true
    /// Seconds: 2, 3, 5 or 10.
    var hideAfter = 5
    /// Seconds after receiving; 0 is never.
    var clearAfter = 0
    var shortcuts: [ShortcutAction: Shortcut] = Shortcut.defaults

    static let hideChoices = [2, 3, 5, 10]
    static let clearChoices = [0, 30, 60, 120, 300, 600]
    private static let key = "settings"

    static func load() -> MacSettings {
        guard let data = UserDefaults.standard.data(forKey: key),
              let settings = try? JSONDecoder().decode(MacSettings.self, from: data)
        else { return MacSettings() }
        return settings
    }

    func save() {
        if let data = try? JSONEncoder().encode(self) { UserDefaults.standard.set(data, forKey: Self.key) }
    }
}
