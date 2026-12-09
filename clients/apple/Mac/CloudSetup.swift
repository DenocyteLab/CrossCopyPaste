import AppKit
import CrossCopyPasteCore
import SwiftUI

/// The setup window's Cross Copy Paste Cloud steps: signing in, or creating an
/// account (email, the emailed code, a password), as designed on the canvas's
/// "Apps (Cloud)" page. "Use Your Own Server" below switches to a setup code.
struct CloudStep: View {
    @Environment(MacModel.self) private var model
    @Environment(\.openURL) private var openURL

    private enum Step { case signIn, email, code, password, unlock }
    private enum Field { case email, password, code, newPassword }

    @State private var step = Step.signIn
    @State private var email = ""
    @State private var password = ""
    @State private var code = ""
    /// What the codes work with: the server's answer to asking for one, sent
    /// again with a new code so the earlier ones still work. For the address
    /// `attemptFor`.
    @State private var attempt = ""
    @State private var attemptFor = ""
    @State private var newPassword = ""
    @State private var busy = false
    @State private var passkeyBusy = false
    @State private var error: String?
    @State private var full: PlanFullMac?
    @State private var resendAt = Date.distantPast
    @State private var premiumSoon = false
    @FocusState private var focus: Field?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            switch step {
            case .signIn: signIn
            case .email: emailStep
            case .code: codeStep
            case .password: passwordStep
            case .unlock: unlockStep
            }
        }
        // The window was closed while asking for the password: ask again.
        .onAppear { if model.unlocking != nil { step = .unlock } }
        .alert("Premium", isPresented: $premiumSoon) {
            Button("OK", role: .cancel) {}
        } message: {
            Text("Buying Premium in the app opens soon. It's a one-time payment, with no subscription, and one purchase covers all your devices.")
        }
    }

    // MARK: - Signing in

    private var signIn: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Sign In").font(.system(size: 18, weight: .semibold))
            field("Email") {
                TextField("you@example.com", text: $email)
                    .textContentType(.username)
                    .focused($focus, equals: .email)
                    .onSubmit { focus = .password }
            }
            field("Password") {
                SecureField("Required", text: $password)
                    .textContentType(.password)
                    .focused($focus, equals: .password)
                    .onSubmit(signInNow)
            }
            if let full {
                fullPlan(full)
            }
            errorText
            HStack(spacing: 14) {
                Button(busy ? "Signing In…" : "Sign In", action: signInNow)
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy || passkeyBusy)
                    .keyboardShortcut(.defaultAction)
                Button {
                    openURL(CloudActions.page("/reset"))
                } label: {
                    HStack(spacing: 4) {
                        Text("Forgot Password?")
                        Image(systemName: "arrow.up.right.square").font(.system(size: 11))
                    }
                }
                .buttonStyle(.link)
                Spacer()
                HStack(spacing: 4) {
                    Text("New here?").foregroundStyle(.secondary)
                    Button("Create Account") { go(.email) }.buttonStyle(.link)
                }
            }
            if PasskeyRequest.available {
                HStack(spacing: 10) {
                    hairline
                    Text("or").font(.system(size: 12)).foregroundStyle(.secondary)
                    hairline
                }
                .accessibilityHidden(true)
                Button(action: signInWithPasskey) {
                    Label(passkeyBusy ? "Signing In…" : "Sign In with a Passkey", systemImage: "key")
                }
                .buttonStyle(QuietPillButtonStyle())
                .disabled(busy || passkeyBusy)
            }
        }
        .onAppear { focus = .email }
    }

    private var hairline: some View {
        Rectangle().fill(Color.macFieldBorder).frame(height: 1)
    }

    /// Apple's passkey sheet, then the Cloud: signed in, or the password once.
    private func signInWithPasskey() {
        passkeyBusy = true
        error = nil
        full = nil
        Task {
            defer { passkeyBusy = false }
            do {
                switch try await CloudActions.signInWithPasskey() {
                case .signedIn(let state):
                    model.signedIn(state)
                case .unlock(let pending):
                    model.unlocking = pending
                    password = ""
                    step = .unlock
                }
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch CloudError.planFull(let plan, let limit, let devices) {
                full = PlanFullMac(plan: plan, limit: limit, devices: devices)
            } catch {
                self.error = model.message(error)
            }
        }
    }

    // MARK: - A passkey that can't unlock: the password, once

    private var unlockStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Unlock Your Clips").font(.system(size: 18, weight: .semibold))
                Text(model.unlocking?.email ?? "").foregroundStyle(.secondary)
            }
            Text("Your passkey signed you in, but it can’t unlock your clips. Enter your password once on this Mac.")
                .fixedSize(horizontal: false, vertical: true)
            field("Password") {
                SecureField("Required", text: $password)
                    .textContentType(.password)
                    .focused($focus, equals: .password)
                    .onSubmit(unlockNow)
            }
            errorText
            HStack(spacing: 14) {
                Button(busy ? "Unlocking…" : "Unlock", action: unlockNow)
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy)
                    .keyboardShortcut(.defaultAction)
                Button {
                    openURL(CloudActions.page("/reset"))
                } label: {
                    HStack(spacing: 4) {
                        Text("Forgot Password?")
                        Image(systemName: "arrow.up.right.square").font(.system(size: 11))
                    }
                }
                .buttonStyle(.link)
                Spacer()
                Button("Sign Out", action: leaveUnlock).buttonStyle(.link).disabled(busy)
            }
        }
        .onAppear { focus = .password }
    }

    private func unlockNow() {
        guard let pending = model.unlocking else { return go(.signIn) }
        guard !password.isEmpty else { return error = "Enter your password." }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                let state = try await CloudActions.unlock(pending, password: password)
                password = ""
                model.unlocking = nil
                step = .signIn
                model.signedIn(state)
            } catch {
                self.error = model.message(error)
            }
        }
    }

    /// Back to signing in: frees the place the passkey's sign-in took.
    private func leaveUnlock() {
        if let pending = model.unlocking { CloudActions.leaveUnlock(pending) }
        model.unlocking = nil
        password = ""
        go(.signIn)
    }

    private func signInNow() {
        let address = email.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !address.isEmpty else { return error = "Enter your email address." }
        guard !password.isEmpty else { return error = "Enter your password." }
        busy = true
        error = nil
        full = nil
        Task {
            defer { busy = false }
            do {
                model.signedIn(try await CloudActions.signIn(email: address, password: password))
                password = ""
            } catch CloudError.planFull(let plan, let limit, let devices) {
                full = PlanFullMac(plan: plan, limit: limit, devices: devices)
            } catch {
                self.error = model.message(error)
            }
        }
    }

    /// Signing in on a full plan: which devices fill it, and what to do.
    private func fullPlan(_ full: PlanFullMac) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Room for \(full.limit) Devices").font(.system(size: 13, weight: .semibold))
            Text(full.plan == "premium"
                ? "Premium has room for \(full.limit) devices, and they’re all in use. Remove one you don’t use any more."
                : "Your free plan has room for \(full.limit) devices, and they’re all in use. Remove one you don’t use any more, or go Premium.")
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if !full.devices.isEmpty {
                Text(full.devices.map(\.name).joined(separator: " · ")).font(.system(size: 12)).foregroundStyle(.secondary)
            }
            HStack(spacing: 10) {
                if full.plan != "premium" {
                    Button("Go Premium…") { premiumSoon = true }
                }
                Button("Manage Devices…") { openURL(CloudActions.page("/app")) }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 9).fill(Color.brandWarn.opacity(0.12)))
    }

    // MARK: - Creating an account

    private var emailStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            heading("Create an Account", step: 1)
            Text("A 6-digit code is sent to your email, to check it’s yours.").foregroundStyle(.secondary)
            field("Email") {
                TextField("you@example.com", text: $email)
                    .textContentType(.username)
                    .focused($focus, equals: .email)
                    .onSubmit(sendCode)
            }
            errorText
            HStack(spacing: 14) {
                Button(busy ? "Sending…" : "Continue", action: sendCode)
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy)
                    .keyboardShortcut(.defaultAction)
                Button("Back") { go(.signIn) }.buttonStyle(.link)
            }
        }
        .onAppear { focus = .email }
    }

    private func sendCode() {
        let address = email.trimmingCharacters(in: .whitespacesAndNewlines)
        guard address.contains("@") else { return error = "Enter your email address." }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                // The same address again keeps its code, and so its attempt.
                let attempt = try await CloudActions.startSignUp(email: address, attempt: address == attemptFor ? self.attempt : nil)
                if address != attemptFor { code = "" }
                email = address
                self.attempt = attempt
                attemptFor = address
                resendAt = Date().addingTimeInterval(60)
                go(.code)
            } catch {
                self.error = model.message(error)
            }
        }
    }

    private var codeStep: some View {
        VStack(alignment: .leading, spacing: 12) {
            heading("Check Your Email", step: 2)
            (Text("Enter the 6-digit code sent to ") + Text(email).fontWeight(.semibold) + Text(". It works for 15 minutes."))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            field("Code") {
                TextField("123456", text: $code)
                    .font(.system(size: 15, design: .monospaced))
                    .textContentType(.oneTimeCode)
                    .focused($focus, equals: .code)
                    .onSubmit(checkCode)
                    .onChange(of: code) { _, new in
                        let digits = String(new.filter(\.isNumber).prefix(6))
                        if digits != new { code = digits }
                    }
            }
            errorText
            HStack(spacing: 14) {
                Button("Continue", action: checkCode)
                    .buttonStyle(PillButtonStyle())
                    .keyboardShortcut(.defaultAction)
                Button("Use a Different Address") { go(.email) }.buttonStyle(.link)
                Spacer()
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    let left = resendAt.timeIntervalSince(context.date)
                    if left > 0 {
                        Text("New code in \(Int(left.rounded(.up))) s").font(.system(size: 12)).foregroundStyle(.secondary)
                    } else {
                        Button("Send a New Code", action: resend).buttonStyle(.link).disabled(busy)
                    }
                }
            }
            HStack(spacing: 6) {
                Image(systemName: "envelope").foregroundStyle(Color.brandAccentText)
                Text("Not there? Check the spam folder.")
            }
            .font(.system(size: 12))
            .foregroundStyle(.secondary)
        }
        .onAppear { focus = .code }
    }

    private func checkCode() {
        guard code.count == 6 else { return error = "Enter all 6 digits from the email." }
        go(.password)
    }

    private func resend() {
        busy = true
        Task {
            defer { busy = false }
            do {
                attempt = try await CloudActions.startSignUp(email: email, attempt: attempt)
                resendAt = Date().addingTimeInterval(60)
                error = nil
            } catch {
                self.error = model.message(error)
            }
        }
    }

    private var passwordStep: some View {
        let rules = PasswordRules(newPassword)
        return VStack(alignment: .leading, spacing: 12) {
            heading("Choose a Password", step: 3)
            Text("For \(email)").foregroundStyle(.secondary)
            field("Password") {
                SecureField("Required", text: $newPassword)
                    .textContentType(.newPassword)
                    .focused($focus, equals: .newPassword)
                    .onSubmit(createAccount)
            }
            RulesGrid(rules: rules)
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: "key").foregroundStyle(Color.brandAccentText)
                (Text("Keep it somewhere safe,").fontWeight(.semibold)
                    + Text(" like a password manager. Only your password opens the key to your clips, so nobody can recover it. Forget it, and a reset by email makes a new key: your devices sign in again."))
                    .fixedSize(horizontal: false, vertical: true)
            }
            .font(.system(size: 12))
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(RoundedRectangle(cornerRadius: 9).fill(Color.brandChip.opacity(0.6)))
            errorText
            HStack(spacing: 14) {
                Button(busy ? "Creating Your Account…" : "Create Account", action: createAccount)
                    .buttonStyle(PillButtonStyle())
                    .disabled(busy)
                    .keyboardShortcut(.defaultAction)
                Button("Back") { go(.code) }.buttonStyle(.link)
            }
        }
        .onAppear { focus = .newPassword }
    }

    private func createAccount() {
        guard PasswordRules(newPassword).ok else { return error = "Your password needs all four of the above." }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                model.signedIn(try await CloudActions.finishSignUp(email: email, attempt: attempt, code: code, password: newPassword))
                newPassword = ""
                step = .signIn
            } catch CloudError.badCode(let message) {
                go(.code)
                error = message
            } catch CloudError.exists(let message) {
                go(.signIn)
                error = message
            } catch {
                self.error = model.message(error)
            }
        }
    }

    // MARK: - Pieces

    private func go(_ next: Step) {
        error = nil
        full = nil
        step = next
    }

    @ViewBuilder private var errorText: some View {
        if let error {
            Text(error).font(.system(size: 12)).foregroundStyle(Color.brandBad).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func heading(_ title: String, step: Int) -> some View {
        HStack {
            Text(title).font(.system(size: 18, weight: .semibold))
            Spacer()
            Text("Step \(step) of 3").font(.system(size: 12, weight: .semibold)).foregroundStyle(.secondary)
        }
    }

    private func field<Content: View>(_ label: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.system(size: 12, weight: .semibold)).foregroundStyle(.secondary)
            content()
                .textFieldStyle(.plain)
                .padding(.horizontal, 10)
                .frame(height: 32)
                .background(RoundedRectangle(cornerRadius: 8).fill(Color.macField))
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(Color.macFieldBorder))
        }
    }
}

/// Sign In with a Passkey: quieter than Sign In, with a hairline, at Mac size.
private struct QuietPillButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13, weight: .semibold))
            .padding(.horizontal, 18)
            .frame(maxWidth: .infinity)
            .frame(height: 30)
            .background(Capsule().fill(Color.macField))
            .overlay(Capsule().strokeBorder(Color.macFieldBorder))
            .opacity(!enabled ? 0.5 : configuration.isPressed ? 0.8 : 1)
            .contentShape(Capsule())
    }
}

/// Signing in on a full plan.
struct PlanFullMac: Equatable {
    let plan: String
    let limit: Int
    let devices: [AccountDevice]
}

/// The password's rules, ticking off as they're met; `bar` adds how many are.
struct RulesGrid: View {
    let rules: PasswordRules
    var bar = true

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if bar {
                HStack(spacing: 5) {
                    ForEach(0 ..< 4, id: \.self) { i in
                        Capsule().fill(i < rules.met ? Color.brandAccent : Color.macFieldBorder).frame(height: 5)
                    }
                }
                .accessibilityHidden(true)
            }
            Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 6) {
                GridRow {
                    rule(rules.list[0])
                    rule(rules.list[1])
                }
                GridRow {
                    rule(rules.list[2])
                    rule(rules.list[3])
                }
            }
        }
    }

    private func rule(_ rule: PasswordRules.Rule) -> some View {
        HStack(spacing: 6) {
            Image(systemName: rule.met ? "checkmark.circle.fill" : "circle")
                .foregroundStyle(rule.met ? Color.brandOk : Color.secondary)
                .accessibilityHidden(true)
            Text(rule.label).foregroundStyle(rule.met ? Color.primary : Color.secondary)
        }
        .font(.system(size: 12))
        .accessibilityElement(children: .combine)
        .accessibilityValue(rule.met ? "Done" : "Not yet")
    }
}
