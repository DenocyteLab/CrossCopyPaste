import CrossCopyPasteCore
import LocalAuthentication
import SwiftUI

/// "Unlock a Browser?", after scanning the code a browser shows. The key to the
/// clips goes only if you say so, having checked that both screens show the
/// same number, and only that browser can open it.
struct UnlockSheet: View {
    let unlock: PhoneUnlock
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    /// What asks ("Chrome on Windows"), once the server has said.
    @State private var browser: String?
    @State private var asked: Date = .now
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        ScrollView {
            VStack(spacing: 14) {
                Image(systemName: "lock")
                    .font(.title2)
                    .foregroundStyle(Color.brandAccent)
                    .frame(width: 60, height: 60)
                    .background(Circle().fill(Color.brandChip))
                    .padding(.top, 28)
                    .accessibilityHidden(true)
                Text("Unlock a Browser?")
                    .font(.title2.bold())
                if let browser {
                    Text("Is this the code in your browser?")
                    Text(unlock.number)
                        .font(.system(size: 34, weight: .bold).monospacedDigit())
                        .tracking(3)
                        .padding(.horizontal, 26)
                        .padding(.vertical, 10)
                        .background(RoundedRectangle(cornerRadius: 16, style: .continuous).fill(Color.brandField))
                    Text("\(Text(browser).fontWeight(.semibold).foregroundStyle(Color.brandText)) · asked \(age)\nIt will be able to open your clips.\(locks)")
                        .font(.subheadline)
                        .foregroundStyle(Color.brandSecondary)
                        .multilineTextAlignment(.center)
                } else if error == nil {
                    ProgressView().padding(.vertical, 12)
                }
                if let error {
                    Text(error)
                        .font(.footnote)
                        .foregroundStyle(Color.brandBad)
                        .multilineTextAlignment(.center)
                }
                if browser != nil {
                    Button("No, Not Me") {
                        answer("Not unlocked") { try await $0.refuse(unlock) }
                    }
                    .buttonStyle(CapsuleButtonStyle())
                    .padding(.top, 8)
                    Button {
                        confirmOwner()
                    } label: {
                        if busy { ProgressView() } else { Text("Yes, Unlock") }
                    }
                    .buttonStyle(CapsuleButtonStyle(filled: false, outlined: true))
                } else {
                    Button("Close") { dismiss() }.frame(minHeight: 44)
                }
            }
            .disabled(busy)
            .padding(.horizontal, 20)
            .padding(.bottom, 12)
            .frame(maxWidth: .infinity)
        }
        .scrollBounceBehavior(.basedOnSize)
        .presentationDetents([.fraction(0.65), .large])
        .presentationDragIndicator(.visible)
        .presentationBackground(Color.brandCard)
        .interactiveDismissDisabled(busy)
        .task {
            do {
                let r = try await ClipActions.client(model.state).unlockRequest(unlock)
                asked = .now.addingTimeInterval(-r.age)
                browser = r.browser
            } catch {
                self.error = message(error)
            }
        }
    }

    private var age: String {
        let minutes = Int(Date().timeIntervalSince(asked) / 60)
        return minutes < 1 ? "just now" : "\(minutes) min ago"
    }

    /// "Unlock asks for Face ID or your passcode."; nothing on an iPhone without a passcode.
    private var locks: String {
        let context = LAContext()
        guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: nil) else { return "" }
        return switch context.biometryType {
        case .faceID: "\nUnlock asks for Face ID or your passcode."
        case .touchID: "\nUnlock asks for Touch ID or your passcode."
        default: "\nUnlock asks for your passcode."
        }
    }

    /// Asks for Face ID, Touch ID or the passcode, and unlocks if it's right.
    private func confirmOwner() {
        guard LAContext().canEvaluatePolicy(.deviceOwnerAuthentication, error: nil) else { return send() }
        busy = true
        Task {
            do {
                let context = LAContext()
                let ok = try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "Unlock your clips in a browser")
                busy = false
                if ok { send() }
            } catch let e as LAError where [.userCancel, .appCancel, .systemCancel].contains(e.code) {
                busy = false
            } catch {
                busy = false
                self.error = error.localizedDescription
            }
        }
    }

    private func send() {
        answer("Unlocked", detail: "Check the other screen.") { try await $0.unlock(unlock) }
    }

    private func answer(_ title: String, detail: String? = nil, _ work: @escaping (Client) async throws -> Void) {
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                try await work(ClipActions.client(model.state))
                dismiss()
                model.show(AppModel.Banner(title: title, detail: detail))
            } catch {
                self.error = message(error)
            }
        }
    }

    private func message(_ error: Error) -> String {
        (error as? AppError)?.errorDescription ?? error.localizedDescription
    }
}
