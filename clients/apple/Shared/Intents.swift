import AppIntents
import CrossCopyPasteCore
import UIKit

/// A failure, worded for Shortcuts and Control Center.
struct ClipIntentError: Error, CustomLocalizedStringResourceConvertible {
    let message: String
    var localizedStringResource: LocalizedStringResource { "\(message)" }

    init(_ error: Error) {
        message = ClipActions.shortError(error)
    }
}

/// Tells the app what an intent that opened it did, so it can say so.
enum ClipEvents {
    static let name = Notification.Name("CrossCopyPaste.clipEvent")

    static func post(_ result: Result<ClipOutcome, Error>) {
        NotificationCenter.default.post(name: name, object: nil, userInfo: ["result": result])
    }
}

/// "Receive Clip" in Shortcuts: the latest clip onto the clipboard, without
/// opening the app, for Back Tap and your own shortcuts. It also returns the
/// text.
struct ReceiveClipIntent: AppIntent {
    static let title: LocalizedStringResource = "Receive Clip"
    static let description = IntentDescription("Puts the latest clip from your devices on the clipboard, and returns it.")

    func perform() async throws -> some IntentResult & ReturnsValue<String> & ProvidesDialog {
        do {
            let outcome = try await ClipActions.receive()
            // "Received 87 characters. From Pixel 9.": in the background, iOS
            // may not let the clipboard change, so the shortcut gets the text.
            let said = outcome.text == nil ? outcome.sentence : "\(outcome.title).\(outcome.from.map { " From \($0)." } ?? "")"
            return .result(value: outcome.text ?? "", dialog: "\(said)")
        } catch {
            throw ClipIntentError(error)
        }
    }
}

/// "Receive Clip" in Control Center and on the Action button. A control runs
/// in the widget extension, where iOS doesn't let it change the clipboard, so
/// this one opens the app for a moment (like Send Clipboard) and receives
/// there. The app shows how it went.
struct ReceiveClipControlIntent: AppIntent {
    static let title: LocalizedStringResource = "Receive Clip"
    static let description = IntentDescription("Puts the latest clip from your devices on the clipboard.")
    static let openAppWhenRun = true
    // Shortcuts has ReceiveClipIntent, which doesn't open the app.
    static let isDiscoverable = false

    @MainActor
    func perform() async throws -> some IntentResult {
        do {
            ClipEvents.post(.success(try await ClipActions.receive()))
        } catch {
            ClipEvents.post(.failure(error))
        }
        return .result()
    }
}

/// "Send Clipboard". Only the app in front can read the clipboard, so this
/// opens it for a moment.
struct SendClipboardIntent: AppIntent {
    static let title: LocalizedStringResource = "Send Clipboard"
    static let description = IntentDescription("Encrypts what's on the clipboard and sends it to your devices.")
    static let openAppWhenRun = true

    @MainActor
    func perform() async throws -> some IntentResult & ProvidesDialog {
        guard let text = UIPasteboard.general.string, !text.isEmpty else {
            let error = AppError.message("The clipboard doesn't contain any text.")
            ClipEvents.post(.failure(error))
            throw ClipIntentError(error)
        }
        do {
            let outcome = try await ClipActions.send(text)
            ClipEvents.post(.success(outcome))
            return .result(dialog: "\(outcome.sentence)")
        } catch {
            ClipEvents.post(.failure(error))
            throw ClipIntentError(error)
        }
    }
}

/// "Send Text": for shortcuts that make the text themselves (Get Clipboard,
/// Ask for Input, anything).
struct SendTextIntent: AppIntent {
    static let title: LocalizedStringResource = "Send Text"
    static let description = IntentDescription("Encrypts the text and sends it to your devices.")

    @Parameter(title: "Text", inputOptions: String.IntentInputOptions(multiline: true))
    var text: String

    static var parameterSummary: some ParameterSummary {
        Summary("Send \(\.$text) to your devices")
    }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        do {
            let outcome = try await ClipActions.send(text)
            return .result(dialog: "\(outcome.sentence)")
        } catch {
            throw ClipIntentError(error)
        }
    }
}
