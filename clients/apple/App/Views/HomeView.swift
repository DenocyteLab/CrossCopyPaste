import CrossCopyPasteCore
import SwiftUI

/// Once set up: Send and Receive, the last clip, this iPhone, quick access and
/// privacy, with the Cloud account in a menu at the top.
struct HomeView: View {
    @Environment(AppModel.self) private var model
    @State private var premiumSoon = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 22) {
                    header
                    if case .problem(let error) = model.status {
                        ProblemCard(error: error)
                    }
                    actions
                    LastClipSection(lastClip: model.state.lastClip)
                    ThisIPhoneSection()
                    if let account = model.state.setup?.account, model.isCloud, !account.isPremium {
                        PremiumCard(premium: account.premium ?? model.state.plans.premium) { premiumSoon = true }
                    }
                    QuickAccessSection()
                    PrivacySection()
                    if !model.isCloud {
                        SetupSection()
                    }
                    HStack(spacing: 0) {
                        Text("\(model.isCloud ? "Cloud" : "Self-hosted") · v\(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "") ·")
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
                    .frame(maxWidth: .infinity)
                }
                .padding(.horizontal, 16)
                .padding(.top, 12)
                .padding(.bottom, 24)
            }
            .background(Color.brandBackground.ignoresSafeArea())
            // Hidden here; it's the back button's label on Quick Access.
            .navigationTitle("Cross Copy Paste")
            .toolbar(.hidden, for: .navigationBar)
            .refreshable { await model.check() }
        }
        .modifier(PremiumSoon(shown: $premiumSoon))
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 12) {
                Text("Cross Copy Paste")
                    .font(.largeTitle.bold())
                    .lineLimit(1)
                    .minimumScaleFactor(0.6)
                    .accessibilityAddTraits(.isHeader)
                if model.isCloud, let account = model.state.setup?.account {
                    Spacer(minLength: 0)
                    AccountButton(account: account)
                }
            }
            StatusLine()
        }
        .padding(.horizontal, 4)
    }

    private var actions: some View {
        HStack(spacing: 12) {
            ActionTile(
                title: "Send", detail: "Clipboard to your devices", icon: "arrow.up",
                colors: [Color(light: 0xFFB31A, dark: 0xFFB31A), Color(light: 0xF08A00, dark: 0xF08A00)],
                detailColor: Color(light: 0x4A3512, dark: 0x4A3512), iconBackground: .white.opacity(0.32)
            ) { await model.send() }
            ActionTile(
                title: "Receive", detail: "Latest clip to clipboard", icon: "arrow.down",
                colors: [Color(light: 0xFFF1B8, dark: 0xFFF1B8), Color(light: 0xFDD24A, dark: 0xFDD24A)],
                detailColor: Color(light: 0x5A4520, dark: 0x5A4520), iconBackground: .white.opacity(0.5)
            ) { await model.receive() }
        }
        .disabled(model.busy)
    }
}

/// "● Ready · clips.example.com"
private struct StatusLine: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let place = model.state.setup?.host ?? ""
        let (dot, text): (Color, String) = switch model.status {
        case .ready: (.brandOk, "Ready · \(place)")
        case .idle, .checking: (.brandSecondary, "Connecting to \(place)…")
        case .problem(let error): (.brandBad, error.title(cloud: model.isCloud))
        }
        HStack(spacing: 8) {
            Circle().fill(dot).frame(width: 8, height: 8).accessibilityHidden(true)
            Text(text).lineLimit(1).truncationMode(.middle)
        }
        .font(.subheadline)
        .foregroundStyle(Color.brandSecondary)
        .accessibilityElement(children: .combine)
    }
}

/// What went wrong, what to do, and a button to do it.
private struct ProblemCard: View {
    let error: AppError
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label {
                Text(error.title(cloud: model.isCloud)).fontWeight(.semibold)
            } icon: {
                Image(systemName: error == .revoked ? "xmark.octagon.fill" : "exclamationmark.triangle.fill")
                    .foregroundStyle(Color.brandBad)
            }
            if let detail = error.detail(cloud: model.isCloud) {
                Text(detail).font(.subheadline).foregroundStyle(Color.brandSecondary)
            }
            switch error {
            case .revoked where model.isCloud:
                Button("Sign In Again") { model.signInAgain() }
                    .buttonStyle(CapsuleButtonStyle())
            case .revoked, .untrusted:
                Button("Set Up Again") { model.settingUpAgain = true }
                    .buttonStyle(CapsuleButtonStyle())
            case .tooOld:
                Button("Download Update") { openURL(AppError.downloadPage) }
                    .buttonStyle(CapsuleButtonStyle())
            case .unreachable, .suspended, .message:
                Button("Try Again") { Task { await model.check() } }
                    .buttonStyle(CapsuleButtonStyle(filled: false))
            case .decrypt, .unreadable, .notSetUp:
                EmptyView()
            }
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.brandBadSoft, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
    }
}

/// The big Send and Receive buttons.
private struct ActionTile: View {
    let title: String
    let detail: String
    let icon: String
    let colors: [Color]
    let detailColor: Color
    let iconBackground: Color
    let action: () async -> Void
    @State private var running = false

    var body: some View {
        Button {
            Task {
                running = true
                await action()
                running = false
            }
        } label: {
            VStack(alignment: .leading, spacing: 0) {
                ZStack {
                    Circle().fill(iconBackground)
                    if running {
                        ProgressView().tint(Color.brandOnAccent)
                    } else {
                        Image(systemName: icon).font(.title3.weight(.semibold))
                    }
                }
                .frame(width: 46, height: 46)
                Spacer(minLength: 12)
                Text(title).font(.title2.weight(.semibold))
                Text(detail).font(.subheadline).foregroundStyle(detailColor)
            }
            .foregroundStyle(Color.brandOnAccent)
            .padding(16)
            .frame(maxWidth: .infinity, minHeight: 156, alignment: .leading)
            .background(LinearGradient(colors: colors, startPoint: .topLeading, endPoint: .bottomTrailing), in: RoundedRectangle(cornerRadius: 26, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: 26, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityHint(detail)
    }
}

/// On your own server: set up again, or sign in to the Cloud instead.
private struct SetupSection: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            VStack(spacing: 0) {
                button("Set Up Again") { model.settingUpAgain = true }
                Divider().overlay(Color(light: 0xEADFCB, dark: 0x3A3020)).padding(.horizontal, 16)
                button("Sign In to Cross Copy Paste Cloud") { model.signingInToCloud = true }
            }
            .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
            Text("Signing in to the Cloud replaces this setup, and your server is told.")
                .font(.footnote)
                .foregroundStyle(Color.brandSecondary)
                .padding(.horizontal, 16)
        }
    }

    private func button(_ title: LocalizedStringKey, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .frame(maxWidth: .infinity, minHeight: 52)
                .contentShape(Rectangle())
        }
        .foregroundStyle(Color.brandAccentText)
    }
}

/// A titled, rounded group of rows, like Settings.
struct CardSection<Content: View>: View {
    let title: String
    var footer: String?
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.footnote)
                .textCase(.uppercase)
                .foregroundStyle(Color.brandSecondary)
                .padding(.leading, 16)
                .accessibilityAddTraits(.isHeader)
            VStack(spacing: 0) { content }
                .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))
            if let footer {
                Text(footer)
                    .font(.footnote)
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.horizontal, 16)
            }
        }
    }
}

/// The hairline between rows, inset from the leading edge.
struct RowDivider: View {
    var inset: CGFloat = 16

    var body: some View {
        Divider().overlay(Color(light: 0xEADFCB, dark: 0x3A3020)).padding(.leading, inset)
    }
}

private struct LastClipSection: View {
    let lastClip: LastClip?

    var body: some View {
        CardSection(title: "Last clip") {
            HStack(spacing: 14) {
                icon
                VStack(alignment: .leading, spacing: 1) {
                    firstLine
                    secondLine
                        .font(.subheadline)
                        .foregroundStyle(Color.brandSecondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .accessibilityElement(children: .combine)
        }
    }

    private var icon: some View {
        let sent = lastClip?.sent ?? false
        return Image(systemName: sent ? "arrow.up.right" : "arrow.down.left")
            .font(.subheadline.weight(.bold))
            .foregroundStyle(sent ? Color.brandAccentText : Color.brandOk)
            .frame(width: 32, height: 32)
            .background((sent ? Color.brandChip : Color.brandOkSoft), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .accessibilityLabel(sent ? "Sent" : "Received")
    }

    /// "Windows desktop · Windows app": the name gives way (…), the app never does.
    @ViewBuilder private var firstLine: some View {
        if let clip = lastClip {
            if clip.sent {
                Text("Sent from this iPhone").fontWeight(.semibold).lineLimit(1)
            } else {
                HStack(spacing: 0) {
                    Text(clip.from ?? "Web browser").fontWeight(.semibold).lineLimit(1)
                    Text(" · \(Labels.app(clip.fromApp) ?? "web UI")")
                        .foregroundStyle(Color.brandSecondary)
                        .lineLimit(1)
                        .fixedSize()
                }
            }
        } else {
            Text("No clips yet").fontWeight(.semibold)
        }
    }

    @ViewBuilder private var secondLine: some View {
        if let clip = lastClip {
            TimelineView(.periodic(from: .now, by: 30)) { context in
                Text("\(Labels.ago(clip.at, now: context.date)) · \(Labels.chars(clip.chars))")
            }
        } else {
            Text("Tap Receive to get the latest one.")
        }
    }
}

/// Name (tap to rename), server, encryption.
private struct ThisIPhoneSection: View {
    @Environment(AppModel.self) private var model
    @State private var editing = false
    @State private var draft = ""
    @State private var saving = false
    @FocusState private var focused: Bool

    var body: some View {
        let setup = model.state.setup
        CardSection(title: "This iPhone", footer: model.isCloud ? nil : "To remove this iPhone, use the web UI.") {
            if editing {
                HStack(spacing: 8) {
                    Text("Name")
                    TextField("Name", text: $draft)
                        .multilineTextAlignment(.trailing)
                        .textInputAutocapitalization(.words)
                        .autocorrectionDisabled()
                        .submitLabel(.done)
                        .focused($focused)
                        .onAppear { focused = true }
                        .onSubmit(save)
                        .onChange(of: draft) { _, new in
                            if new.count > 40 { draft = String(new.prefix(40)) }
                        }
                        .padding(.horizontal, 6)
                        .frame(height: 40)
                        .background(Color.brandField, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    Button(action: save) {
                        if saving { ProgressView() } else { Text("Done").fontWeight(.semibold) }
                    }
                    .frame(minWidth: 44, minHeight: 44)
                    .disabled(saving)
                }
                .padding(.leading, 16)
                .padding(.trailing, 6)
                .frame(minHeight: 48)
            } else {
                Button {
                    draft = setup?.name ?? ""
                    editing = true
                } label: {
                    HStack(spacing: 10) {
                        Text("Name").foregroundStyle(Color.brandText)
                        Spacer(minLength: 8)
                        Text(setup?.name ?? "").foregroundStyle(Color.brandSecondary).lineLimit(1)
                        Image(systemName: "pencil").foregroundStyle(Color.brandAccentText).accessibilityHidden(true)
                    }
                    .padding(.horizontal, 16)
                    .frame(minHeight: 48)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Name, \(setup?.name ?? "")")
                .accessibilityHint("Rename this iPhone")
            }
            if !model.isCloud {
                RowDivider()
                row("Server") {
                    HStack(spacing: 8) {
                        if let via = setup?.via, via == "local" || via == "web" {
                            ViaBadge(local: via == "local", host: setup?.host ?? "")
                        }
                        Text(setup?.host ?? "").lineLimit(1).truncationMode(.middle)
                    }
                }
            }
            RowDivider()
            row("Encryption") {
                Label("End-to-end", systemImage: "lock.fill").labelStyle(TrailingIconLabelStyle())
            }
        }
    }

    private func row<Value: View>(_ title: String, @ViewBuilder value: () -> Value) -> some View {
        HStack {
            Text(title)
            Spacer(minLength: 8)
            value().foregroundStyle(Color.brandSecondary)
        }
        .padding(.horizontal, 16)
        .frame(minHeight: 48)
        .accessibilityElement(children: .combine)
    }

    private func save() {
        let name = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, name != model.state.setup?.name else {
            editing = false
            return
        }
        saving = true
        Task {
            defer { saving = false }
            do {
                try await model.rename(to: name)
                editing = false
            } catch {
                model.showError(error)
            }
        }
    }
}

/// "🔒 End-to-end" with a small icon before the text.
/// Wi-Fi when this iPhone reaches the server on the home network, a globe
/// when it goes through a public address (as on the web UI's device list).
private struct ViaBadge: View {
    let local: Bool
    let host: String

    var body: some View {
        Image(systemName: local ? "wifi" : "globe")
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(local ? Color.brandLocal : Color.brandWeb)
            .frame(width: 20, height: 20)
            .background(Circle().fill(local ? Color.brandLocalSoft : Color.brandWebSoft))
            .accessibilityElement()
            .accessibilityLabel(local ? "Local: connects at \(host), only on your home network" : "Web: connects through \(host), from anywhere")
    }
}

private struct TrailingIconLabelStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 6) {
            configuration.icon.font(.caption)
            configuration.title
        }
    }
}

/// The profile icon, and its menu: who's signed in, the plan, the account's
/// page, signing out, deleting.
private struct AccountButton: View {
    let account: AccountInfo
    @Environment(AppModel.self) private var model
    @Environment(\.openURL) private var openURL
    @State private var open = false
    /// What was chosen, done once the menu is gone: an alert can't show over it.
    @State private var chosen: (() -> Void)?
    @State private var deleting = false
    @State private var password = ""

    var body: some View {
        Button {
            open = true
        } label: {
            Group {
                if model.signingOut {
                    ProgressView().tint(Color.brandOnAccent)
                } else {
                    Text(account.email.prefix(1).uppercased()).font(.headline)
                }
            }
            .foregroundStyle(Color.brandOnAccent)
            .frame(width: 38, height: 38)
            .background(Circle().fill(Color.brandAccent))
            .frame(width: 44, height: 44)
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .disabled(model.signingOut)
        .accessibilityLabel(model.signingOut ? "Signing Out…" : "Account, \(account.email)")
        .popover(isPresented: $open, attachmentAnchor: .point(.bottom), arrowEdge: .top) {
            menu
                .presentationCompactAdaptation(.popover)
                .onDisappear {
                    chosen?()
                    chosen = nil
                }
        }
        .alert("Delete Account?", isPresented: $deleting) {
            SecureField("Password", text: $password)
            Button("Delete", role: .destructive) {
                let typed = password
                password = ""
                Task { await model.deleteAccount(password: typed) }
            }
            Button("Cancel", role: .cancel) { password = "" }
        } message: {
            Text("Your account goes at once, with its devices. It can't be undone. Enter your password to confirm.")
        }
    }

    private var menu: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 2) {
                Text(account.email).font(.subheadline.weight(.semibold)).lineLimit(1).truncationMode(.middle)
                if !account.plan.isEmpty {
                    planLine
                }
                if account.limits.clipBytes > 0 {
                    Text("Clips up to \(Words.clip(account.limits.clipBytes))").font(.footnote)
                }
            }
            // Full strength: a softer colour drowns where the tiles behind show through the glass.
            .foregroundStyle(Color.brandText)
            .padding(.horizontal, 18)
            .padding(.vertical, 12)
            .accessibilityElement(children: .combine)
            RowDivider(inset: 18).padding(.trailing, 18)
            row("Manage Account", icon: "arrow.up.right.square") { openURL(CloudActions.page("/account")) }
            row("Sign Out", icon: "rectangle.portrait.and.arrow.right") { Task { await model.signOut() } }
            RowDivider(inset: 18).padding(.trailing, 18)
            row("Delete Account…", icon: "trash", tint: .brandBad) {
                password = ""
                deleting = true
            }
        }
        .padding(.vertical, 6)
        .frame(width: 270)
    }

    /// "Free plan · 2 of 3 devices", or "★ Premium · 3 of 24 devices" with the star and the name in bold.
    private var planLine: some View {
        let line = account.planLine
        let name = account.isPremium ? "Premium" : ""
        return Group {
            if account.isPremium {
                Text("\(Text("\(Image(systemName: "star.fill")) \(name)").fontWeight(.semibold))\(String(line.dropFirst(name.count)))")
            } else {
                Text(line)
            }
        }
        .font(.footnote)
    }

    private func row(_ title: String, icon: String, tint: Color = .brandText, action: @escaping () -> Void) -> some View {
        Button {
            chosen = action
            open = false
        } label: {
            HStack(spacing: 14) {
                Image(systemName: icon).frame(width: 22).accessibilityHidden(true)
                Text(title)
                Spacer(minLength: 0)
            }
            .foregroundStyle(tint)
            .padding(.horizontal, 18)
            .frame(minHeight: 46)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

private struct QuickAccessSection: View {
    var body: some View {
        CardSection(title: "Quick access") {
            link("Stop the paste question", icon: "doc.on.clipboard", tint: .brandAccent, foreground: .brandOnAccent, to: .paste)
            RowDivider()
            link("Control Center & Action button", icon: "switch.2", tint: .brandAccent, foreground: .brandOnAccent, to: .controls)
            RowDivider()
            link("Back Tap", icon: "hand.tap", tint: Color(light: 0xFDD24A, dark: 0xFDD24A), foreground: .brandOnAccent, to: .backTap)
            RowDivider()
            link("Share sheet", icon: "square.and.arrow.up", tint: Color(light: 0xFFE7B0, dark: 0x3A3020), foreground: .brandAccentText, to: .share)
        }
    }

    private func link(_ title: String, icon: String, tint: Color, foreground: Color, to topic: QuickAccessView.Topic) -> some View {
        NavigationLink {
            QuickAccessView(scrollTo: topic)
        } label: {
            HStack(spacing: 14) {
                Image(systemName: icon)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(foreground)
                    .frame(width: 30, height: 30)
                    .background(tint, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .accessibilityHidden(true)
                Text(title).foregroundStyle(Color.brandText)
                Spacer(minLength: 8)
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color.brandSecondary)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, 16)
            .frame(minHeight: 52)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

private struct PrivacySection: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        CardSection(title: "Privacy", footer: model.state.keepLocal
            ? "Received clips won't sync to your other Apple devices through Universal Clipboard."
            : "Received clips can sync to your other Apple devices through Universal Clipboard.") {
            Toggle("Keep clips on this iPhone", isOn: Binding(get: { model.state.keepLocal }, set: { model.setKeepLocal($0) }))
                .tint(Color.brandOk)
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
                .frame(minHeight: 52)
        }
    }
}
