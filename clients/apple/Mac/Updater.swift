import AppKit
import CrossCopyPasteCore
import Security

/// Updates for the copy from the website's disk image (docs/mac.md, Updates).
/// The server this Mac uses says the newest version (GET /api/status's
/// "apps"); the panel and Settings offer it, with a notification once per
/// version. Update downloads the release's disk image from GitHub, checks it
/// against the release's checksums, signed with the release key (Releases),
/// and the app in it against Apple's signature for this app's team, then puts
/// it in this copy's place (this one goes to the Trash) and starts it.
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

    private(set) var state: State = .upToDate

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
    @ObservationIgnored private var asked: Date?
    /// The last version the notification was about, so it comes once.
    private static let notifiedKey = "updateNotified"

    /// Asks the server what's newest, if it's been six hours, and offers it
    /// when it's newer than this copy.
    func check(_ client: Client) async {
        guard !Self.fromAppStore else { return }
        if let asked, Date().timeIntervalSince(asked) < Self.every { return }
        asked = Date()
        guard let newest = await client.newestApps()["macos"] else { return }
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

    /// Update (the panel, Settings, the notification, Try Again).
    func install() {
        guard let version, !busy else { return }
        Task { await run(version) }
    }

    private var busy: Bool {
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
        state = .downloading(version, 0)
        let files = FileManager.default
        let work = files.temporaryDirectory.appendingPathComponent("CrossCopyPaste-update-\(UUID().uuidString)", isDirectory: true)
        defer { try? files.removeItem(at: work) }
        do {
            guard let team = Self.team else { throw Failure.notSigned }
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
            let app = try await Self.replace(Bundle.main.bundleURL, withAppIn: image, version: version, team: team)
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
    nonisolated private static func replace(_ here: URL, withAppIn image: URL, version: String, team: String) async throws -> URL {
        guard let attached = attach(image) else { throw Failure.cantOpen }
        let (device, volume) = attached
        defer { detach(device) }
        let new = volume.appendingPathComponent("Cross Copy Paste.app", isDirectory: true)
        guard let bundle = Bundle(url: new), bundle.bundleIdentifier == Bundle.main.bundleIdentifier,
              bundle.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String == version else { throw Failure.notTheApp }
        try checkSignature(of: new, team: team)

        let files = FileManager.default
        // Copied next to this one first, so the swap itself is two quick moves.
        let staged = here.deletingLastPathComponent().appendingPathComponent(".Cross Copy Paste \(version).app", isDirectory: true)
        try? files.removeItem(at: staged)
        try files.copyItem(at: new, to: staged)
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

    /// Signed by Apple's Developer ID for this app's team, and notarized:
    /// what Gatekeeper would check for a downloaded app (a file this app
    /// downloads itself isn't marked as downloaded, so it doesn't look).
    nonisolated private static func checkSignature(of app: URL, team: String) throws {
        var code: SecStaticCode?
        guard SecStaticCodeCreateWithPath(app as CFURL, [], &code) == errSecSuccess, let code else { throw Failure.notSigned }
        let id = Bundle.main.bundleIdentifier ?? ""
        let text = "anchor apple generic and identifier \"\(id)\" and certificate leaf[subject.OU] = \"\(team)\" and notarized"
        var requirement: SecRequirement?
        guard SecRequirementCreateWithString(text as CFString, [], &requirement) == errSecSuccess, let requirement else { throw Failure.notSigned }
        let flags = SecCSFlags(rawValue: kSecCSCheckAllArchitectures | kSecCSStrictValidate | kSecCSCheckNestedCode)
        guard SecStaticCodeCheckValidity(code, flags, requirement) == errSecSuccess else { throw Failure.notSigned }
    }

    /// This copy's team: the new one must be signed by the same. Nil for a
    /// copy that isn't signed by a team (built without one), which can't
    /// update itself.
    nonisolated private static var team: String? {
        var code: SecCode?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let code else { return nil }
        var staticCode: SecStaticCode?
        guard SecCodeCopyStaticCode(code, [], &staticCode) == errSecSuccess, let staticCode else { return nil }
        var info: CFDictionary?
        guard SecCodeCopySigningInformation(staticCode, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let info = info as? [String: Any] else { return nil }
        return info[kSecCodeInfoTeamIdentifier as String] as? String
    }

    /// Opens a disk image without showing it in Finder: its device and where
    /// it's mounted. diskutil (macOS 27 retires hdiutil), or hdiutil where
    /// diskutil can't yet.
    nonisolated private static func attach(_ image: URL) -> (device: String, volume: URL)? {
        guard let out = tool("/usr/sbin/diskutil", ["image", "attach", "--plist", "--nobrowse", image.path])
            ?? tool("/usr/bin/hdiutil", ["attach", "-plist", "-nobrowse", "-readonly", "-noautoopen", image.path]),
            let plist = try? PropertyListSerialization.propertyList(from: out, format: nil) as? [String: Any],
            let entities = plist["system-entities"] as? [[String: Any]],
            let device = entities.lazy.compactMap({ $0["dev-entry"] as? String }).first,
            let mount = entities.lazy.compactMap({ $0["mount-point"] as? String }).first
        else { return nil }
        return (device, URL(fileURLWithPath: mount, isDirectory: true))
    }

    nonisolated private static func detach(_ device: String) {
        _ = tool("/usr/sbin/diskutil", ["eject", device])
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
                NSApp.terminate(nil)
            }
        }
    }
}
