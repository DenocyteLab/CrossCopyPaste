import AppKit
import Carbon.HIToolbox
import CrossCopyPasteCore
import SwiftUI

/// The Settings window: this Mac, options, and keyboard shortcuts. Changes
/// apply as they're made.
struct SettingsView: View {
    @Environment(MacModel.self) private var model
    @Environment(\.openURL) private var openURL
    @State private var renaming = false
    @State private var deleting = false
    @State private var premiumSoon = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                section("This Mac") {
                    if model.isSetUp {
                        ThisMacRow(name: model.name, host: model.host, via: model.via, chipSize: 36) {
                            Button("Rename…") { renaming = true }
                        }
                        if !model.isCloud {
                            Divider()
                            row("To remove this Mac, use the web UI.", secondary: true) {
                                Button("Set Up Again…") { model.setUpAgain() }
                            }
                            Divider()
                            row("Signing in to the Cloud replaces this setup, and your server is told.", secondary: true) {
                                Button("Sign In to Cross Copy Paste Cloud…") { model.signInToCloud() }
                            }
                        }
                    } else {
                        row("This Mac isn't set up yet.", secondary: true) {
                            Button("Set Up…") { model.setUpAgain() }
                        }
                    }
                }

                if model.isCloud {
                    section("Account") { accountRow }
                }

                section("Options") {
                    row("Notify after sending and receiving") {
                        Toggle("", isOn: binding(\.notify)).labelsHidden()
                    }
                    Divider()
                    row("Hide notifications after") {
                        Picker("", selection: binding(\.hideAfter)) {
                            ForEach(MacSettings.hideChoices, id: \.self) { Text("\($0) seconds").tag($0) }
                        }
                        .labelsHidden()
                        .frame(width: 118)
                        .disabled(!model.settings.notify)
                    }
                    Divider()
                    row("Open at login") {
                        Toggle("", isOn: Binding(get: { model.opensAtLogin }, set: { model.setOpensAtLogin($0) })).labelsHidden()
                    }
                    Divider()
                    row("Let clipboard managers keep received clips",
                        detail: "Off: clipboard managers skip received clips, and they don’t sync to your other Apple devices through Universal Clipboard") {
                        Toggle("", isOn: Binding(get: { model.clipboardManagersKeepClips }, set: { model.clipboardManagersKeepClips = $0 })).labelsHidden()
                    }
                    Divider()
                    row("Clear the clipboard after receiving") {
                        Picker("", selection: binding(\.clearAfter)) {
                            ForEach(MacSettings.clearChoices, id: \.self) { Text(Self.clearLabel($0)).tag($0) }
                        }
                        .labelsHidden()
                        .frame(width: 118)
                    }
                }

                section("Keyboard shortcuts") {
                    ForEach(Array(ShortcutAction.allCases.enumerated()), id: \.element) { index, action in
                        if index > 0 { Divider() }
                        row(action.title, detail: action.detail) { ShortcutField(action: action) }
                    }
                    if needsAccessibility {
                        accessibilityNotice.padding(.vertical, 10)
                    }
                    if let problem = model.shortcutProblem {
                        Text(problem).font(.system(size: 12)).foregroundStyle(Color.brandBad).padding(.bottom, 10)
                    }
                }
                Text("Click a shortcut and press the keys you want. Click the × to turn it off.")
                    .font(.system(size: 12))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 4)
                    .padding(.top, -8)
                HStack(spacing: 4) {
                    Text("\(model.isCloud ? "Cloud" : "Self-hosted") · v\(Self.version) ·")
                    Button("Credits") { openURL(CloudActions.page("/credits")) }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(.isLink)
                    Text("·").accessibilityHidden(true)
                    Button("Privacy") { openURL(CloudActions.page("/privacy")) }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(.isLink)
                }
                .font(.system(size: 12))
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity)
            }
            .padding(EdgeInsets(top: 20, leading: 24, bottom: 18, trailing: 24))
        }
        .frame(width: 600, height: 760)
        .toggleStyle(.switch)
        .tint(.brandAccent)
        .onAppear { model.refreshPermissions() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            model.refreshPermissions()
        }
        .sheet(isPresented: $renaming) {
            RenameSheet(current: model.name) { await model.rename(to: $0) }
        }
        .sheet(isPresented: $deleting) {
            DeleteAccountSheet { await model.deleteAccount(password: $0) }
        }
        .alert("Premium", isPresented: $premiumSoon) {
            Button("OK", role: .cancel) {}
        } message: {
            Text("Buying Premium in the app opens soon. It's a one-time payment, with no subscription, and one purchase covers all your devices.")
        }
    }

    /// The Cloud account: who, the plan, Go Premium (on the free plan), and
    /// one ⋯ menu for the rest.
    private var accountRow: some View {
        let account = model.state.setup?.account
        return HStack(spacing: 12) {
            Text(String((account?.email ?? "?").prefix(1)).uppercased())
                .font(.system(size: 15, weight: .bold))
                .foregroundStyle(Color.brandOnAccent)
                .frame(width: 36, height: 36)
                .background(Circle().fill(Color.brandAccent))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text(account?.email ?? "").font(.system(size: 14, weight: .semibold)).lineLimit(1).truncationMode(.middle)
                if let account, !account.plan.isEmpty {
                    Text(account.planLine).font(.system(size: 12)).foregroundStyle(.secondary)
                    if account.limits.clipBytes > 0 {
                        Text("Clips up to \(Words.clip(account.limits.clipBytes))").font(.system(size: 12)).foregroundStyle(.secondary)
                    }
                }
            }
            Spacer(minLength: 8)
            if let account, !account.isPremium {
                Button {
                    premiumSoon = true
                } label: {
                    Label("Go Premium…", systemImage: "star")
                }
                .buttonStyle(PillButtonStyle())
            }
            Menu {
                Button("Manage Account") { openURL(CloudActions.page("/account")) }
                Button(model.signingOut ? "Signing Out…" : "Sign Out") { Task { await model.signOut() } }
                    .disabled(model.signingOut)
                Divider()
                Button("Delete Account…", role: .destructive) { deleting = true }
            } label: {
                Image(systemName: "ellipsis")
            }
            .menuStyle(.button)
            .buttonStyle(.borderless)
            .menuIndicator(.hidden)
            .fixedSize()
            .help("Account options")
            .accessibilityLabel("Account options")
        }
        .padding(.vertical, 12)
    }

    private var needsAccessibility: Bool {
        !model.keystrokesAllowed && ShortcutAction.allCases.contains { $0.pressesKeys && model.settings.shortcuts[$0] != nil }
    }

    private var accessibilityNotice: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "exclamationmark.triangle").foregroundStyle(Color.brandWarn)
            VStack(alignment: .leading, spacing: 8) {
                Text("Send selection copies what you’ve selected, and Receive and paste pastes, in the app you’re using. macOS asks you to allow that once, under Accessibility.")
                    .font(.system(size: 12.5))
                    .fixedSize(horizontal: false, vertical: true)
                Button("Open Accessibility Settings…") { Keystrokes.openSettings() }
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 9).fill(Color.brandWarn.opacity(0.12)))
    }

    private func binding<Value>(_ keyPath: WritableKeyPath<MacSettings, Value>) -> Binding<Value> {
        Binding(get: { model.settings[keyPath: keyPath] }, set: { value in model.update { $0[keyPath: keyPath] = value } })
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.system(size: 13, weight: .semibold)).padding(.horizontal, 4)
            VStack(alignment: .leading, spacing: 0, content: content)
                .padding(.horizontal, 14)
                .background(RoundedRectangle(cornerRadius: 10).fill(Color.macGroup))
                .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.macGroupBorder))
        }
    }

    private func row<Control: View>(_ title: String, detail: String? = nil, secondary: Bool = false, @ViewBuilder control: () -> Control) -> some View {
        HStack(spacing: 14) {
            VStack(alignment: .leading, spacing: 1) {
                Text(title).foregroundStyle(secondary ? .secondary : .primary)
                if let detail {
                    Text(detail).font(.system(size: 12)).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 8)
            control()
        }
        .frame(minHeight: 44)
        .padding(.vertical, 4)
    }

    static func clearLabel(_ seconds: Int) -> String {
        switch seconds {
        case 0: "Never"
        case ..<60: "\(seconds) seconds"
        case 60: "1 minute"
        default: "\(seconds / 60) minutes"
        }
    }

    static var version: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
    }
}

/// Deleting the account asks for the password, which signs a fresh challenge.
/// (A sheet: a SwiftUI alert's text fields aren't dependable on macOS.)
private struct DeleteAccountSheet: View {
    /// Deletes; returns what went wrong, or nil.
    let delete: (String) async -> String?
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var error: String?
    @State private var busy = false
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Delete your account?").font(.headline)
                Text("Your account goes at once, with its devices. It can’t be undone. Enter your password to confirm.")
                    .font(.system(size: 12))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            SecureField("Password", text: $password)
                .textFieldStyle(.roundedBorder)
                .textContentType(.password)
                .focused($focused)
                .onSubmit(confirm)
            if let error {
                Text(error).font(.system(size: 12)).foregroundStyle(Color.brandBad).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button(busy ? "Deleting…" : "Delete Account", role: .destructive, action: confirm)
                    .disabled(busy || password.isEmpty)
            }
        }
        .padding(20)
        .frame(width: 380)
        .onAppear { focused = true }
    }

    private func confirm() {
        guard !busy, !password.isEmpty else { return }
        busy = true
        Task {
            error = await delete(password)
            busy = false
            if error == nil { dismiss() }
        }
    }
}

/// Rename this Mac, starting from its current name. (A SwiftUI alert's text
/// field ignores its starting text on macOS, so this is a sheet.)
private struct RenameSheet: View {
    let current: String
    /// Renames; returns what went wrong, or nil.
    let rename: (String) async -> String?
    @Environment(\.dismiss) private var dismiss
    @State private var name: String
    @State private var error: String?
    @State private var busy = false
    @FocusState private var focused: Bool

    init(current: String, rename: @escaping (String) async -> String?) {
        self.current = current
        self.rename = rename
        _name = State(initialValue: current)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Rename this Mac").font(.headline)
                Text("The name your other devices see.").font(.system(size: 12)).foregroundStyle(.secondary)
            }
            TextField("Name", text: $name)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
                .onSubmit(save)
            if let error {
                Text(error).font(.system(size: 12)).foregroundStyle(Color.brandBad).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button(busy ? "Renaming…" : "Rename", action: save)
                    .keyboardShortcut(.defaultAction)
                    .disabled(busy || trimmed.isEmpty)
            }
        }
        .padding(20)
        .frame(width: 360)
        .onAppear { focused = true }
    }

    private var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func save() {
        guard !busy, !trimmed.isEmpty else { return }
        guard trimmed != current else { return dismiss() }
        busy = true
        Task {
            error = await rename(trimmed)
            busy = false
            if error == nil { dismiss() }
        }
    }
}

/// A shortcut box: click it and press the keys you want (Escape cancels,
/// Delete turns it off). The shortcuts are off while it listens.
private struct ShortcutField: View {
    @Environment(MacModel.self) private var model
    let action: ShortcutAction
    @State private var recording = false
    @State private var monitor: Any?

    var body: some View {
        let shortcut = model.settings.shortcuts[action]
        HStack(spacing: 6) {
            Text(recording ? "Press keys…" : shortcut?.label ?? "Off")
                .fontWeight(shortcut == nil || recording ? .regular : .medium)
                .foregroundStyle(shortcut == nil || recording ? .secondary : .primary)
            Spacer(minLength: 0)
            if shortcut != nil, !recording {
                Button {
                    model.update { $0.shortcuts[action] = nil }
                } label: {
                    Image(systemName: "xmark").font(.system(size: 9, weight: .bold))
                }
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
                .help("Turn off")
                .accessibilityLabel("Turn off \(action.title)")
            }
        }
        .padding(.leading, 10)
        .padding(.trailing, 7)
        .frame(width: 118, height: 24)
        .background(RoundedRectangle(cornerRadius: 6).fill(Color.macField))
        .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(recording ? Color.brandAccent : Color.macFieldBorder, lineWidth: recording ? 2 : 1))
        .contentShape(Rectangle())
        .onTapGesture { recording ? stop() : start() }
        .onDisappear { stop() }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(action.title) shortcut, \(shortcut?.label ?? "off")")
        .accessibilityAddTraits(.isButton)
    }

    private func start() {
        recording = true
        model.setRecordingShortcut(true)
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            switch Int(event.keyCode) {
            case kVK_Escape:
                stop()
            case kVK_Delete, kVK_ForwardDelete:
                model.update { $0.shortcuts[action] = nil }
                stop()
            default:
                guard let shortcut = Shortcut(event: event) else { return nil }
                model.update { settings in
                    // One shortcut does one thing: take it off another action.
                    for other in ShortcutAction.allCases where settings.shortcuts[other] == shortcut {
                        settings.shortcuts[other] = nil
                    }
                    settings.shortcuts[action] = shortcut
                }
                stop()
            }
            return nil
        }
    }

    private func stop() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        if recording {
            recording = false
            model.setRecordingShortcut(false)
        }
    }
}
