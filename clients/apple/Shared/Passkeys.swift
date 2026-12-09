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

    /// Asks for a passkey, with PRF: any of the site's, or one of
    /// `options.allowed` (confirming a change). Closing the sheet throws
    /// `PasskeyCancelled`.
    static func ask(_ options: PasskeyOptions) async throws -> PasskeyAnswer {
        let request = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: options.rpId)
            .createCredentialAssertionRequest(challenge: options.challenge)
        request.userVerificationPreference = .required
        request.prf = .inputValues(.init(saltInput1: CloudKeys.prfInput, saltInput2: nil))
        if !options.allowed.isEmpty {
            request.allowedCredentials = options.allowed.map { ASAuthorizationPlatformPublicKeyCredentialDescriptor(credentialID: $0) }
        }
        guard case .assertion(let answer) = try await PasskeyRequest(creating: false, confirming: !options.allowed.isEmpty).run(request) else { throw Self.didntWork }
        return answer
    }

    /// Makes a new passkey for the account, asking for PRF. Some passkeys
    /// give PRF only when signing: then the new one is asked once more, with
    /// a challenge of this device's own, which the Cloud never sees. Without
    /// PRF it signs in, and the password unlocks. Closing the sheet throws
    /// `PasskeyCancelled`.
    static func create(_ options: PasskeyCreation) async throws -> NewPasskey {
        let request = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: options.rpId)
            .createCredentialRegistrationRequest(challenge: options.challenge, name: options.userName, userID: options.userID)
        request.userVerificationPreference = .required
        request.prf = .inputValues(.init(saltInput1: CloudKeys.prfInput, saltInput2: nil))
        guard case .registration(let made, let prfSupported) = try await PasskeyRequest(creating: true, confirming: false).run(request) else { throw Self.didntWork }
        guard made.prf == nil, prfSupported else { return made }
        let again = try? await ask(PasskeyOptions(challenge: CloudKeys.newContentKey(), rpId: options.rpId, allowed: [made.credentialID]))
        return made.with(prf: again?.prf)
    }

    private static let didntWork = AppError.message("The passkey didn’t work. Try again.")

    /// What the sheet gave.
    private enum Got: Sendable {
        case assertion(PasskeyAnswer)
        case registration(NewPasskey, prfSupported: Bool)
    }

    /// Making a passkey, rather than using one; or using one of the
    /// account's own to confirm a change: for what a failure says.
    private let creating: Bool
    private let confirming: Bool
    private var continuation: CheckedContinuation<Got, Error>?
    /// Kept until it answers, and this with it.
    private var controller: ASAuthorizationController?

    private init(creating: Bool, confirming: Bool) {
        self.creating = creating
        self.confirming = confirming
        super.init()
    }

    private func run(_ request: ASAuthorizationRequest) async throws -> Got {
        let controller = ASAuthorizationController(authorizationRequests: [request])
        controller.delegate = self
        controller.presentationContextProvider = self
        self.controller = controller
        return try await withCheckedThrowingContinuation { c in
            continuation = c
            controller.performRequests()
        }
    }

    private func finish(_ result: Result<Got, Error>) {
        continuation?.resume(with: result)
        continuation = nil
        controller = nil
    }

    // Apple calls these on the main thread.

    nonisolated func authorizationController(controller: ASAuthorizationController, didCompleteWithAuthorization authorization: ASAuthorization) {
        MainActor.assumeIsolated {
            switch authorization.credential {
            case let a as ASAuthorizationPlatformPublicKeyCredentialAssertion:
                let prf = a.prf.map { output in output.first.withUnsafeBytes { Data($0) } }
                finish(.success(.assertion(PasskeyAnswer(credentialID: a.credentialID, clientDataJSON: a.rawClientDataJSON,
                                                         authenticatorData: a.rawAuthenticatorData, signature: a.signature,
                                                         userHandle: a.userID, prf: prf))))
            case let r as ASAuthorizationPlatformPublicKeyCredentialRegistration:
                guard let attestation = r.rawAttestationObject else { return finish(.failure(Self.didntWork)) }
                let first: SymmetricKey? = r.prf?.first
                var attachment: String?
                switch r.attachment {
                case .platform: attachment = "platform"
                case .crossPlatform: attachment = "cross-platform"
                @unknown default: attachment = nil
                }
                let made = NewPasskey(credentialID: r.credentialID, clientDataJSON: r.rawClientDataJSON, attestationObject: attestation,
                                      attachment: attachment, prf: first.map { key in key.withUnsafeBytes { Data($0) } })
                finish(.success(.registration(made, prfSupported: r.prf?.isSupported ?? false)))
            default:
                finish(.failure(Self.didntWork))
            }
        }
    }

    nonisolated func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: Error) {
        let code = (error as? ASAuthorizationError)?.code
        MainActor.assumeIsolated {
            switch code {
            case .canceled:
                finish(.failure(PasskeyCancelled()))
            case .notInteractive where confirming:
                finish(.failure(AppError.message("None of your passkeys is on this \(ThisDevice.name). Use your password instead.")))
            case .notInteractive where !creating:
                finish(.failure(AppError.message("There’s no passkey for Cross Copy Paste on this \(ThisDevice.name). Make one at crosscopypaste.com, or use your password.")))
            default:
                finish(.failure(Self.didntWork))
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
