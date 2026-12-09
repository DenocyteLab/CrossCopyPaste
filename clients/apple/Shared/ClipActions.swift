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
    /// The received text, for Shortcuts; nil if it didn't reach the clipboard.
    var text: String?
    /// Who sent it, for Shortcuts.
    var from: String?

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
        // The account's choice, as last heard: the share sheet runs in a
        // process of its own, with defaults of its own, and never asks.
        if let reports = setup.reports { ProblemReports.shared.allowed(reports) }
        return Client(server: setup.url, token: setup.token, key: setup.key, app: appLabel, name: setup.name, trusting: setup.ca,
                      reports: .shared)
    }

    /// Encrypts and sends `text`, if the plan takes that much.
    static func send(_ text: String) async throws -> ClipOutcome {
        guard !text.isEmpty else { throw AppError.message("There's no text to send") }
        let state = Store.load()
        let sealed = try await client(state).send(text, limit: state.setup?.clipBytes ?? 0)
        // Only the last clip: the rest may have changed meanwhile.
        _ = try? Store.update { $0.lastClip = LastClip(sent: true, from: nil, fromApp: nil, chars: sealed.chars, at: Date()) }
        return ClipOutcome(title: "Sent \(Labels.chars(sealed.chars))", detail: "Encrypted and on its way to your devices.")
    }

    /// Fetches the waiting clip onto the clipboard.
    static func receive() async throws -> ClipOutcome {
        let state = Store.load()
        let keepLocal = state.keepLocal
        let connection = try ClipActions.client(state)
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
        let written = await Pasteboard.write(clip.text, localOnly: keepLocal)
        if !written {
            await ProblemReports.shared.report(.clipboardFailed, with: connection)
        }
        let chars = E2E.chars(clip.text)
        _ = try? Store.update { $0.lastClip = LastClip(sent: false, from: clip.from, fromApp: clip.fromApp, chars: chars, at: clip.at) }
        let from = clip.from.map { "From \($0). " } ?? ""
        let detail = written ? "\(from)Ready to paste." : "\(from)It couldn't go on the clipboard: try Receive again."
        return ClipOutcome(title: "Received \(Labels.chars(chars))", detail: detail, text: written ? clip.text : nil, from: clip.from)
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
        case .decrypt:
            if Store.load().setup?.isCloud == true { return "The clip couldn't be decrypted. It was sent with a different key." }
            return "The clip couldn't be decrypted. It was sent with a different secret."
        case .unreadable: return "A clip couldn't be read. The device that sent it may need an update."
        case .tooOld: return "This version of Cross Copy Paste is too old for the server. Open it to update."
        case .suspended(let text), .message(let text): return text
        }
    }
}

extension AppError {
    /// The headline; on the Cloud a removed device was signed out, and a clip
    /// that can't be decrypted had another key.
    func title(cloud: Bool) -> String {
        guard cloud else { return title }
        switch self {
        case .revoked: return "This \(ThisDevice.name) was signed out"
        case .decrypt: return "The clip couldn't be decrypted"
        default: return title
        }
    }

    /// What it means and what to do, worded for the Cloud too.
    func detail(cloud: Bool) -> String? {
        guard cloud else { return detail }
        switch self {
        case .revoked: return "It was removed in the web app, or your password was reset. Sign in again to keep using it."
        case .decrypt: return "It was sent with a different key. If your password was reset, sign in again on the device that sent it."
        default: return detail
        }
    }
}

enum Pasteboard {
    /// Puts text on the clipboard. `localOnly` keeps it off Universal
    /// Clipboard, and on the Mac also marks it private, so clipboard managers
    /// skip it. False if the system refused (the Mac's can).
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
        if localOnly {
            // On this Mac only: not offered to your other Apple devices.
            pasteboard.prepareForNewContents(with: .currentHostOnly)
        } else {
            pasteboard.clearContents()
        }
        let ok = pasteboard.setString(text, forType: .string)
        if localOnly {
            // The nspasteboard.org markers clipboard managers honour.
            pasteboard.setData(Data(), forType: NSPasteboard.PasteboardType("org.nspasteboard.ConcealedType"))
        }
        return ok
        #endif
    }
}
