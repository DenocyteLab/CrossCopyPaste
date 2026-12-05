import CrossCopyPasteCore
import Foundation
import UniformTypeIdentifiers
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// What happened, in two lines: "Received 87 characters" /
/// "From Windows desktop. Ready to paste."
struct ClipOutcome: Equatable {
    let title: String
    let detail: String
    /// The received text, for Shortcuts.
    var text: String?

    var sentence: String { "\(title). \(detail)" }
}

/// Sending and receiving, shared by the iPhone app, its Control Center
/// buttons, Shortcuts actions and share sheet, and the Mac app.
enum ClipActions {
    /// Sent as X-Ccopy-App, like "ios/0.2.0" or "macos/0.2.0".
    static var appLabel: String {
        #if os(macOS)
        let name = "macos"
        #else
        let name = "ios"
        #endif
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
        return version.isEmpty ? name : "\(name)/\(version)"
    }

    static func client(_ state: AppState) throws -> Client {
        guard let setup = state.setup else { throw AppError.notSetUp }
        return Client(server: setup.url, token: setup.token, key: setup.key, app: appLabel, name: setup.name, trusting: setup.ca,
                      reports: .shared)
    }

    /// Encrypts and sends `text`.
    static func send(_ text: String) async throws -> ClipOutcome {
        guard !text.isEmpty else { throw AppError.message("There's no text to send") }
        let sealed = try await client(Store.load()).send(text)
        var state = Store.load() // it may have changed meanwhile
        state.lastClip = LastClip(sent: true, from: nil, fromApp: nil, chars: sealed.chars, at: Date())
        Store.save(state)
        return ClipOutcome(title: "Sent \(Labels.chars(sealed.chars))", detail: "Encrypted and on its way to your devices.")
    }

    /// Fetches the waiting clip onto the clipboard.
    static func receive() async throws -> ClipOutcome {
        let keepLocal = Store.load().keepLocal
        let connection = try ClipActions.client(Store.load())
        let received: ReceivedClip?
        do {
            received = try await connection.receive()
        } catch AppError.decrypt {
            await ProblemReports.shared.report(.decryptFailed, with: connection)
            throw AppError.decrypt
        }
        guard let clip = received else {
            return ClipOutcome(title: "Nothing to receive", detail: "The clip may have expired.")
        }
        if !(await Pasteboard.write(clip.text, localOnly: keepLocal)) {
            await ProblemReports.shared.report(.clipboardFailed, with: connection)
        }
        let chars = E2E.chars(clip.text)
        var state = Store.load()
        state.lastClip = LastClip(sent: false, from: clip.from, fromApp: clip.fromApp, chars: chars, at: clip.at)
        Store.save(state)
        let from = clip.from.map { "From \($0). " } ?? ""
        return ClipOutcome(title: "Received \(Labels.chars(chars))", detail: "\(from)Ready to paste.", text: clip.text)
    }

    /// For Shortcuts and Control Center, where there's no screen to explain more.
    static func shortError(_ error: Error) -> String {
        guard let e = error as? AppError else { return error.localizedDescription }
        switch e {
        case .revoked:
            if Store.load().setup?.isCloud == true { return "This \(ThisDevice.name) was signed out. Open Cross Copy Paste to sign in again." }
            return "This \(ThisDevice.name) was removed. Open Cross Copy Paste to set it up again."
        case .notSetUp: return "Cross Copy Paste isn't set up yet. Open it to set it up."
        case .unreachable(let host): return "Can't reach \(host). Check this \(ThisDevice.name)'s internet connection."
        case .untrusted: return "The server's certificate isn't trusted. Open Cross Copy Paste for help."
        case .decrypt: return "The clip couldn't be decrypted. It was sent with a different secret."
        case .suspended(let text), .message(let text): return text
        }
    }
}

extension AppError {
    /// The headline; on the Cloud a removed device was signed out.
    func title(cloud: Bool) -> String {
        cloud && self == .revoked ? "This \(ThisDevice.name) was signed out" : title
    }

    /// What it means and what to do, worded for the Cloud too.
    func detail(cloud: Bool) -> String? {
        cloud && self == .revoked ? "It was removed in the web app, or your password was reset. Sign in again to keep using it." : detail
    }
}

enum Pasteboard {
    /// Puts text on the clipboard. On the iPhone, `localOnly` keeps it off
    /// Universal Clipboard; on the Mac (where apps can't), it marks the clip
    /// private, so clipboard managers skip it.
    /// False if the system refused (the Mac's can).
    @MainActor
    @discardableResult
    static func write(_ text: String, localOnly: Bool) -> Bool {
        #if canImport(UIKit)
        let item: [String: Any] = [UTType.utf8PlainText.identifier: text]
        let options: [UIPasteboard.OptionsKey: Any] = localOnly ? [.localOnly: true] : [:]
        UIPasteboard.general.setItems([item], options: options)
        return true
        #else
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        let ok = pasteboard.setString(text, forType: .string)
        if localOnly {
            // The nspasteboard.org markers clipboard managers honour.
            pasteboard.setData(Data(), forType: NSPasteboard.PasteboardType("org.nspasteboard.ConcealedType"))
        }
        return ok
        #endif
    }
}
