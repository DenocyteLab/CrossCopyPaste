import AuthenticationServices
import CrossCopyPasteCore
import CryptoKit
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// Asking for one of crosscopypaste.com's passkeys with Apple's own sheet
/// (docs/protocol.md, Passkeys): one on this device, or another's. Its PRF
/// output stays here. The site lets the app ask, in its
/// /.well-known/apple-app-site-association, and only the project's own builds
/// may (CCOPY_PASSKEYS, Config/Project.xcconfig). Not in the extensions.
@MainActor
final class PasskeyRequest: NSObject, ASAuthorizationControllerDelegate, ASAuthorizationControllerPresentationContextProviding {
    /// Whether this build may use the site's passkeys.
    static var available: Bool { Bundle.main.object(forInfoDictionaryKey: "CCOPYPasskeys") as? String == "YES" }

    /// Asks for a passkey, with PRF. Closing the sheet throws `PasskeyCancelled`.
    static func ask(_ options: PasskeyOptions) async throws -> PasskeyAnswer {
        try await PasskeyRequest().run(options)
    }

    private var continuation: CheckedContinuation<PasskeyAnswer, Error>?
    /// Kept until it answers, and this with it.
    private var controller: ASAuthorizationController?

    private func run(_ options: PasskeyOptions) async throws -> PasskeyAnswer {
        let request = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: options.rpId)
            .createCredentialAssertionRequest(challenge: options.challenge)
        request.userVerificationPreference = .required
        request.prf = .inputValues(.init(saltInput1: CloudKeys.prfInput, saltInput2: nil))
        let controller = ASAuthorizationController(authorizationRequests: [request])
        controller.delegate = self
        controller.presentationContextProvider = self
        self.controller = controller
        return try await withCheckedThrowingContinuation { c in
            continuation = c
            controller.performRequests()
        }
    }

    private func finish(_ result: Result<PasskeyAnswer, Error>) {
        continuation?.resume(with: result)
        continuation = nil
        controller = nil
    }

    // Apple calls these on the main thread.

    nonisolated func authorizationController(controller: ASAuthorizationController, didCompleteWithAuthorization authorization: ASAuthorization) {
        MainActor.assumeIsolated {
            guard let a = authorization.credential as? ASAuthorizationPlatformPublicKeyCredentialAssertion else {
                return finish(.failure(AppError.message("The passkey didn’t work. Try again.")))
            }
            let prf = a.prf.map { output in output.first.withUnsafeBytes { Data($0) } }
            finish(.success(PasskeyAnswer(credentialID: a.credentialID, clientDataJSON: a.rawClientDataJSON,
                                          authenticatorData: a.rawAuthenticatorData, signature: a.signature,
                                          userHandle: a.userID, prf: prf)))
        }
    }

    nonisolated func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: Error) {
        let code = (error as? ASAuthorizationError)?.code
        MainActor.assumeIsolated {
            switch code {
            case .canceled:
                finish(.failure(PasskeyCancelled()))
            case .notInteractive:
                finish(.failure(AppError.message("There’s no passkey for Cross Copy Paste on this \(ThisDevice.name). Make one at crosscopypaste.com, or use your password.")))
            default:
                finish(.failure(AppError.message("The passkey didn’t work. Try again.")))
            }
        }
    }

    nonisolated func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor {
        MainActor.assumeIsolated {
            #if canImport(UIKit)
            let windows = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap(\.windows)
            return windows.first(where: \.isKeyWindow) ?? windows.first ?? ASPresentationAnchor()
            #else
            return NSApp.keyWindow ?? NSApp.windows.first(where: \.isVisible) ?? ASPresentationAnchor()
            #endif
        }
    }
}

/// The passkey sheet was closed: nothing to say.
struct PasskeyCancelled: Error {}
