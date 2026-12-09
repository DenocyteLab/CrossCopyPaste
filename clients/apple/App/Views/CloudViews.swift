import CrossCopyPasteCore
import Observation
import SwiftUI
import UIKit

/// The screens of Cross Copy Paste Cloud: the welcome, signing in, and
/// creating an account in three steps (email, the emailed code, a password),
/// as designed on the canvas's "Apps (Cloud)" page.
enum CloudRoute: Hashable {
    case signIn
    /// A passkey signed in but can't unlock the clips: the password, once.
    case unlock(PasskeyUnlock)
    case signUpEmail
    case signUpCode
    case signUpPassword
}

/// What creating an account has so far, across its three screens.
@MainActor
@Observable
final class SignUpFlow {
    var email = ""
    var code = ""
    /// What the codes for `email` work with: the server's answer to asking
    /// for one, sent again with each new code so the earlier ones still work.
    /// Kept here, so switching to Mail and back keeps it too.
    var attempt = ""
    /// When "Send a new one" may be asked for.
    var resendAt = Date.distantPast
    var emailError: String?
    var codeError: String?
}

/// First run: the Cloud, with your own server as the other way.
struct CloudWelcomeView: View {
    @Environment(AppModel.self) private var model
    @State private var path: [CloudRoute]
    @State private var flow = SignUpFlow()
    @State private var resumed = false

    /// `signIn`: open on Sign In (from a self-hosted Home), with the welcome
    /// and Create Account a step back.
    init(signIn: Bool = false) {
        _path = State(initialValue: signIn ? [.signIn] : [])
    }

    var body: some View {
        NavigationStack(path: $path) {
            ScrollView {
                VStack(spacing: 16) {
                    VStack(spacing: 0) {
                        AppIconTile(size: 80)
                        Text("Cross Copy Paste")
                            .font(.system(size: 30, weight: .bold))
                            .multilineTextAlignment(.center)
                            .padding(.top, 16)
                            .accessibilityAddTraits(.isHeader)
                        Text("Your clipboard, on every device")
                            .foregroundStyle(Color.brandSecondary)
                            .padding(.top, 4)
                    }
                    .padding(.top, 8)
                    features
                    PremiumCard(premium: model.state.plans.premium)
                    // Which version this is (handy when something doesn't work), and
                    // the credits and privacy policy, before anyone signs up.
                    HStack(spacing: 0) {
                        Text("Version \(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "") ·")
                        Link(destination: CloudActions.page("/credits")) {
                            Text("Credits")
                                .padding(.horizontal, 4)
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        Text("·").accessibilityHidden(true)
                        Link(destination: CloudActions.page("/privacy")) {
                            Text("Privacy")
                                .padding(.horizontal, 4)
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                        }
                    }
                    .font(.footnote)
                    .foregroundStyle(Color.brandSecondary)
                    .tint(Color.brandSecondary)
                }
                .padding(.horizontal, 20)
                .padding(.bottom, 16)
            }
            .safeAreaInset(edge: .bottom) {
                VStack(spacing: 12) {
                    Button("Create Account") { path.append(.signUpEmail) }
                        .buttonStyle(CapsuleButtonStyle())
                    Button("Sign In") { path.append(.signIn) }
                        .buttonStyle(CapsuleButtonStyle(filled: false))
                    OwnServerLink()
                }
                .padding(.horizontal, 20)
                .padding(.top, 8)
                .background(Color.brandBackground)
            }
            .background(Color.brandBackground.ignoresSafeArea())
            .toolbar(.hidden, for: .navigationBar)
            .navigationDestination(for: CloudRoute.self) { route in
                switch route {
                case .signIn: SignInView(path: $path)
                case .unlock(let pending): PasskeyUnlockView(pending: pending)
                case .signUpEmail: SignUpEmailView(path: $path, flow: flow)
                case .signUpCode: SignUpCodeView(path: $path, flow: flow)
                case .signUpPassword: SignUpPasswordView(path: $path, flow: flow)
                }
            }
            .task { await model.loadPlans() }
        }
        .tint(Color.brandAccentText)
        .onAppear {
            // Closed while asking for the password after a passkey: ask again,
            // to unlock or sign out.
            guard !resumed else { return }
            resumed = true
            if let pending = model.state.passkeyUnlock { path = [.signIn, .unlock(pending)] }
        }
    }

    private var features: some View {
        VStack(spacing: 8) {
            VStack(spacing: 0) {
                FeatureRow(icon: "arrow.up", tint: Color.brandAccent, title: "Copy Here, Paste There", detail: "Send it to your other devices.")
                RowDivider(inset: 58)
                FeatureRow(icon: "lock.fill", tint: Color(light: 0xFDD24A, dark: 0xFDD24A), title: "Encrypted on Your Devices", detail: "Nobody else can read your clips.")
            }
            .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
            // Quietly: the free plan (0 is no limit).
            if model.state.plans.free.devices > 0 {
                Text("Free to use on up to \(model.state.plans.free.devices) devices.")
                    .font(.footnote)
                    .foregroundStyle(Color.brandAccentText)
                    .frame(maxWidth: .infinity)
            }
        }
    }
}

private struct FeatureRow: View {
    let icon: String
    let tint: Color
    let title: String
    let detail: String

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Color.brandOnAccent)
                .frame(width: 30, height: 30)
                .background(tint, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(title).fontWeight(.semibold)
                Text(detail).font(.subheadline).foregroundStyle(Color.brandSecondary)
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .accessibilityElement(children: .combine)
    }
}

/// "Self-Hosting? Use Your Own Server": the setup code steps.
private struct OwnServerLink: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        Button("Self-Hosting? Use Your Own Server") { model.useOwnServer() }
            .font(.subheadline)
            .frame(minHeight: 44)
    }
}

/// What Premium gives: on the welcome, and on Home while on the free plan
/// (with Go Premium). The amounts come from the server.
struct PremiumCard: View {
    let premium: Limits
    var goPremium: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(spacing: 12) {
                Image(systemName: "star")
                    .font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(Color.brandOnAccent)
                    .frame(width: 36, height: 36)
                    .background(Color.brandAccent, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 1) {
                    Text("Premium").font(.headline).accessibilityAddTraits(.isHeader)
                    Text("One-Time Payment. No Subscription.").font(.subheadline).foregroundStyle(Color.brandAccentText)
                }
            }
            VStack(alignment: .leading, spacing: 10) {
                item("text.alignleft", Text("\(Text(Self.capitalized(Words.clip(premium.clipBytes))).fontWeight(.semibold)) a clip, \(Words.pages(premium.clipBytes))"))
                item("laptopcomputer.and.iphone", Text("Up to \(premium.devices) devices").fontWeight(.semibold))
                item("checkmark", Text("\(Text("One purchase").fontWeight(.semibold)) covers all your devices: iPhone, iPad, Android, Mac, Windows, Linux and the web"))
            }
            if let goPremium {
                Button(action: goPremium) {
                    Label("Go Premium", systemImage: "star")
                }
                .buttonStyle(CapsuleButtonStyle())
                .padding(.top, 2)
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            LinearGradient(colors: [Color(light: 0xFFF0C4, dark: 0x3B2A0D), Color(light: 0xFFFFFF, dark: 0x1C1813)], startPoint: .topLeading, endPoint: .bottomTrailing),
            in: RoundedRectangle(cornerRadius: 22, style: .continuous)
        )
        .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).strokeBorder(Color.brandAccent.opacity(0.4), lineWidth: 0.5))
    }

    private func item(_ icon: String, _ text: Text) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: icon)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Color.brandAccentText)
                .frame(width: 20)
                .accessibilityHidden(true)
            text.font(.subheadline).fixedSize(horizontal: false, vertical: true)
        }
    }

    static func capitalized(_ s: String) -> String {
        s.prefix(1).uppercased() + s.dropFirst()
    }
}

/// Go Premium, until buying opens (purchases come with the stores).
struct PremiumSoon: ViewModifier {
    @Binding var shown: Bool

    func body(content: Content) -> some View {
        content.alert("Premium", isPresented: $shown) {
            Button("OK", role: .cancel) {}
        } message: {
            Text("Buying Premium in the app opens soon. It's a one-time payment, with no subscription, and one purchase covers all your devices.")
        }
    }
}

// MARK: - Signing in

private struct SignInView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL
    @Binding var path: [CloudRoute]
    @State private var email = ""
    @State private var password = ""
    @State private var busy = false
    @State private var passkeyBusy = false
    @State private var error: String?
    @State private var full: PlanFull?
    @FocusState private var focus: Field?

    private enum Field { case email, password }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text("To Cross Copy Paste Cloud.")
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 4)
                VStack(spacing: 0) {
                    FormRow(label: "Email") {
                        TextField("you@example.com", text: $email)
                            .textContentType(.username)
                            .keyboardType(.emailAddress)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .submitLabel(.next)
                            .focused($focus, equals: .email)
                            .onSubmit { focus = .password }
                    }
                    RowDivider()
                    FormRow(label: "Password") {
                        PasswordField(text: $password, content: .password)
                            .submitLabel(.go)
                            .focused($focus, equals: .password)
                            .onSubmit(signIn)
                    }
                }
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                Button {
                    openURL(CloudActions.page("/reset"))
                } label: {
                    Label("Forgot Password?", systemImage: "arrow.up.right.square").labelStyle(TrailingIconLabel())
                }
                .font(.subheadline)
                .padding(.horizontal, 16)
                .frame(minHeight: 44)
                Text("Your password never leaves this iPhone. Passwords and iCloud Keychain can fill it in.")
                    .font(.footnote)
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 16)
                if let error {
                    ErrorText(error)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 4)
        }
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 10) {
                Button(busy ? "Signing In…" : "Sign In", action: signIn)
                    .buttonStyle(CapsuleButtonStyle())
                    .disabled(busy || passkeyBusy)
                if PasskeyRequest.available {
                    OrDivider()
                    Button(action: signInWithPasskey) {
                        Label(passkeyBusy ? "Signing In…" : "Sign In with a Passkey", systemImage: "key")
                    }
                    .buttonStyle(PasskeyButtonStyle())
                    .disabled(busy || passkeyBusy)
                }
                HStack(spacing: 4) {
                    Text("New here?").foregroundStyle(Color.brandSecondary)
                    Button("Create Account") { path = [.signUpEmail] }
                }
                .font(.subheadline)
                OwnServerLink()
            }
            .padding(.horizontal, 16)
            .padding(.top, 8)
            .background(Color.brandBackground)
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Sign In")
        .navigationBarTitleDisplayMode(.large)
        .sheet(item: $full) { PlanFullSheet(full: $0) }
        .onAppear { if email.isEmpty { focus = .email } }
    }

    /// Apple's passkey sheet, then the Cloud: signed in, or the password once.
    private func signInWithPasskey() {
        passkeyBusy = true
        error = nil
        focus = nil
        Task {
            defer { passkeyBusy = false }
            do {
                switch try await CloudActions.signInWithPasskey() {
                case .signedIn(let state): model.signedIn(state)
                case .unlock(let pending): path.append(.unlock(pending))
                }
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch CloudError.planFull(let plan, let limit, let devices) {
                full = PlanFull(plan: plan, limit: limit, devices: devices, premium: model.state.plans.premium)
            } catch {
                self.error = describe(error)
            }
        }
    }

    private func signIn() {
        let address = email.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !address.isEmpty else { return error = "Enter your email address." }
        guard !password.isEmpty else { return error = "Enter your password." }
        busy = true
        error = nil
        focus = nil
        Task {
            defer { busy = false }
            do {
                model.signedIn(try await CloudActions.signIn(email: address, password: password))
            } catch CloudError.planFull(let plan, let limit, let devices) {
                full = PlanFull(plan: plan, limit: limit, devices: devices, premium: model.state.plans.premium)
            } catch {
                self.error = describe(error)
            }
        }
    }
}

/// "Unlock Your Clips": a passkey without PRF signed in, and the password
/// opens the clips, once. Sign Out goes back, freeing this iPhone's place.
/// Until one of them, it shows again when the app opens (AppState.passkeyUnlock).
private struct PasskeyUnlockView: View {
    let pending: PasskeyUnlock
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text(pending.email)
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 4)
                Text("Your passkey signed you in, but it can’t unlock your clips. Enter your password once on this iPhone.")
                    .padding(.horizontal, 4)
                    .fixedSize(horizontal: false, vertical: true)
                FormRow(label: "Password") {
                    PasswordField(text: $password, content: .password)
                        .submitLabel(.go)
                        .focused($focused)
                        .onSubmit(unlock)
                }
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                Button {
                    openURL(CloudActions.page("/reset"))
                } label: {
                    Label("Forgot Password?", systemImage: "arrow.up.right.square").labelStyle(TrailingIconLabel())
                }
                .font(.subheadline)
                .padding(.horizontal, 16)
                .frame(minHeight: 44)
                Text("Your password never leaves this iPhone. After this, your passkey unlocks your clips here by itself.")
                    .font(.footnote)
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 16)
                if let error {
                    ErrorText(error)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 4)
        }
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 10) {
                Button(busy ? "Unlocking…" : "Unlock", action: unlock)
                    .buttonStyle(CapsuleButtonStyle())
                    .disabled(busy)
                Button("Sign Out") {
                    CloudActions.leaveUnlock(pending)
                    model.reload()
                    dismiss()
                }
                .frame(minHeight: 44)
                .disabled(busy)
            }
            .padding(.horizontal, 16)
            .padding(.top, 8)
            .background(Color.brandBackground)
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Unlock Your Clips")
        .navigationBarTitleDisplayMode(.large)
        .navigationBarBackButtonHidden(true)
        .onAppear { focused = true }
    }

    private func unlock() {
        guard !password.isEmpty else { return error = "Enter your password." }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                model.signedIn(try await CloudActions.unlock(pending, password: password))
            } catch {
                self.error = describe(error)
            }
        }
    }
}

/// "or", between signing in with the password and with a passkey.
private struct OrDivider: View {
    var body: some View {
        HStack(spacing: 12) {
            line
            Text("or").font(.subheadline).foregroundStyle(Color.brandSecondary)
            line
        }
        .accessibilityHidden(true)
    }

    private var line: some View {
        Rectangle().fill(Color(light: 0xEADFCB, dark: 0x3A3020)).frame(height: 0.5)
    }
}

/// Sign In with a Passkey: a card-coloured capsule with a hairline, quieter than Sign In.
private struct PasskeyButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.headline)
            .frame(maxWidth: .infinity, minHeight: 52)
            .foregroundStyle(Color.brandText)
            .background(Capsule().fill(Color.brandCard))
            .overlay(Capsule().strokeBorder(Color(light: 0xEADFCB, dark: 0x3A3020), lineWidth: 1))
            .contentShape(Capsule())
            .opacity(configuration.isPressed ? 0.75 : 1)
    }
}

/// Signing in on a full plan.
struct PlanFull: Identifiable {
    let id = UUID()
    let plan: String
    let limit: Int
    let devices: [AccountDevice]
    let premium: Limits?
}

/// "Room for 3 Devices": which devices fill the plan, Go Premium, and
/// Manage Devices (on crosscopypaste.com).
private struct PlanFullSheet: View {
    let full: PlanFull
    @Environment(\.openURL) private var openURL
    @State private var premiumSoon = false

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Room for \(full.limit) Devices")
                .font(.title2.bold())
                .padding(.top, 24)
                .accessibilityAddTraits(.isHeader)
            Text(text)
                .foregroundStyle(Color.brandSecondary)
                .fixedSize(horizontal: false, vertical: true)
            if !full.devices.isEmpty {
                VStack(spacing: 0) {
                    ForEach(Array(full.devices.enumerated()), id: \.element.id) { index, device in
                        if index > 0 { RowDivider(inset: 0) }
                        HStack(spacing: 12) {
                            Image(systemName: Self.symbol(device.app)).foregroundStyle(Color.brandSecondary).frame(width: 22).accessibilityHidden(true)
                            Text(device.name).lineLimit(1)
                            Spacer(minLength: 8)
                            if let seen = device.lastSeen {
                                Text(Labels.ago(seen)).font(.subheadline).foregroundStyle(Color.brandSecondary)
                            }
                        }
                        .frame(minHeight: 46)
                        .accessibilityElement(children: .combine)
                    }
                }
                .padding(.horizontal, 14)
                .background(Color.brandField, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
            Spacer(minLength: 0)
            VStack(spacing: 10) {
                if full.plan != "premium" {
                    Button { premiumSoon = true } label: { Label("Go Premium", systemImage: "star") }
                        .buttonStyle(CapsuleButtonStyle())
                }
                Button { openURL(CloudActions.page("/app")) } label: { Label("Manage Devices", systemImage: "arrow.up.right.square") }
                    .buttonStyle(CapsuleButtonStyle(filled: false))
            }
        }
        .padding(.horizontal, 20)
        .padding(.bottom, 12)
        .background(Color.brandCard.ignoresSafeArea())
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .modifier(PremiumSoon(shown: $premiumSoon))
    }

    private var text: String {
        if full.plan == "premium" {
            return "Premium has room for \(full.limit) devices, and they're all in use. Remove one you don't use any more."
        }
        let premium = full.premium.map { " for up to \($0.devices) devices" } ?? ""
        return "Your free plan has room for \(full.limit) devices, and they're all in use. Remove one you don't use any more, or go Premium\(premium)."
    }

    static func symbol(_ app: String?) -> String {
        switch app.map({ String($0.prefix { $0 != "/" }) }) ?? "" {
        case "ios", "android": "iphone"
        case "macos": "laptopcomputer"
        default: "desktopcomputer"
        }
    }
}

// MARK: - Creating an account

private struct SignUpEmailView: View {
    @Binding var path: [CloudRoute]
    let flow: SignUpFlow
    @State private var email = ""
    @State private var busy = false
    @FocusState private var focused: Bool

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Steps(current: 1)
                Text("What's your email? A 6-digit code is sent there, to check it's yours.")
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 4)
                    .fixedSize(horizontal: false, vertical: true)
                FormRow(label: "Email") {
                    TextField("you@example.com", text: $email)
                        .textContentType(.emailAddress)
                        .keyboardType(.emailAddress)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.continue)
                        .focused($focused)
                        .onSubmit(sendCode)
                }
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                if let error = flow.emailError {
                    ErrorText(error)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 4)
        }
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 10) {
                Button(busy ? "Sending…" : "Continue", action: sendCode)
                    .buttonStyle(CapsuleButtonStyle())
                    .disabled(busy)
                HStack(spacing: 4) {
                    Text("Have an account?").foregroundStyle(Color.brandSecondary)
                    Button("Sign In") { path = [.signIn] }
                }
                .font(.subheadline)
                .frame(minHeight: 44)
            }
            .padding(.horizontal, 16)
            .padding(.top, 8)
            .background(Color.brandBackground)
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Create Account")
        .navigationBarTitleDisplayMode(.large)
        .onAppear {
            if email.isEmpty { email = flow.email }
            focused = true
        }
    }

    private func sendCode() {
        let address = email.trimmingCharacters(in: .whitespacesAndNewlines)
        guard address.contains("@") else { return flow.emailError = "Enter your email address." }
        busy = true
        flow.emailError = nil
        Task {
            defer { busy = false }
            do {
                // The same address again keeps its code, and so its attempt.
                let attempt = try await CloudActions.startSignUp(email: address, attempt: address == flow.email ? flow.attempt : nil)
                if address != flow.email { flow.code = "" }
                flow.email = address
                flow.attempt = attempt
                flow.codeError = nil
                flow.resendAt = Date().addingTimeInterval(60)
                path.append(.signUpCode)
            } catch {
                flow.emailError = describe(error)
            }
        }
    }
}

private struct SignUpCodeView: View {
    @Binding var path: [CloudRoute]
    @Bindable var flow: SignUpFlow
    @State private var resending = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                Text("Enter the 6-digit code sent to \(flow.email).")
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 4)
                    .fixedSize(horizontal: false, vertical: true)
                Steps(current: 2)
                CodeBoxes(code: $flow.code)
                    .frame(maxWidth: .infinity)
                    .onChange(of: flow.code) { _, code in
                        if code.count == 6 { flow.codeError = nil }
                    }
                VStack(spacing: 4) {
                    Text("It works for 15 minutes.")
                    TimelineView(.periodic(from: .now, by: 1)) { context in
                        let left = flow.resendAt.timeIntervalSince(context.date)
                        if left > 0 {
                            Text("No email? Send a new one in \(Self.clock(left))")
                        } else {
                            Button(resending ? "Sending…" : "Send a New Code", action: resend).disabled(resending)
                        }
                    }
                }
                .font(.subheadline)
                .foregroundStyle(Color.brandSecondary)
                .frame(maxWidth: .infinity)
                if let error = flow.codeError {
                    ErrorText(error)
                }
                Button("Use a Different Address") { path.removeLast() }
                    .font(.subheadline)
                    .frame(maxWidth: .infinity, minHeight: 44)
            }
            .padding(.horizontal, 16)
            .padding(.top, 4)
        }
        .safeAreaInset(edge: .bottom) {
            Button("Continue") {
                guard flow.code.count == 6 else { return flow.codeError = "Enter all 6 digits from the email." }
                path.append(.signUpPassword)
            }
            .buttonStyle(CapsuleButtonStyle())
            .padding(.horizontal, 16)
            .padding(.top, 8)
            .background(Color.brandBackground)
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Check Your Email")
        .navigationBarTitleDisplayMode(.large)
    }

    private func resend() {
        resending = true
        Task {
            defer { resending = false }
            do {
                flow.attempt = try await CloudActions.startSignUp(email: flow.email, attempt: flow.attempt)
                flow.resendAt = Date().addingTimeInterval(60)
                flow.codeError = nil
            } catch {
                flow.codeError = describe(error)
            }
        }
    }

    static func clock(_ seconds: TimeInterval) -> String {
        let s = Int(seconds.rounded(.up))
        return String(format: "%d:%02d", s / 60, s % 60)
    }
}

private struct SignUpPasswordView: View {
    @Environment(AppModel.self) private var model
    @Binding var path: [CloudRoute]
    let flow: SignUpFlow
    @State private var password = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text("For \(flow.email)")
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 4)
                Steps(current: 3)
                FormRow(label: "Password") {
                    PasswordField(text: $password, content: .newPassword)
                        .submitLabel(.done)
                        .focused($focused)
                        .onSubmit(create)
                }
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                RulesView(rules: PasswordRules(password))
                    .padding(.horizontal, 4)
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "key").foregroundStyle(Color.brandAccentText).accessibilityHidden(true)
                    Text("\(Text("Keep it somewhere safe,").fontWeight(.semibold)) like a password manager. Only your password opens the key to your clips, so nobody can recover it. Forget it, and a reset by email makes a new key: your devices sign in again.")
                        .fixedSize(horizontal: false, vertical: true)
                }
                .font(.subheadline)
                .padding(.horizontal, 16)
                .padding(.vertical, 14)
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                if let error {
                    ErrorText(error)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 4)
        }
        .safeAreaInset(edge: .bottom) {
            Button(busy ? "Creating Your Account…" : "Create Account", action: create)
                .buttonStyle(CapsuleButtonStyle())
                .disabled(busy)
                .padding(.horizontal, 16)
                .padding(.top, 8)
                .background(Color.brandBackground)
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Choose a Password")
        .navigationBarTitleDisplayMode(.large)
        .onAppear { focused = true }
    }

    private func create() {
        guard PasswordRules(password).ok else { return error = "Your password needs all four of the above." }
        busy = true
        error = nil
        focused = false
        Task {
            defer { busy = false }
            do {
                model.signedIn(try await CloudActions.finishSignUp(email: flow.email, attempt: flow.attempt, code: flow.code, password: password))
            } catch CloudError.badCode(let message) {
                flow.codeError = message
                path.removeLast()
            } catch CloudError.exists(let message) {
                flow.emailError = message
                path = [.signUpEmail]
            } catch {
                self.error = describe(error)
            }
        }
    }
}

// MARK: - Pieces

/// "● ● ━ Step 2 of 3"
private struct Steps: View {
    let current: Int

    var body: some View {
        HStack(spacing: 10) {
            HStack(spacing: 5) {
                ForEach(1 ... 3, id: \.self) { i in
                    Capsule()
                        .fill(i <= current ? Color.brandAccent : Color(light: 0xF0E0BE, dark: 0x3A3020))
                        .frame(width: i == current ? 22 : 8, height: 8)
                }
            }
            .accessibilityHidden(true)
            Text("Step \(current) of 3").font(.footnote.weight(.semibold)).foregroundStyle(Color.brandSecondary)
        }
        .padding(.horizontal, 4)
    }
}

/// A row of a form: its label, then the field.
struct FormRow<Field: View>: View {
    let label: String
    @ViewBuilder let field: Field

    var body: some View {
        HStack(spacing: 8) {
            Text(label).frame(width: 84, alignment: .leading)
            field
        }
        .padding(.horizontal, 16)
        .frame(minHeight: 50)
    }
}

/// A password, hidden unless the eye is tapped.
struct PasswordField: View {
    @Binding var text: String
    let content: UITextContentType
    @State private var shown = false

    var body: some View {
        HStack(spacing: 8) {
            Group {
                if shown {
                    TextField("Required", text: $text)
                } else {
                    SecureField("Required", text: $text)
                }
            }
            .textContentType(content)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            Button {
                shown.toggle()
            } label: {
                Image(systemName: shown ? "eye.slash" : "eye")
            }
            .buttonStyle(.plain)
            .foregroundStyle(Color.brandSecondary)
            .frame(minWidth: 32, minHeight: 44)
            .accessibilityLabel(shown ? "Hide Password" : "Show Password")
        }
    }
}

/// Six boxes drawn from one hidden field, so typing, pasting and the
/// keyboard's "From Mail" suggestion all just work.
private struct CodeBoxes: View {
    @Binding var code: String
    @FocusState private var focused: Bool

    var body: some View {
        ZStack {
            HStack(spacing: 8) {
                ForEach(0 ..< 6, id: \.self) { i in
                    if i == 3 {
                        Capsule().fill(Color(light: 0xF0E0BE, dark: 0x3A3020)).frame(width: 10, height: 2)
                    }
                    let digit = i < code.count ? String(code[code.index(code.startIndex, offsetBy: i)]) : ""
                    Text(digit)
                        .font(.system(size: 26, weight: .semibold))
                        .frame(width: 44, height: 56)
                        .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(focused && i == min(code.count, 5) ? Color.brandAccent : Color(light: 0xEADFCB, dark: 0x3A3020), lineWidth: focused && i == min(code.count, 5) ? 2 : 1)
                        )
                }
            }
            .accessibilityHidden(true)
            TextField("", text: $code)
                .keyboardType(.numberPad)
                .textContentType(.oneTimeCode)
                .focused($focused)
                .foregroundStyle(.clear)
                .tint(.clear)
                .opacity(0.02)
                .accessibilityLabel("6-digit code from the email")
                .onChange(of: code) { _, new in
                    let digits = String(new.filter(\.isNumber).prefix(6))
                    if digits != new { code = digits }
                }
        }
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
        .onAppear { focused = true }
    }
}

/// The password's rules, ticking off as they're met; `bar` adds how many are.
struct RulesView: View {
    let rules: PasswordRules
    var bar = true

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if bar {
                HStack(spacing: 6) {
                    ForEach(0 ..< 4, id: \.self) { i in
                        Capsule().fill(i < rules.met ? Color.brandAccent : Color(light: 0xF0E0BE, dark: 0x3A3020)).frame(height: 6)
                    }
                }
                .accessibilityHidden(true)
            }
            LazyVGrid(columns: [GridItem(.flexible(), alignment: .leading), GridItem(.flexible(), alignment: .leading)], spacing: 8) {
                ForEach(rules.list, id: \.label) { rule in
                    HStack(spacing: 8) {
                        Image(systemName: rule.met ? "checkmark.circle.fill" : "circle")
                            .foregroundStyle(rule.met ? Color.brandOk : Color.brandSecondary)
                            .accessibilityHidden(true)
                        Text(rule.label).font(.footnote).foregroundStyle(rule.met ? Color.brandText : Color.brandSecondary)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityValue(rule.met ? "Done" : "Not yet")
                }
            }
        }
    }
}

struct ErrorText: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text)
            .font(.subheadline)
            .foregroundStyle(Color.brandBad)
            .padding(.horizontal, 16)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// "Forgot Password? ↗": the icon after the text.
struct TrailingIconLabel: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 5) {
            configuration.title
            configuration.icon.font(.footnote)
        }
    }
}

func describe(_ error: Error) -> String {
    (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
}
