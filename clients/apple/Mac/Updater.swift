import AppKit
import CrossCopyPasteCore
import Security

/// Updates for the copy from the website's disk image (docs/mac.md, Updates).
/// The server this Mac uses says the newest version (GET /api/status's
/// "apps"); the panel and Settings offer it, with a notification once per
/// version. Update downloads the release's disk image from GitHub, checks it
/// against the release's checksums, signed with the release key (Releases),
/// and the app in it against this copy's own signer (Apple's Developer ID for
/// this app's team, and notarized; or the project's own certificate, for a
/// release that isn't notarized), then puts it in this copy's place (this one
/// goes to the Trash) and starts it.
///
/// A copy from the Mac App Store does none of this: the App Store updates it,
/// and allows nothing else.
@MainActor @Observable
final class Updater {
    enum State: Equatable {
        case upToDate
        case available(String)
        /// The disk image coming in: how much of it (0 to 1).
        case downloading(String, Double)
        case installing(String)
        /// Nothing was changed.
        case failed(String)
    }

    private(set) var state: State = Updater.restored()
    /// The newest version the server named, kept: a restart within the six
    /// hours doesn't ask again, and still offers it.
    private static let newestKey = "updateNewest"
    private static func restored() -> State {
        guard !fromAppStore, let newest = UserDefaults.standard.string(forKey: newestKey),
              Releases.isNewer(newest, than: current) else { return .upToDate }
        return .available(newest)
    }

    /// The newer version on offer, in whatever state.
    var version: String? {
        switch state {
        case .upToDate: nil
        case .available(let v), .downloading(let v, _), .installing(let v), .failed(let v): v
        }
    }

    /// This copy's version.
    static var current: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
    }

    /// From the Mac App Store, which updates it itself: it has a receipt.
    static var fromAppStore: Bool {
        guard let receipt = Bundle.main.appStoreReceiptURL else { return false }
        return FileManager.default.fileExists(atPath: receipt.path)
    }

    /// Asked at most this often: the server's answer changes only with a release.
    private static let every: TimeInterval = 6 * 60 * 60
    /// When the server last answered: a question that got no answer doesn't
    /// count. Kept, so a restart within the six hours doesn't ask again.
    @ObservationIgnored private var answered: Date? = UserDefaults.standard.object(forKey: Updater.answeredKey) as? Date {
        didSet { UserDefaults.standard.set(answered, forKey: Self.answeredKey) }
    }
    private static let answeredKey = "updateAnswered"
    @ObservationIgnored private var asking = false
    /// When an ask last got no answer: the next waits an hour (as on
    /// Windows), not every check and every opening of the panel.
    @ObservationIgnored private var failedAt: Date?
    private static let retry: TimeInterval = 60 * 60
    /// The server the kept answer and newest version came from: another
    /// server's answer doesn't count (as on Android and Windows).
    private static let serverKey = "updateServer"
    /// Too old for the server, and asked since without waiting the six hours:
    /// once each time it becomes too old.
    @ObservationIgnored private var askedWhileTooOld = false
    /// The last version the notification was about, so it comes once.
    private static let notifiedKey = "updateNotified"

    /// Asks the server what's newest, if it's been six hours, and offers it
    /// when it's newer than this copy. Only once the server has answered the
    /// connection check (MacModel.check). `tooOld`: the server turns this
    /// version away; with no newer one known yet, it asks at once, as the
    /// server has likely just moved on to one.
    func check(_ client: Client, tooOld: Bool = false, force: Bool = false) async {
        guard !Self.fromAppStore, !asking else { return }
        let server = client.server.absoluteString
        if UserDefaults.standard.string(forKey: Self.serverKey) != server {
            // Set up with another server since: what the old one said goes.
            answered = nil
            failedAt = nil
            UserDefaults.standard.removeObject(forKey: Self.newestKey)
            if case .available = state { state = .upToDate }
            if case .failed = state { state = .upToDate }
        }
        let now = force || (tooOld && !askedWhileTooOld && state == .upToDate)
        if !tooOld { askedWhileTooOld = false }
        // (A time ahead of now, from a clock put right since, counts as due.)
        if !now, let answered, (0..<Self.every).contains(Date().timeIntervalSince(answered)) { return }
        if !now, let failedAt, (0..<Self.retry).contains(Date().timeIntervalSince(failedAt)) { return }
        asking = true
        defer { asking = false }
        guard let apps = await client.newestApps() else {
            failedAt = Date()
            return
        }
        failedAt = nil
        answered = Date()
        UserDefaults.standard.set(server, forKey: Self.serverKey)
        if now && tooOld { askedWhileTooOld = true }
        guard let newest = apps["macos"] else { return }
        UserDefaults.standard.set(newest, forKey: Self.newestKey)
        switch state {
        case .downloading, .installing: return
        case .failed(let v) where v == newest: return
        default: break
        }
        guard Releases.isNewer(newest, than: Self.current) else {
            state = .upToDate
            return
        }
        state = .available(newest)
        if UserDefaults.standard.string(forKey: Self.notifiedKey) != newest {
            UserDefaults.standard.set(newest, forKey: Self.notifiedKey)
            Notifier.shared.showUpdate(newest)
        }
    }

    /// Check for Updates… in the panel, while no update is known: what it
    /// says while it asks, and for a moment after.
    enum Asked: Equatable {
        case idle, checking, upToDate, failed

        var title: String {
            switch self {
            case .idle: "Check for Updates…"
            case .checking: "Checking…"
            case .upToDate: "Up to Date ✓"
            case .failed: "Couldn’t Check for Updates"
            }
        }
    }

    private(set) var asked: Asked = .idle
    @ObservationIgnored private var askedReset: Task<Void, Never>?

    /// Check for Updates…: asks the server now, without the six hours' wait.
    /// A newer version shows as the update card (with its notification, once
    /// per version); none, or no answer, says so for 3 seconds.
    func checkNow(_ client: Client) async {
        guard !Self.fromAppStore, asked != .checking, !asking else { return }
        askedReset?.cancel()
        asked = .checking
        let before = answered
        await check(client, force: true)
        if answered == nil || answered == before {
            asked = .failed
        } else if state == .upToDate {
            asked = .upToDate
        } else {
            asked = .idle // the card shows instead
            return
        }
        askedReset = Task { [weak self] in
            try? await Task.sleep(for: .seconds(3))
            if !Task.isCancelled { self?.asked = .idle }
        }
    }

    /// Update (the panel, Settings, the notification, Try Again). Busy at
    /// once, so a second click before the work starts does nothing.
    /// `offered`: the notification's version, when its click started the app
    /// and it hasn't asked the server yet.
    func install(_ offered: String? = nil) {
        if version == nil, let offered, !Self.fromAppStore, Releases.isNewer(offered, than: Self.current) {
            state = .available(offered)
        }
        guard let version, !busy else { return }
        state = .downloading(version, 0)
        Notifier.shared.clearUpdates()
        Task { await run(version) }
    }

    /// Downloading or installing.
    var busy: Bool {
        switch state {
        case .downloading, .installing: true
        default: false
        }
    }

    /// The disk image in the browser, to install by hand (Download Instead).
    func downloadInstead() {
        guard let version else { return }
        NSWorkspace.shared.open(Releases.url(version, Self.imageName(version)))
    }

    private static func imageName(_ version: String) -> String { "CrossCopyPaste-v\(version).dmg" }

    private func run(_ version: String) async {
        let files = FileManager.default
        let work = files.temporaryDirectory.appendingPathComponent("CrossCopyPaste-update-\(UUID().uuidString)", isDirectory: true)
        defer { try? files.removeItem(at: work) }
        do {
            guard let signer = Self.signer else { throw Failure.notSigned }
            try files.createDirectory(at: work, withIntermediateDirectories: true)
            let name = Self.imageName(version)
            let sums = try await Self.fetch(Releases.url(version, "SHA256SUMS.txt"), limit: 1 << 20)
            let signature = try await Self.fetch(Releases.url(version, "SHA256SUMS.txt.sig"), limit: 1 << 10)
            guard let want = Releases.checksum(of: name, version: version, sums: sums, signature: signature) else { throw Failure.notSigned }
            let image = work.appendingPathComponent(name)
            try await Self.download(Releases.url(version, name), to: image) { [weak self] done in
                self?.state = .downloading(version, done)
            }
            guard try Releases.sha256(of: image) == want else { throw Failure.changed }
            state = .installing(version)
            let app = try await Self.replace(Bundle.main.bundleURL, withAppIn: image, version: version, signer: signer)
            restart(app)
        } catch {
            state = .failed(version)
        }
    }

    enum Failure: Error {
        case notSigned, changed, download, notTheApp, cantOpen
    }

    // MARK: - Downloading

    /// Not the shared session: nothing cached, nothing kept.
    nonisolated private static let session = URLSession(configuration: .ephemeral)
    /// The disk image is about 2 MB.
    nonisolated private static let largest: Int64 = 64 << 20

    nonisolated private static func fetch(_ url: URL, limit: Int) async throws -> Data {
        let (data, response) = try await session.data(from: url)
        guard (response as? HTTPURLResponse)?.statusCode == 200, data.count <= limit else { throw Failure.download }
        return data
    }

    nonisolated private static func download(_ url: URL, to file: URL, progress: @escaping @MainActor (Double) -> Void) async throws {
        let (bytes, response) = try await session.bytes(from: url)
        let total = response.expectedContentLength
        guard (response as? HTTPURLResponse)?.statusCode == 200, total <= largest else { throw Failure.download }
        guard FileManager.default.createFile(atPath: file.path, contents: nil) else { throw Failure.download }
        let handle = try FileHandle(forWritingTo: file)
        defer { try? handle.close() }
        var buffer = Data()
        buffer.reserveCapacity(1 << 16)
        var written: Int64 = 0
        for try await byte in bytes {
            buffer.append(byte)
            guard buffer.count >= 1 << 16 else { continue }
            try handle.write(contentsOf: buffer)
            written += Int64(buffer.count)
            buffer.removeAll(keepingCapacity: true)
            guard written <= largest else { throw Failure.download }
            if total > 0 { await progress(min(1, Double(written) / Double(total))) }
        }
        try handle.write(contentsOf: buffer)
        await progress(1)
    }

    // MARK: - Installing

    /// Opens the disk image, checks the app in it, and puts it where this copy
    /// is: this one goes to the Trash (where it can still be put back), and if
    /// the new one can't take its place, it comes back.
    nonisolated private static func replace(_ here: URL, withAppIn image: URL, version: String, signer: String) async throws -> URL {
        guard let attached = attach(image) else { throw Failure.cantOpen }
        let (device, volume) = attached
        defer { detach(device) }
        let new = volume.appendingPathComponent("Cross Copy Paste.app", isDirectory: true)
        // Read from the disk image itself: Bundle(url:) keeps the first
        // Info.plist it read at a path, and every disk image mounts at the same one.
        guard let data = try? Data(contentsOf: new.appendingPathComponent("Contents/Info.plist")),
              let info = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
              info["CFBundleIdentifier"] as? String == Bundle.main.bundleIdentifier,
              info["CFBundleShortVersionString"] as? String == version else { throw Failure.notTheApp }
        try checkSignature(of: new, signer: signer)

        let files = FileManager.default
        // Copied next to this one first, so the swap itself is two quick moves;
        // under a name of its own, which a failed copy doesn't leave behind.
        let staged = here.deletingLastPathComponent()
            .appendingPathComponent(".Cross Copy Paste \(version) \(UUID().uuidString).app", isDirectory: true)
        do {
            try files.copyItem(at: new, to: staged)
        } catch {
            try? files.removeItem(at: staged)
            throw error
        }
        var trashed: NSURL?
        do {
            try files.trashItem(at: here, resultingItemURL: &trashed)
        } catch {
            try? files.removeItem(at: staged)
            throw error
        }
        do {
            try files.moveItem(at: staged, to: here)
        } catch {
            if let back = trashed as URL? { try? files.moveItem(at: back, to: here) }
            try? files.removeItem(at: staged)
            throw error
        }
        return here
    }

    /// Signed by the same signer as this copy (signer), unchanged. A file
    /// this app downloads itself isn't marked as downloaded, so Gatekeeper
    /// doesn't look: this is the check it would make.
    nonisolated private static func checkSignature(of app: URL, signer: String) throws {
        var code: SecStaticCode?
        guard SecStaticCodeCreateWithPath(app as CFURL, [], &code) == errSecSuccess, let code else { throw Failure.notSigned }
        var requirement: SecRequirement?
        guard SecRequirementCreateWithString(signer as CFString, [], &requirement) == errSecSuccess, let requirement else { throw Failure.notSigned }
        let flags = SecCSFlags(rawValue: kSecCSCheckAllArchitectures | kSecCSStrictValidate | kSecCSCheckNestedCode)
        guard SecStaticCodeCheckValidity(code, flags, requirement) == errSecSuccess else { throw Failure.notSigned }
    }

    /// What the new copy must meet: this copy's own designated requirement
    /// (this app, signed by Apple's Developer ID for its team, or by the
    /// project's own certificate), and notarized when it's Apple's. Nil for a
    /// copy signed by no certificate (built without signing, or ad hoc),
    /// which can't update itself.
    nonisolated private static var signer: String? {
        var code: SecCode?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let code else { return nil }
        var me: SecStaticCode?
        guard SecCodeCopyStaticCode(code, [], &me) == errSecSuccess, let me else { return nil }
        var info: CFDictionary?
        guard SecCodeCopySigningInformation(me, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let info = info as? [String: Any],
              let certificates = info[kSecCodeInfoCertificates as String] as? [SecCertificate], !certificates.isEmpty else { return nil }
        var designated: SecRequirement?
        guard SecCodeCopyDesignatedRequirement(me, [], &designated) == errSecSuccess, let designated else { return nil }
        var text: CFString?
        guard SecRequirementCopyString(designated, [], &text) == errSecSuccess, let text else { return nil }
        let requirement = text as String
        guard requirement.contains("identifier \"\(Bundle.main.bundleIdentifier ?? "")\"") else { return nil }
        return requirement.contains("anchor apple generic") ? "(\(requirement)) and notarized" : requirement
    }

    /// Opens a disk image without showing it in Finder: its device and where
    /// it's mounted. diskutil (macOS 27 retires hdiutil), or hdiutil where
    /// diskutil can't yet.
    nonisolated private static func attach(_ image: URL) -> (device: String, volume: URL)? {
        guard let out = tool("/usr/sbin/diskutil", ["image", "attach", "--plist", "--nobrowse", image.path])
            ?? tool("/usr/bin/hdiutil", ["attach", "-plist", "-nobrowse", "-readonly", "-noautoopen", image.path]),
            let plist = try? PropertyListSerialization.propertyList(from: out, format: nil) as? [String: Any],
            let entities = plist["system-entities"] as? [[String: Any]],
            let device = entities.lazy.compactMap({ $0["dev-entry"] as? String }).first
        else { return nil }
        // Attached, but not mounted where it can be read: not left attached.
        guard let mount = entities.lazy.compactMap({ $0["mount-point"] as? String }).first else {
            detach(device)
            return nil
        }
        return (device, URL(fileURLWithPath: mount, isDirectory: true))
    }

    /// Ejects it, trying again for a few seconds while something (Spotlight
    /// looking at the new volume) still has it open.
    nonisolated private static func detach(_ device: String) {
        for attempt in 0 ..< 5 {
            if tool("/usr/sbin/diskutil", ["eject", device]) != nil { return }
            if attempt < 4 { Thread.sleep(forTimeInterval: 1) }
        }
    }

    /// Runs one of macOS's own tools: what it prints, if it worked.
    nonisolated private static func tool(_ path: String, _ arguments: [String]) -> Data? {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: path)
        process.arguments = arguments
        let out = Pipe()
        process.standardOutput = out
        process.standardError = FileHandle.nullDevice
        do {
            try process.run()
        } catch {
            return nil
        }
        let data = out.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        return process.terminationStatus == 0 ? data : nil
    }

    /// Starts the new copy, which quits this one (AppDelegate.quitOtherCopies)
    /// and shows its panel for a moment.
    private func restart(_ app: URL) {
        let configuration = NSWorkspace.OpenConfiguration()
        configuration.createsNewApplicationInstance = true // not this one, though it has the same name
        NSWorkspace.shared.openApplication(at: app, configuration: configuration) { _, error in
            let failed = error != nil
            Task { @MainActor in
                if failed {
                    let alert = NSAlert()
                    alert.messageText = "Cross Copy Paste is updated"
                    alert.informativeText = "Open it again from Applications."
                    alert.runModal()
                }
                // Also with a sheet open in Settings, which would stop a plain
                // terminate: two copies would run, every shortcut twice.
                Quit.now()
            }
        }
    }
}
