import CrossCopyPasteCore
import SwiftUI

/// The Cloud account, in the app, as designed on the canvas's "Apps (Cloud)"
/// page: the address, the plan, the password, passkeys, and deleting the
/// account. Each change takes the password again, or a passkey. Only on the
/// Cloud: a server of your own has no account.
struct AccountView: View {
    @Environment(AppModel.self) private var model
    @State private var passkeys: [Passkey] = []
    /// The Cloud's time, to say "Used today" by.
    @State private var now = Date()
    @State private var sheet: AccountSheet?
    @State private var removing: Passkey?
    @State private var deleting = false
    @State private var deletePassword = ""
    @State private var premiumSoon = false
    // What just happened, said under its section.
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
            VStack(alignment: .leading, spacing: 22) {
                accountSection
                planSection
                passwordSection
                if showsPasskeys {
                    passkeysSection
                }
                deleteSection
            }
            .padding(.horizontal, 16)
            .padding(.top, 4)
            .padding(.bottom, 24)
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Account")
        .navigationBarTitleDisplayMode(.large)
        .toolbar(.visible, for: .navigationBar)
        .refreshable { await load() }
        .task { await load() }
        .sheet(item: $sheet, onDismiss: { Task { await load() } }) { which in
            switch which {
            case .changePassword: ChangePasswordSheet(canUsePasskey: canUsePasskeys) { passwordChanged = true }
            case .changeEmail: ChangeEmailSheet(canUsePasskey: canUsePasskeys)
            case .addPasskey: AddPasskeySheet(canUsePasskey: canUsePasskeys) { passkeyAdded = true }
            }
        }
        .alert("Remove This Passkey?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }), presenting: removing) { passkey in
            Button("Remove", role: .destructive) { remove(passkey) }
            Button("Cancel", role: .cancel) {}
        } message: { passkey in
            Text("You won’t be able to sign in with the passkey in \(passkey.name) any more. Your password and your other passkeys still work.")
        }
        .alert("Delete Account?", isPresented: $deleting) {
            SecureField("Password", text: $deletePassword)
            Button("Delete", role: .destructive) {
                let typed = deletePassword
                deletePassword = ""
                Task { await model.deleteAccount(.password(typed)) }
            }
            if canUsePasskeys {
                Button("Use a Passkey Instead") {
                    deletePassword = ""
                    Task {
                        // Apple's passkey sheet, once the alert is gone.
                        try? await Task.sleep(for: .milliseconds(400))
                        await model.deleteAccount(.passkey)
                    }
                }
            }
            Button("Cancel", role: .cancel) { deletePassword = "" }
        } message: {
            Text("Your account goes at once, with its devices and passkeys. It can’t be undone. Enter your password to confirm.")
        }
        .modifier(PremiumSoon(shown: $premiumSoon))
    }

    // MARK: - Sections

    private var accountSection: some View {
        let locked = account?.emailLocked(now: Date()) ?? false
        return AccountGroup(title: "Account") {
            ValueRow(title: "Email", value: account?.email ?? "")
            RowDivider()
            ActionRow(title: "Change Email") { sheet = .changeEmail }
                .disabled(locked)
            RowDivider()
            ActionRow(title: model.signingOut ? "Signing Out…" : "Sign Out") { Task { await model.signOut() } }
                .disabled(model.signingOut)
        } below: {
            if let change = account?.emailChange {
                waiting(change)
            } else if locked, let after = account?.emailChangeAfter {
                SectionNote("You can change your email once a month. Next change: \(Labels.longDay(after)).")
            }
            if emailSent {
                OkText("Sent. Check that inbox.")
            }
            if let emailError {
                ErrorText(emailError)
            }
        }
    }

    /// A new address, waiting for its link to be opened.
    private func waiting(_ change: EmailChange) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Image(systemName: "envelope").foregroundStyle(Color.brandWarn).accessibilityHidden(true)
                Text("Waiting for you to confirm \(Text(change.email).fontWeight(.semibold)). Open the link we sent there, within 24 hours.")
                    .foregroundStyle(Color.brandWarnText)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Button("Send Again") {
                    emailStep(sent: true) { _ = try await CloudActions.sendEmailChangeAgain($0) }
                }
                .foregroundStyle(Color.brandAccentText)
                .padding(.horizontal, 14)
                .frame(height: 36)
                .background(Capsule().fill(Color.brandAccent.opacity(0.16)))
                Button("Cancel the Change") {
                    emailStep(sent: false) { try await CloudActions.cancelEmailChange($0) }
                }
                .foregroundStyle(Color.brandSecondary)
                .padding(.horizontal, 12)
                .frame(height: 36)
            }
            .buttonStyle(.plain)
            .fontWeight(.semibold)
            .padding(.leading, 30)
            .disabled(emailBusy)
        }
        .font(.subheadline)
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 22, style: .continuous).fill(Color.brandWarnSoft))
        .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).strokeBorder(Color.brandWarnBorder, lineWidth: 0.5))
        .padding(.top, 2)
    }

    private var planSection: some View {
        AccountGroup(title: "Plan") {
            HStack {
                if let account { PlanText(account: account) }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 16)
            .frame(minHeight: 50)
            if account?.isPremium != true {
                RowDivider()
                ActionRow(title: "Go Premium", icon: "star") { premiumSoon = true }
            }
        }
    }

    private var passwordSection: some View {
        AccountGroup(title: "Password") {
            if let changed = account?.passwordChanged {
                ValueRow(title: "Last Changed", value: Labels.day(changed))
                RowDivider()
            }
            ActionRow(title: "Change Password") { sheet = .changePassword }
        } below: {
            if passwordChanged {
                OkText("Password changed.")
            }
            SectionNote("Your devices stay signed in when you change it. Other browsers are signed out.")
        }
    }

    private var passkeysSection: some View {
        AccountGroup(title: "Passkeys", intro: "Sign in with your fingerprint, face or your device’s PIN instead of typing your password.") {
            ForEach(Array(passkeys.enumerated()), id: \.element.id) { index, passkey in
                if index > 0 { RowDivider() }
                PasskeyRow(passkey: passkey, now: now) { removing = passkey }
            }
            if PasskeyRequest.available {
                if !passkeys.isEmpty { RowDivider() }
                ActionRow(title: "Add a Passkey", icon: "plus") { sheet = .addPasskey }
            }
        } below: {
            if passkeyAdded {
                OkText("Passkey added. Next time, sign in with it.")
            }
            if let passkeyError {
                ErrorText(passkeyError)
            }
        }
    }

    private var deleteSection: some View {
        AccountGroup(title: nil) {
            ActionRow(title: "Delete Account…", tint: .brandBad, centered: true) {
                deletePassword = ""
                deleting = true
            }
        } below: {
            SectionNote("Deletes your account with its devices and passkeys, at once. It can’t be undone.")
        }
    }

    // MARK: - Doing

    /// What the account is now, and its passkeys.
    private func load() async {
        await model.check()
        guard account?.passkeys != false else { return }
        do {
            let list = try await CloudActions.passkeys(model.state)
            passkeys = list.passkeys
            now = list.now
            passkeyError = nil
        } catch {
            passkeyError = describe(error)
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
                passkeyError = describe(error)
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
                emailError = describe(error)
            }
        }
    }
}

private enum AccountSheet: Identifiable {
    case changePassword, changeEmail, addPasskey

    var id: Self { self }
}

// MARK: - Sheets

/// Change Password: the current password (or a passkey) is the proof.
private struct ChangePasswordSheet: View {
    let canUsePasskey: Bool
    let changed: () -> Void
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var current = ""
    @State private var password = ""
    @State private var repeated = ""
    @State private var byPasskey = false
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focus: Field?

    private enum Field { case current, password, repeated }

    var body: some View {
        SheetPage(title: "Change Password", busy: busy, detents: [.large]) {
            VStack(alignment: .leading, spacing: 18) {
                Group {
                    if byPasskey {
                        Label("You’ll confirm with a passkey when you change it.", systemImage: "key")
                            .foregroundStyle(Color.brandSecondary)
                            .padding(.horizontal, 16)
                            .frame(maxWidth: .infinity, minHeight: 50, alignment: .leading)
                    } else {
                        FormRow(label: "Current") {
                            PasswordField(text: $current, content: .password)
                                .submitLabel(.next)
                                .focused($focus, equals: .current)
                                .onSubmit { focus = .password }
                        }
                    }
                }
                .background(Color.accountField, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                if canUsePasskey {
                    PasskeyInstead(title: byPasskey ? "Use Your Password Instead" : "Use a Passkey Instead") {
                        byPasskey.toggle()
                        error = nil
                    }
                    .padding(.vertical, -8)
                }
                VStack(spacing: 0) {
                    FormRow(label: "New") {
                        PasswordField(text: $password, content: .newPassword)
                            .submitLabel(.next)
                            .focused($focus, equals: .password)
                            .onSubmit { focus = .repeated }
                    }
                    RowDivider()
                    FormRow(label: "Repeat") {
                        PasswordField(text: $repeated, content: .newPassword)
                            .submitLabel(.done)
                            .focused($focus, equals: .repeated)
                            .onSubmit(change)
                    }
                }
                .background(Color.accountField, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                RulesView(rules: PasswordRules(password), bar: false)
                    .padding(.horizontal, 4)
                Text("Your devices stay signed in when you change it. Other browsers are signed out.")
                    .font(.footnote)
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 12)
                    .fixedSize(horizontal: false, vertical: true)
                if let error {
                    ErrorText(error)
                }
            }
        } bottom: {
            Button(busy ? "Changing Password…" : "Change Password", action: change)
                .buttonStyle(CapsuleButtonStyle())
                .disabled(busy)
        }
        .onAppear { focus = .current }
    }

    private func change() {
        guard byPasskey || !current.isEmpty else { return error = "Enter your current password." }
        guard PasswordRules(password).ok else { return error = "Your new password needs all four of the above." }
        guard password == repeated else { return error = "The new passwords don’t match." }
        busy = true
        error = nil
        focus = nil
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
                self.error = describe(error)
            }
        }
    }
}

/// Change Email: Confirm It's You first, then the new address.
private struct ChangeEmailSheet: View {
    let canUsePasskey: Bool
    @Environment(AppModel.self) private var model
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
        SheetPage(title: confirmed ? "Change Email" : "Confirm It’s You", busy: busy, detents: [.fraction(0.75), .large]) {
            if confirmed {
                VStack(alignment: .leading, spacing: 18) {
                    Text("A link goes to the new address. Your email changes when you open it. You can change it once a month.")
                        .font(.subheadline)
                        .foregroundStyle(Color.brandSecondary)
                        .padding(.horizontal, 12)
                        .fixedSize(horizontal: false, vertical: true)
                    VStack(spacing: 0) {
                        FormRow(label: "Current") {
                            Text(model.state.setup?.account?.email ?? "")
                                .foregroundStyle(Color.brandSecondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        RowDivider()
                        FormRow(label: "New") {
                            TextField("you@example.com", text: $email)
                                .textContentType(.emailAddress)
                                .keyboardType(.emailAddress)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .submitLabel(.send)
                                .focused($emailFocused)
                                .onSubmit(send)
                        }
                    }
                    .background(Color.accountField, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                    if let error {
                        ErrorText(error)
                    }
                }
                .onAppear { emailFocused = true }
            } else {
                ConfirmFields(line: "Your email is how you sign in, so changing it takes your password first.", canUsePasskey: canUsePasskey, password: $password,
                              error: error, submit: { confirm() }, usePasskey: { confirmWithPasskey() })
                    .disabled(busy)
            }
        } bottom: {
            Button {
                if confirmed { send() } else { confirm() }
            } label: {
                if busy { ProgressView().tint(Color.brandOnAccent) } else { Text("Continue") }
            }
            .buttonStyle(CapsuleButtonStyle())
            .disabled(busy)
        }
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
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                try await work()
            } catch is PasskeyCancelled {
                // Closed: nothing to say.
            } catch {
                self.error = describe(error)
            }
        }
    }
}

/// Add a Passkey: Confirm It's You, then Apple's sheet makes it.
private struct AddPasskeySheet: View {
    let canUsePasskey: Bool
    let added: () -> Void
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        SheetPage(title: "Confirm It’s You", busy: busy, detents: [.fraction(0.75), .large]) {
            ConfirmFields(line: "A passkey can sign in to your account and unlock your clips, so adding one takes your password first.",
                          canUsePasskey: canUsePasskey, password: $password, error: error,
                          submit: { add(.password(password)) }, usePasskey: { add(.passkey) })
                .disabled(busy)
        } bottom: {
            Button {
                add(.password(password))
            } label: {
                if busy { ProgressView().tint(Color.brandOnAccent) } else { Text("Continue") }
            }
            .buttonStyle(CapsuleButtonStyle())
            .disabled(busy)
        }
    }

    private func add(_ how: CloudActions.Confirmation) {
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
                self.error = describe(error)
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
    let error: String?
    let submit: () -> Void
    let usePasskey: () -> Void
    @FocusState private var focused: Bool

    var body: some View {
        VStack(spacing: 18) {
            Image(systemName: "key")
                .font(.title2.weight(.semibold))
                .foregroundStyle(Color.brandAccentText)
                .frame(width: 52, height: 52)
                .background(Color.brandChip, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .accessibilityHidden(true)
            Text(line)
                .font(.subheadline)
                .foregroundStyle(Color.brandSecondary)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 4)
                .fixedSize(horizontal: false, vertical: true)
            FormRow(label: "Password") {
                PasswordField(text: $password, content: .password)
                    .submitLabel(.continue)
                    .focused($focused)
                    .onSubmit(submit)
            }
            .background(Color.accountField, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
            if canUsePasskey {
                PasskeyInstead(title: "Use a Passkey Instead", action: usePasskey)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, -8)
            }
            if let error {
                ErrorText(error)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .onAppear { focused = true }
    }
}

/// A sheet over the Account page: Cancel and its title at the top, its main
/// button at the bottom.
private struct SheetPage<Content: View, Bottom: View>: View {
    let title: String
    let busy: Bool
    let detents: Set<PresentationDetent>
    @ViewBuilder let content: Content
    @ViewBuilder let bottom: Bottom
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                content
                    .padding(.horizontal, 16)
                    .padding(.top, 4)
                    .padding(.bottom, 16)
            }
            .safeAreaInset(edge: .bottom) {
                bottom
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
                    .background(Color.accountSheet)
            }
            .background(Color.accountSheet.ignoresSafeArea())
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        .tint(Color.brandAccentText)
        .presentationDetents(detents)
        .presentationBackground(Color.accountSheet)
        .interactiveDismissDisabled(busy)
    }
}

// MARK: - Pieces

/// A section of the page: its title, what it's about, its rows on a card,
/// and what's said under them.
private struct AccountGroup<Rows: View, Below: View>: View {
    let title: String?
    var intro: String? = nil
    @ViewBuilder let rows: Rows
    @ViewBuilder let below: Below

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let title {
                Text(title)
                    .font(.footnote)
                    .textCase(.uppercase)
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.leading, 16)
                    .accessibilityAddTraits(.isHeader)
            }
            if let intro {
                SectionNote(intro)
            }
            VStack(spacing: 0) { rows }
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))
            below
        }
    }
}

extension AccountGroup where Below == EmptyView {
    init(title: String?, intro: String? = nil, @ViewBuilder rows: () -> Rows) {
        self.init(title: title, intro: intro, rows: rows, below: { EmptyView() })
    }
}

/// "Email … ana@example.com".
private struct ValueRow: View {
    let title: String
    let value: String

    var body: some View {
        HStack(spacing: 12) {
            Text(title)
            Spacer(minLength: 8)
            Text(value).foregroundStyle(Color.brandSecondary).lineLimit(1).truncationMode(.middle)
        }
        .padding(.horizontal, 16)
        .frame(minHeight: 50)
        .accessibilityElement(children: .combine)
    }
}

/// A row that does something: in the accent colour, or red for deleting.
private struct ActionRow: View {
    let title: String
    var icon: String?
    var tint: Color = .brandAccentText
    var centered = false
    let action: () -> Void
    @Environment(\.isEnabled) private var enabled

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                if let icon {
                    Image(systemName: icon).frame(width: 22).accessibilityHidden(true)
                }
                Text(title)
            }
            .frame(maxWidth: .infinity, alignment: centered ? .center : .leading)
            .padding(.horizontal, 16)
            .frame(minHeight: 50)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(enabled ? tint : Color.brandSecondary.opacity(0.6))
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
                Image(systemName: "key")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color.brandAccentText)
                    .frame(width: 30, height: 30)
                    .background(Color.brandChip, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 1) {
                    Text(passkey.name)
                    Text(Labels.passkey(passkey, now: now))
                        .font(.footnote)
                        .foregroundStyle(Color.brandSecondary)
                    if !passkey.unlocks {
                        Text("Signs you in, then asks for your password once on each device, to unlock your clips.")
                            .font(.footnote)
                            .foregroundStyle(Color.brandSecondary)
                            .padding(.top, 2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .accessibilityElement(children: .combine)
            }
            Spacer(minLength: 8)
            Button("Remove", action: remove)
                .buttonStyle(.plain)
                .font(.subheadline)
                .foregroundStyle(Color.brandAccentText)
                .frame(minHeight: 44)
                .contentShape(Rectangle())
                .accessibilityLabel("Remove \(passkey.name)")
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 11)
    }
}

/// "Free plan · 2 of 3 devices", or "★ Premium · 3 of 24 devices" with the star and the name in bold.
private struct PlanText: View {
    let account: AccountInfo

    var body: some View {
        if account.isPremium {
            Text("\(Text("\(Image(systemName: "star.fill")) Premium").fontWeight(.semibold))\(String(account.planLine.dropFirst("Premium".count)))")
        } else {
            Text(account.planLine)
        }
    }
}

/// "Use a Passkey Instead", with a key.
private struct PasskeyInstead: View {
    let title: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Label(title, systemImage: "key")
        }
        .font(.subheadline)
        .foregroundStyle(Color.brandAccentText)
        .padding(.horizontal, 16)
        .frame(minHeight: 44)
    }
}

/// Grey small print under a section.
private struct SectionNote: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(Color.brandSecondary)
            .padding(.horizontal, 16)
            .fixedSize(horizontal: false, vertical: true)
    }
}

/// "✓ Password changed." and the like, under a section.
private struct OkText: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        Label(text, systemImage: "checkmark")
            .font(.footnote)
            .foregroundStyle(Color.brandOk)
            .padding(.horizontal, 16)
    }
}

private extension Color {
    /// A sheet over the Account page, and the fields on it.
    static let accountSheet = Color(light: 0xFFFBF3, dark: 0x16120E)
    static let accountField = Color(light: 0xFFFFFF, dark: 0x241E17)
}
