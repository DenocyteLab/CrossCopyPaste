import AppKit
import CrossCopyPasteCore
import SwiftUI

/// Settings' Account tab, on the Cloud, as designed on the canvas's "Apps
/// (Cloud)" page: the address, the plan with Go Premium, the password,
/// passkeys, and deleting the account, then the same footer as General. Each
/// change takes the password again, or a passkey, in a sheet. A server of your own has no account, and no tab.
struct AccountSettingsView: View {
    @Environment(MacModel.self) private var model
    @State private var passkeys: [Passkey] = []
    /// The Cloud's time, to say "Used today" by.
    @State private var now = Date()
    @State private var sheet: AccountSheet?
    @State private var removing: Passkey?
    // What just happened, said in its section.
    @State private var passwordChanged = false
    @State private var passkeyAdded = false
    @State private var emailSent = false
    @State private var emailBusy = false
    @State private var emailError: String?
    @State private var passkeyError: String?

    private var account: AccountInfo? { model.state.setup?.account }

    /// A passkey can stand in for the password: this build may use the
    /// site's passkeys, and the account has one.
    private var canUsePasskeys: Bool { PasskeyRequest.available && !passkeys.isEmpty }

    /// Passkeys are on, and there's something to show: one to remove, or a way to add one.
    private var showsPasskeys: Bool { account?.passkeys != false && (PasskeyRequest.available || !passkeys.isEmpty) }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                accountSection
                planSection
                passwordSection
                if showsPasskeys {
                    passkeysSection
                }
                deleteSection
                SettingsFooter()
            }
            .padding(EdgeInsets(top: 20, leading: 24, bottom: 22, trailing: 24))
        }
        .frame(width: 600, height: 700)
        .tint(.brandAccent)
        .task { await load() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            Task { await load() }
        }
        .sheet(item: $sheet, onDismiss: { Task { await load() } }) { which in
            Group {
                switch which {
                case .changeEmail: ChangeEmailSheet(canUsePasskey: canUsePasskeys)
                case .changePassword: ChangePasswordSheet(canUsePasskey: canUsePasskeys) { passwordChanged = true }
                case .addPasskey: AddPasskeySheet(canUsePasskey: canUsePasskeys) { passkeyAdded = true }
                case .delete: DeleteAccountSheet(canUsePasskey: canUsePasskeys)
                case .goPremium:
                    GoPremiumSheet(price: account?.price ?? "", free: account?.limits, premium: account?.premium ?? model.state.plans.premium)
                }
            }
            .environment(model)
            .tint(.brandAccent)
        }
        .alert("Remove This Passkey?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }), presenting: removing) { passkey in
            Button("Remove", role: .destructive) { remove(passkey) }
            Button("Cancel", role: .cancel) {}
        } message: { passkey in
            Text("You won’t be able to sign in with the passkey in \(passkey.name) any more. Your password and your other passkeys still work.")
        }
    }

    // MARK: - Sections

    private var accountSection: some View {
        let locked = account?.emailLocked() ?? false
        return VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Account")
            SettingsGroup {
                HStack(spacing: 12) {
                    Text(String((account?.email ?? "?").prefix(1)).uppercased())
                        .font(.system(size: 15, weight: .bold))
                        .foregroundStyle(Color.brandOnAccent)
                        .frame(width: 36, height: 36)
                        .background(Circle().fill(Color.brandAccent))
                        .accessibilityHidden(true)
                    Text(account?.email ?? "").font(.system(size: 14, weight: .semibold)).lineLimit(1).truncationMode(.middle)
                    Spacer(minLength: 8)
                    Button("Change Email…") { sheet = .changeEmail }
                        .disabled(locked)
                    Button(model.signingOut ? "Signing Out…" : "Sign Out") { Task { await model.signOut() } }
                        .disabled(model.signingOut)
                }
                .padding(.vertical, 12)
                if let change = account?.emailChange {
                    waiting(change).padding(.bottom, 12)
                }
            }
            if account?.emailChange == nil, locked, let after = account?.emailChangeAfter {
                Note("You can change your email once a month. Next change: \(Labels.longDay(after)).")
            }
            if emailSent {
                OkLine("Sent. Check that inbox.")
            }
            if let emailError {
                ErrorLine(emailError)
            }
        }
    }

    /// A new address, waiting for its link to be opened.
    private func waiting(_ change: EmailChange) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "envelope").foregroundStyle(Color.brandWarn).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 8) {
                Text("Waiting for you to confirm \(Text(change.email).fontWeight(.semibold)). Open the link we sent there, within 24 hours.")
                    .font(.system(size: 12.5))
                    .fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 8) {
                    Button("Send Again") {
                        emailStep(sent: true) { _ = try await CloudActions.sendEmailChangeAgain($0) }
                    }
                    Button("Cancel the Change") {
                        emailStep(sent: false) { try await CloudActions.cancelEmailChange($0) }
                    }
                }
                .disabled(emailBusy)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 9).fill(Color.brandWarn.opacity(0.12)))
    }

    private var planSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Plan")
            SettingsGroup {
                HStack(spacing: 12) {
                    if let account {
                        PlanLine(account: account)
                    }
                    Spacer(minLength: 8)
                    if account?.isPremium != true {
                        Button {
                            sheet = .goPremium
                        } label: {
                            Label("Go Premium…", systemImage: "star")
                        }
                        .buttonStyle(PillButtonStyle())
                    }
                }
                .padding(.vertical, 12)
            }
        }
    }

    private var passwordSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Password")
            SettingsGroup {
                HStack(spacing: 12) {
                    Text(account?.passwordChanged.map { "Last changed \(Labels.day($0))" } ?? "")
                    Spacer(minLength: 8)
                    Button("Change Password…") { sheet = .changePassword }
                }
                .padding(.vertical, 12)
                if passwordChanged {
                    OkLine("Password changed.").padding(.bottom, 12)
                }
            }
            Note("Your devices stay signed in when you change it. Other browsers are signed out.")
        }
    }

    private var passkeysSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Passkeys")
            Note("Sign in with your fingerprint, face or your device’s PIN instead of typing your password.")
            if !passkeys.isEmpty {
                SettingsGroup {
                    ForEach(Array(passkeys.enumerated()), id: \.element.id) { index, passkey in
                        if index > 0 { Divider() }
                        PasskeyRow(passkey: passkey, now: now) { removing = passkey }
                    }
                    if passkeyAdded {
                        OkLine("Passkey added. Next time, sign in with it.").padding(.bottom, 12)
                    }
                }
            }
            if let passkeyError {
                ErrorLine(passkeyError)
            }
            if PasskeyRequest.available {
                Button {
                    sheet = .addPasskey
                } label: {
                    Label("Add a Passkey…", systemImage: "plus")
                }
            }
        }
    }

    private var deleteSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionTitle("Delete Account")
            SettingsGroup(border: Color.brandBad.opacity(0.3)) {
                HStack(spacing: 12) {
                    Text("Deletes your account with its devices and passkeys, at once. It can’t be undone.")
                        .font(.system(size: 12))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 8)
                    Button(role: .destructive) {
                        sheet = .delete
                    } label: {
                        Text("Delete Account…").foregroundStyle(Color.brandBad)
                    }
                }
                .padding(.vertical, 12)
            }
        }
    }

    // MARK: - Doing

    /// What the account is now, and its passkeys.
    private func load() async {
        await model.check()
        guard model.isCloud, account?.passkeys != false else { return }
        do {
            let list = try await CloudActions.passkeys(model.state)
            passkeys = list.passkeys
            now = list.now
            passkeyError = nil
        } catch {
            passkeyError = model.message(error)
        }
    }

    private func remove(_ passkey: Passkey) {
        passkeyAdded = false
        passkeyError = nil
        Task {
            do {
                try await CloudActions.removePasskey(model.state, passkey)
                await load()
            } catch {
                passkeyError = model.message(error)
            }
        }
    }

    /// Sending the new address's link again, or cancelling the change.
    private func emailStep(sent: Bool, _ work: @MainActor @escaping (AppState) async throws -> Void) {
        emailBusy = true
        emailSent = false
        emailError = nil
        Task {
            defer { emailBusy = false }
            do {
                try await work(model.state)
                await model.check()
                emailSent = sent
            } catch {
                emailError = model.message(error)
            }
        }
    }
}

private enum AccountSheet: Identifiable {
    case changeEmail, changePassword, addPasskey, delete, goPremium

    var id: Self { self }
}

// MARK: - Sheets

/// Change Email: Confirm It's You first, then the new address.
private struct ChangeEmailSheet: View {
    let canUsePasskey: Bool
    @Environment(MacModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var confirmed = false
    @State private var password = ""
    /// The password's sign-in key: it signs the change when it's sent.
    @State private var keys: CloudKeys.Keys?
    /// Or a passkey's answer, which works once.
    @State private var answer: Proof?
    @State private var email = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var emailFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if confirmed {
                SheetHeader(symbol: nil, title: "Change Email")
                Text("A link goes to the new address. Your email changes when you open it. You can change it once a month.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Current email").font(.system(size: 12, weight: .semibold)).foregroundStyle(.secondary)
                    Text(model.state.setup?.account?.email ?? "")
                }
                LabeledField(label: "New email") {
                    TextField("", text: $email)
                        .focused($emailFocused)
                        .onSubmit { send() }
                }
                .onAppear { emailFocused = true }
            } else {
                ConfirmFields(line: "Your email is how you sign in, so changing it takes your password first.", canUsePasskey: canUsePasskey, password: $password,
                              submit: { confirm() }, usePasskey: { confirmWithPasskey() })
            }
            if let error {
                ErrorLine(error)
            }
            SheetButtons(title: "Continue", busy: busy) {
                if confirmed { send() } else { confirm() }
            }
        }
        .sheetFrame()
    }

    private func confirm() {
        guard !password.isEmpty else { return error = "Enter your password." }
        run {
            keys = try await CloudActions.signingKeys(model.state, password: password)
            answer = nil
            password = ""
            confirmed = true
        }
    }

    private func confirmWithPasskey() {
        run {
            answer = try await CloudActions.proof(model.state, .passkey, for: .changeEmail)
            keys = nil
            confirmed = true
        }
    }

    private func send() {
        let address = email.trimmingCharacters(in: .whitespacesAndNewlines)
        guard address.contains("@") else { return error = "Enter the new email address." }
        run {
            let state = model.state
            let proof: Proof
            if let keys {
                proof = try await CloudActions.proof(state, keys: keys, for: .changeEmail)
            } else if let answer {
                proof = answer
                self.answer = nil
            } else {
                // The passkey's answer was used: ask it again.
                proof = try await CloudActions.proof(state, .passkey, for: .changeEmail)
            }
            do {
                _ = try await CloudActions.changeEmail(state, to: address, proof: proof)
            } catch let e as AppError where e == .wrongPassword {
                // Back to the password.
                keys = nil
                confirmed = false
                throw e
            }
            dismiss()
        }
    }

    private func run(_ work: @MainActor @escaping () async throws -> Void) {
        guard !busy else { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                try await work()
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch {
                self.error = model.message(error)
            }
        }
    }
}

/// Change Password: the current password (or a passkey) is the proof.
private struct ChangePasswordSheet: View {
    let canUsePasskey: Bool
    let changed: () -> Void
    @Environment(MacModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var current = ""
    @State private var password = ""
    @State private var repeated = ""
    @State private var byPasskey = false
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            SheetHeader(symbol: nil, title: "Change Password")
            if byPasskey {
                Label("You’ll confirm with a passkey when you change it.", systemImage: "key").foregroundStyle(.secondary)
            } else {
                LabeledField(label: "Current password") {
                    SecureField("", text: $current)
                        .textContentType(.password)
                        .focused($focused)
                }
            }
            if canUsePasskey {
                Button {
                    byPasskey.toggle()
                    error = nil
                } label: {
                    Label(byPasskey ? "Use Your Password Instead" : "Use a Passkey Instead", systemImage: "key")
                }
                .buttonStyle(.link)
                .padding(.top, -6)
                .frame(maxWidth: .infinity, alignment: .trailing)
            }
            LabeledField(label: "New password") {
                SecureField("", text: $password).textContentType(.newPassword)
            }
            LabeledField(label: "Repeat new password") {
                SecureField("", text: $repeated)
                    .textContentType(.newPassword)
                    .onSubmit { change() }
            }
            RulesGrid(rules: PasswordRules(password), bar: false)
            Text("Your devices stay signed in when you change it. Other browsers are signed out.")
                .font(.system(size: 12))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let error {
                ErrorLine(error)
            }
            SheetButtons(title: busy ? "Changing Password…" : "Change Password", busy: busy) { change() }
        }
        .sheetFrame()
        .onAppear { focused = true }
    }

    private func change() {
        guard !busy else { return }
        guard byPasskey || !current.isEmpty else { return error = "Enter your current password." }
        guard PasswordRules(password).ok else { return error = "Your new password needs all four of the above." }
        guard password == repeated else { return error = "The new passwords don’t match." }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                let state = model.state
                let proof = try await CloudActions.proof(state, byPasskey ? .passkey : .password(current), for: .changePassword)
                try await CloudActions.changePassword(state, to: password, proof: proof)
                changed()
                dismiss()
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch {
                self.error = model.message(error)
            }
        }
    }
}

/// Add a Passkey: Confirm It's You, then Apple's sheet makes it.
private struct AddPasskeySheet: View {
    let canUsePasskey: Bool
    let added: () -> Void
    @Environment(MacModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            ConfirmFields(line: "A passkey can sign in to your account and unlock your clips, so adding one takes your password first.",
                          canUsePasskey: canUsePasskey, password: $password,
                          submit: { add(.password(password)) }, usePasskey: { add(.passkey) })
            if let error {
                ErrorLine(error)
            }
            SheetButtons(title: "Continue", busy: busy) { add(.password(password)) }
        }
        .sheetFrame()
    }

    private func add(_ how: CloudActions.Confirmation) {
        guard !busy else { return }
        if case .password(let typed) = how, typed.isEmpty { return error = "Enter your password." }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                let state = model.state
                let proof = try await CloudActions.proof(state, how, for: .addPasskey)
                try await CloudActions.addPasskey(state, proof: proof)
                added()
                dismiss()
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch {
                self.error = model.message(error)
            }
        }
    }
}

/// Delete Account: the password, or a passkey, confirms it.
private struct DeleteAccountSheet: View {
    let canUsePasskey: Bool
    @Environment(MacModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            SheetHeader(symbol: "trash", title: "Delete Account?", tint: Color.brandBad, fill: Color.brandBad.opacity(0.14))
            Text("Your account goes at once, with its devices and passkeys. It can’t be undone. Enter your password to confirm.")
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            LabeledField(label: "Password") {
                SecureField("", text: $password)
                    .textContentType(.password)
                    .focused($focused)
                    .onSubmit { delete(.password(password)) }
            }
            if canUsePasskey {
                UsePasskeyLink { delete(.passkey) }
            }
            if let error {
                ErrorLine(error)
            }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button(role: .destructive) {
                    delete(.password(password))
                } label: {
                    Text(busy ? "Deleting…" : "Delete Account").foregroundStyle(Color.brandBad)
                }
                .disabled(busy || password.isEmpty)
            }
            .padding(.top, 4)
        }
        .sheetFrame()
        .onAppear { focused = true }
    }

    private func delete(_ how: CloudActions.Confirmation) {
        guard !busy else { return }
        if case .password(let typed) = how, typed.isEmpty { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                try await model.deleteAccount(how)
                dismiss()
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch {
                self.error = model.message(error)
            }
        }
    }
}

/// Go Premium, as on the web: what it gives and costs. Paying opens soon;
/// until then a promo code for the whole price, behind a quiet link, gives
/// Premium at once (only on the Mac: the iPhone app's store allows only its own).
private struct GoPremiumSheet: View {
    let price: String
    /// The plan now, for "instead of".
    let free: Limits?
    let premium: Limits
    @Environment(MacModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var entering = false
    @State private var code = ""
    @State private var busy = false
    @State private var error: String?
    /// A code for less than the whole price: it works once paying opens.
    @State private var part: Promo?
    @State private var done = false
    @FocusState private var codeFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if done {
                SheetHeader(symbol: "star", title: "You’re on Premium")
                Text("It’s yours for good, on all your devices. They pick it up by themselves.")
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: 8) {
                    Item(text: "Clips up to \(Words.clip(premium.clipBytes)) (\(Words.pages(premium.clipBytes)))")
                    if premium.devices > 0 {
                        Item(text: "Up to \(premium.devices) devices")
                    }
                }
                HStack {
                    Spacer()
                    Button("Done") { dismiss() }
                        .keyboardShortcut(.defaultAction)
                }
                .padding(.top, 4)
            } else {
                offer
            }
        }
        .sheetFrame()
    }

    private var offer: some View {
        VStack(alignment: .leading, spacing: 14) {
            SheetHeader(symbol: "star", title: "Go Premium")
            if !price.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(price).font(.system(size: 34, weight: .semibold))
                    Text("once").foregroundStyle(.secondary)
                }
            }
            HStack(spacing: 8) {
                Pill(text: "One-Time Payment")
                Pill(text: "No Subscription")
            }
            VStack(alignment: .leading, spacing: 8) {
                Item(text: "Clips up to \(Words.clip(premium.clipBytes)) (\(Words.pages(premium.clipBytes)))\(insteadOfWords)")
                if premium.devices > 0 {
                    Item(text: "Up to \(premium.devices) devices\(insteadOfDevices)")
                }
                Item(text: "One purchase covers all your devices: iPhone, iPad, Android, Mac, Windows, Linux and the web")
            }
            if entering {
                VStack(alignment: .leading, spacing: 5) {
                    Text("Promo code").font(.system(size: 12, weight: .semibold)).foregroundStyle(.secondary)
                    HStack(spacing: 8) {
                        TextField("CCOPY-XXXX-XXXX-XXXX", text: $code)
                            .textFieldStyle(.roundedBorder)
                            .font(.system(size: 13, design: .monospaced))
                            .focused($codeFocused)
                            .onSubmit { apply() }
                            .onChange(of: code) { _, _ in error = nil }
                        Button(busy ? "Checking…" : "Apply") { apply() }
                            .disabled(busy)
                    }
                }
                .onAppear { codeFocused = true }
            } else {
                Button("Have a Promo Code?") { entering = true }
                    .buttonStyle(.plain)
                    .font(.system(size: 12))
                    .foregroundStyle(.secondary)
                    .underline()
                    .frame(maxWidth: .infinity, minHeight: 28)
            }
            if let part {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: "info.circle").foregroundStyle(Color.brandWarn).accessibilityHidden(true)
                    Text(Self.partLine(part))
                        .fixedSize(horizontal: false, vertical: true)
                }
                .font(.system(size: 12))
            }
            if let error {
                ErrorLine(error)
            }
            HStack(spacing: 8) {
                Text("Paying opens soon.").font(.system(size: 12)).foregroundStyle(.secondary)
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button("Continue to Payment") {}
                    .buttonStyle(.borderedProminent)
                    .disabled(true)
            }
            .padding(.top, 4)
        }
    }

    /// ", instead of about 2,500" (the words, without "words").
    private var insteadOfWords: String {
        guard let free, free.clipBytes > 0 else { return "" }
        return ", instead of \(Words.clip(free.clipBytes).replacingOccurrences(of: " words", with: ""))"
    }

    private var insteadOfDevices: String {
        guard let free, free.devices > 0 else { return "" }
        return ", instead of \(free.devices)"
    }

    /// A code for part of the price, until paying opens. (A plain String:
    /// in a localized Text, "%" would be read as a format.)
    static func partLine(_ promo: Promo) -> String {
        "That code takes \(promo.percent)% off. Paying opens soon. Keep this code: it will work then."
    }

    /// Checks the code; one for the whole price gives Premium at once.
    private func apply() {
        let typed = code.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !busy else { return }
        guard !typed.isEmpty else { return error = "Enter your promo code." }
        busy = true
        error = nil
        part = nil
        Task {
            defer { busy = false }
            do {
                let client = try ClipActions.client(model.state)
                let promo = try await client.checkPromo(typed)
                guard promo.percent >= 100 else {
                    part = promo
                    return
                }
                try await client.goPremium(code: promo.code)
                done = true
                await model.check()
            } catch {
                self.error = model.message(error)
            }
        }
    }
}

/// Confirm It's You: a key, a line that names the change, the password, and
/// Use a Passkey Instead when one can stand in.
private struct ConfirmFields: View {
    let line: String
    let canUsePasskey: Bool
    @Binding var password: String
    let submit: () -> Void
    let usePasskey: () -> Void
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            SheetHeader(symbol: "key", title: "Confirm It’s You")
            Text(line)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            LabeledField(label: "Password") {
                SecureField("", text: $password)
                    .textContentType(.password)
                    .focused($focused)
                    .onSubmit { submit() }
            }
            if canUsePasskey {
                UsePasskeyLink(action: usePasskey)
            }
        }
        .onAppear { focused = true }
    }
}

// MARK: - Pieces

private struct SectionTitle: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text).font(.system(size: 13, weight: .semibold)).padding(.horizontal, 4).accessibilityAddTraits(.isHeader)
    }
}

/// Rows on a rounded group, as in the General tab.
private struct SettingsGroup<Content: View>: View {
    var border: Color = .macGroupBorder
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) { content }
            .padding(.horizontal, 14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 10).fill(Color.macGroup))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(border))
    }
}

/// Grey small print, under or above a group.
private struct Note: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text).font(.system(size: 12)).foregroundStyle(.secondary).padding(.horizontal, 4).fixedSize(horizontal: false, vertical: true)
    }
}

/// "✓ Password changed." and the like.
private struct OkLine: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Label(text, systemImage: "checkmark").labelStyle(SmallIconLabelStyle()).font(.system(size: 12)).foregroundStyle(Color.brandOk)
    }
}

private struct ErrorLine: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text).font(.system(size: 12)).foregroundStyle(Color.brandBad).fixedSize(horizontal: false, vertical: true)
    }
}

/// "Free plan · 2 of 3 devices", or "★ Premium · 3 of 24 devices" with the star and the name in bold.
private struct PlanLine: View {
    let account: AccountInfo

    var body: some View {
        if account.isPremium {
            Text("\(Text("\(Image(systemName: "star.fill")) Premium").fontWeight(.semibold))\(String(account.planLine.dropFirst("Premium".count)))")
        } else {
            Text(account.planLine)
        }
    }
}

/// A passkey: where it's kept, when it was added and used, whether it
/// unlocks by itself, and Remove.
private struct PasskeyRow: View {
    let passkey: Passkey
    let now: Date
    let remove: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            HStack(alignment: .top, spacing: 12) {
                Chip(symbol: "key", fill: Color.brandChip, tint: Color.brandAccentText, size: 28)
                VStack(alignment: .leading, spacing: 1) {
                    Text(passkey.name).fontWeight(.semibold)
                    Text(Labels.passkey(passkey, now: now)).font(.system(size: 12)).foregroundStyle(.secondary)
                    if !passkey.unlocks {
                        Text("Signs you in, then asks for your password once on each device, to unlock your clips.")
                            .font(.system(size: 12))
                            .foregroundStyle(.secondary)
                            .padding(.top, 1)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .accessibilityElement(children: .combine)
            }
            Spacer(minLength: 8)
            Button("Remove", action: remove)
                .accessibilityLabel("Remove \(passkey.name)")
        }
        .padding(.vertical, 12)
    }
}

/// A sheet's chip and title.
private struct SheetHeader: View {
    let symbol: String?
    let title: String
    var tint: Color = .brandAccentText
    var fill: Color = .brandChip

    var body: some View {
        HStack(spacing: 12) {
            if let symbol {
                Image(systemName: symbol)
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(tint)
                    .frame(width: 36, height: 36)
                    .background(RoundedRectangle(cornerRadius: 10).fill(fill))
                    .accessibilityHidden(true)
            }
            Text(title).font(.system(size: 15, weight: .semibold)).accessibilityAddTraits(.isHeader)
        }
    }
}

/// A field with its label above it.
private struct LabeledField<Content: View>: View {
    let label: String
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.system(size: 12, weight: .semibold)).foregroundStyle(.secondary)
            content.textFieldStyle(.roundedBorder)
        }
    }
}

/// "Use a Passkey Instead", with a key, on the right under the password.
private struct UsePasskeyLink: View {
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Label("Use a Passkey Instead", systemImage: "key")
        }
        .buttonStyle(.link)
        .padding(.top, -6)
        .frame(maxWidth: .infinity, alignment: .trailing)
    }
}

/// Cancel, and the sheet's main button.
private struct SheetButtons: View {
    let title: String
    let busy: Bool
    let action: () -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        HStack(spacing: 8) {
            Spacer()
            Button("Cancel", role: .cancel) { dismiss() }
                .keyboardShortcut(.cancelAction)
            Button(title, action: action)
                .keyboardShortcut(.defaultAction)
                .disabled(busy)
        }
        .padding(.top, 4)
    }
}

/// Go Premium's "✓ One-Time Payment".
private struct Pill: View {
    let text: String

    var body: some View {
        Label(text, systemImage: "checkmark")
            .labelStyle(SmallIconLabelStyle())
            .font(.system(size: 12, weight: .bold))
            .foregroundStyle(Color.brandAccentText)
            .padding(.horizontal, 10)
            .padding(.vertical, 3)
            .overlay(Capsule().strokeBorder(Color.brandAccent, lineWidth: 1.5))
    }
}

/// One of what Premium gives, with a tick.
private struct Item: View {
    let text: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "checkmark").foregroundStyle(Color.brandAccent).accessibilityHidden(true)
            Text(text).fixedSize(horizontal: false, vertical: true)
        }
    }
}

private extension View {
    /// A sheet's padding and width, as on the boards.
    func sheetFrame() -> some View {
        padding(EdgeInsets(top: 20, leading: 22, bottom: 18, trailing: 22))
            .frame(width: 440)
    }
}
