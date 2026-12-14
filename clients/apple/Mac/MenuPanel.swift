import AppKit
import CrossCopyPasteCore
import SwiftUI

/// The panel under the menu bar icon: Send and Receive, the last clip and this Mac.
struct MenuPanel: View {
    @Environment(MacModel.self) private var model

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            header
            if !model.isSetUp {
                notSetUp
            } else if let problem = model.blockingProblem {
                ProblemCard(error: problem, cloud: model.isCloud,
                            update: model.updater.version == nil ? nil : { model.updater.install() },
                            updating: model.updater.busy) { model.setUpAgain() }
            } else {
                tiles
            }
            if model.isSetUp {
                SectionLabel(text: "Last clip")
                RowGroup { LastClipRow(last: model.state.lastClip) }
                SectionLabel(text: "This Mac")
                RowGroup { ThisMacRow(name: model.name, host: model.host, via: model.via, chipSize: 32) }
            }
            if model.isSetUp, model.updater.state != .upToDate {
                UpdateLine(updater: model.updater)
            }
            Divider().padding(.horizontal, -14)
            VStack(spacing: 0) {
                MenuRow(title: "Settings…", keys: "⌘S") { model.openSettings() }
                    .keyboardShortcut("s", modifiers: .command)
                // While no update is known: once one is, the card above offers it.
                // (The App Store updates its own copy.)
                if model.isSetUp, !Updater.fromAppStore, model.updater.state == .upToDate {
                    MenuRow(title: model.updater.asked.title, keys: "", disabled: model.updater.asked != .idle) {
                        Task { await model.checkForUpdates() }
                    }
                }
                MenuRow(title: "Quit Cross Copy Paste", keys: "⌘Q") { Quit.now() }
                    .keyboardShortcut("q", modifiers: .command)
            }
            .padding(.horizontal, -6)
            .padding(.bottom, -6)
        }
        .padding(14)
        .frame(width: 340)
    }

    private var header: some View {
        HStack(spacing: 10) {
            LogoView(size: 30)
            VStack(alignment: .leading, spacing: 1) {
                Text("Cross Copy Paste").font(.system(size: 14, weight: .semibold))
                HStack(spacing: 6) {
                    Circle().fill(statusColor).frame(width: 7, height: 7)
                    Text(statusText).lineLimit(1).truncationMode(.middle)
                }
                .font(.system(size: 12))
                .foregroundStyle(.secondary)
                .accessibilityElement(children: .combine)
            }
        }
    }

    private var statusText: String {
        guard model.isSetUp else { return "Not set up yet" }
        switch model.status {
        case .idle, .checking: return "Checking · \(model.host)"
        case .ready: return "Ready · \(model.host)"
        case .problem(.unreachable): return "Can't reach \(model.host)"
        case .problem(.revoked): return model.isCloud ? "Signed out" : "Removed · \(model.host)"
        case .problem(.untrusted): return "Certificate not trusted · \(model.host)"
        case .problem(let e): return e.title
        }
    }

    private var statusColor: Color {
        switch model.status {
        case .ready: .brandOk
        case .problem: .brandBad
        default: .secondary
        }
    }

    private var tiles: some View {
        HStack(spacing: 10) {
            Tile(title: "Send", subtitle: "Clipboard to your devices", icon: "arrow.up.right",
                 keys: model.settings.shortcuts[.sendClipboard]?.label, busy: model.sending,
                 fill: LinearGradient(colors: [Color(light: 0xFFB31A, dark: 0xFFB31A), Color(light: 0xF08A00, dark: 0xF08A00)], startPoint: .topLeading, endPoint: .bottomTrailing),
                 subtitleColor: Color(light: 0x4A3512, dark: 0x4A3512), bubble: .white.opacity(0.32)) {
                Task { await model.sendClipboard() }
            }
            Tile(title: "Receive", subtitle: "Latest clip to clipboard", icon: "arrow.down.left",
                 keys: model.settings.shortcuts[.receive]?.label, busy: model.receiving,
                 fill: LinearGradient(colors: [Color(light: 0xFFF1B8, dark: 0xFFF1B8), Color(light: 0xFDD24A, dark: 0xFDD24A)], startPoint: .topLeading, endPoint: .bottomTrailing),
                 subtitleColor: Color(light: 0x5A4520, dark: 0x5A4520), bubble: .white.opacity(0.5)) {
                Task { await model.receive() }
            }
        }
    }

    private var notSetUp: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Set up this Mac").font(.system(size: 14, weight: .semibold))
            Text("Sign in to Cross Copy Paste Cloud, or use a setup code from your own server, to start sending and receiving.")
                .font(.system(size: 12.5))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Button("Set Up…") { model.setUpAgain() }.buttonStyle(PillButtonStyle())
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 14).fill(Color.macGroup))
        .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Color.macGroupBorder))
    }
}

/// Send or Receive: a big coloured button with its shortcut.
private struct Tile<Fill: ShapeStyle>: View {
    let title: String
    let subtitle: String
    let icon: String
    let keys: String?
    let busy: Bool
    let fill: Fill
    let subtitleColor: Color
    let bubble: Color
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    ZStack {
                        Circle().fill(bubble)
                        if busy {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: icon).font(.system(size: 15, weight: .bold))
                        }
                    }
                    .frame(width: 34, height: 34)
                    Spacer()
                    if let keys {
                        Text(keys)
                            .font(.system(size: 11.5, weight: .semibold))
                            .padding(.horizontal, 7)
                            .padding(.vertical, 2)
                            .background(RoundedRectangle(cornerRadius: 6).fill(.white.opacity(0.4)))
                            .foregroundStyle(Color(light: 0x3A2C12, dark: 0x3A2C12))
                    }
                }
                Spacer(minLength: 0)
                VStack(alignment: .leading, spacing: 1) {
                    Text(title).font(.system(size: 16, weight: .semibold))
                    Text(subtitle)
                        .font(.system(size: 12))
                        .foregroundStyle(subtitleColor)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .foregroundStyle(Color(light: 0x2A2117, dark: 0x2A2117))
            .padding(.horizontal, 14)
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, minHeight: 120, maxHeight: 120, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 14).fill(fill))
            .contentShape(RoundedRectangle(cornerRadius: 14))
        }
        .buttonStyle(PressableStyle())
        .disabled(busy)
        .accessibilityLabel(keys.map { "\(title), \($0)" } ?? title)
    }
}

/// "This Mac was removed" (or its certificate isn't trusted, or it needs an
/// update), in place of the tiles.
struct ProblemCard: View {
    let error: AppError
    var cloud = false
    /// Too old, with a newer version on offer: Update installs it.
    var update: (() -> Void)? = nil
    /// That update is downloading or installing (its line below says how far).
    var updating = false
    let setUpAgain: () -> Void
    @Environment(\.openURL) private var openURL

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: "xmark")
                .font(.system(size: 15, weight: .bold))
                .foregroundStyle(Color(light: 0x231E17, dark: 0x231E17))
                .frame(width: 32, height: 32)
                .background(RoundedRectangle(cornerRadius: 10).fill(Color.brandBad))
            VStack(alignment: .leading, spacing: 3) {
                Text(error.title(cloud: cloud)).font(.system(size: 14, weight: .semibold))
                if let detail = error.detail(cloud: cloud) {
                    Text(detail).font(.system(size: 12.5)).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if case .tooOld = error {
                    if let update {
                        Button(updating ? "Updating…" : "Update", action: update)
                            .buttonStyle(PillButtonStyle())
                            .disabled(updating)
                            .padding(.top, 8)
                    } else {
                        Button("Download Update") { openURL(AppError.downloadPage) }.buttonStyle(PillButtonStyle()).padding(.top, 8)
                    }
                } else {
                    Button(cloud && error == .revoked ? "Sign In Again" : "Set Up Again", action: setUpAgain).buttonStyle(PillButtonStyle()).padding(.top, 8)
                }
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 14).fill(Color.brandBadSoft))
        .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(Color.brandBad.opacity(0.35)))
        .accessibilityElement(children: .contain)
    }
}

/// A newer version, from the website (Updater): Update, then how it's going,
/// or that it didn't work, with nothing changed.
private struct UpdateLine: View {
    let updater: Updater

    private var failed: Bool {
        if case .failed = updater.state { return true }
        return false
    }

    var body: some View {
        HStack(alignment: failed ? .top : .center, spacing: 11) {
            chip
            VStack(alignment: .leading, spacing: 2) { lines }
            Spacer(minLength: 8)
            if case .available = updater.state {
                Button("Update") { updater.install() }.buttonStyle(PillButtonStyle())
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 12).fill(failed ? Color.brandBadSoft : Color.brandWebSoft))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder((failed ? Color.brandBad : Color.brandWeb).opacity(0.35)))
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var chip: some View {
        switch updater.state {
        case .installing:
            ProgressView()
                .controlSize(.small)
                .frame(width: 32, height: 32)
                .background(RoundedRectangle(cornerRadius: 10).fill(Color.brandWeb.opacity(0.18)))
        case .failed:
            Chip(symbol: "exclamationmark", fill: Color.brandBad.opacity(0.18), tint: Color.brandBad, size: 32)
        default:
            Chip(symbol: "arrow.down", fill: Color.brandWeb.opacity(0.18), tint: Color.brandWeb, size: 32)
        }
    }

    @ViewBuilder private var lines: some View {
        switch updater.state {
        case .upToDate:
            EmptyView()
        case .available(let version):
            Text("Version \(version) is available").font(.system(size: 13, weight: .semibold))
            Text("You have \(Updater.current)").font(.system(size: 12)).foregroundStyle(.secondary)
        case .downloading(let version, let done):
            Text("Downloading \(version)… \(Int(done * 100))%").font(.system(size: 13, weight: .semibold))
            ProgressView(value: done)
                .progressViewStyle(.linear)
                .tint(Color.brandWeb)
                .padding(.top, 4)
        case .installing:
            Text("Installing…").font(.system(size: 13, weight: .semibold))
            Text("Cross Copy Paste restarts in a moment").font(.system(size: 12)).foregroundStyle(.secondary)
        case .failed:
            Text("The update couldn’t be installed.").font(.system(size: 13, weight: .semibold))
            Text("Nothing was changed.").font(.system(size: 12)).foregroundStyle(.secondary)
            HStack(spacing: 8) {
                Button("Try Again") { updater.install() }.buttonStyle(PillButtonStyle())
                Button("Download Instead") { updater.downloadInstead() }.buttonStyle(OutlinePillButtonStyle())
            }
            .padding(.top, 6)
        }
    }
}

/// Who sent the last clip, and when; or that this Mac sent it.
private struct LastClipRow: View {
    let last: LastClip?

    var body: some View {
        TimelineView(.periodic(from: .now, by: 30)) { context in
            HStack(spacing: 11) {
                if let last {
                    Chip(symbol: last.sent ? "arrow.up.right" : "arrow.down.left",
                         fill: last.sent ? Color.brandChip : Color.brandOkSoft,
                         tint: last.sent ? Color.brandAccentText : Color.brandOk, size: 32)
                    VStack(alignment: .leading, spacing: 1) {
                        if last.sent {
                            Text("Sent from this Mac").fontWeight(.semibold)
                        } else {
                            (Text(last.from ?? "Web browser").fontWeight(.semibold)
                                + Text(Labels.app(last.fromApp).map { " · \($0)" } ?? "").foregroundColor(.secondary))
                                .lineLimit(1)
                        }
                        Text("\(Labels.ago(last.at, now: context.date)) · \(Labels.chars(last.chars))")
                            .font(.system(size: 12))
                            .foregroundStyle(.secondary)
                    }
                } else {
                    Text("Nothing sent or received yet.").foregroundStyle(.secondary)
                }
                Spacer(minLength: 0)
            }
            .padding(.vertical, 9)
            .accessibilityElement(children: .combine)
        }
    }
}

/// This Mac's name and that it's encrypted, with the local / web badge on its
/// icon (self-hosted). The address is in the status line, so not here.
struct ThisMacRow<Trailing: View>: View {
    let name: String
    let host: String
    let via: String?
    var chipSize: CGFloat = 32
    @ViewBuilder var trailing: () -> Trailing

    var body: some View {
        HStack(spacing: chipSize > 32 ? 12 : 11) {
            Chip(symbol: "laptopcomputer", fill: Color.brandChip, tint: Color.brandAccentText, size: chipSize)
                .overlay(alignment: .bottomTrailing) {
                    if let via, via == "local" || via == "web" {
                        ViaBadge(local: via == "local", host: host).offset(x: 5, y: 5)
                    }
                }
            VStack(alignment: .leading, spacing: 1) {
                Text(name).font(.system(size: chipSize > 32 ? 14 : 13, weight: .semibold)).lineLimit(1)
                Label(host.isEmpty ? "Not set up yet" : "Encryption · End-to-end", systemImage: "lock")
                    .labelStyle(SmallIconLabelStyle())
                    .font(.system(size: 12))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 8)
            trailing()
        }
        .padding(.vertical, chipSize > 32 ? 12 : 9)
    }
}

extension ThisMacRow where Trailing == EmptyView {
    init(name: String, host: String, via: String?, chipSize: CGFloat = 32) {
        self.init(name: name, host: host, via: via, chipSize: chipSize) { EmptyView() }
    }
}

/// Wi-Fi when this Mac reaches the server on the home network, a globe through
/// a public address (as on the web UI's device list).
struct ViaBadge: View {
    let local: Bool
    let host: String

    var body: some View {
        Image(systemName: local ? "wifi" : "globe")
            .font(.system(size: 9, weight: .semibold))
            .foregroundStyle(local ? Color.brandLocal : Color.brandWeb)
            .frame(width: 18, height: 18)
            .background(Circle().fill(local ? Color.brandLocalSoft : Color.brandWebSoft))
            .background(Circle().fill(Color.macRing).padding(-2))
            .help(label)
            .accessibilityElement()
            .accessibilityLabel(label)
    }

    private var label: String {
        local ? "Local: connects at \(host), only on your home network" : "Web: connects through \(host), from anywhere"
    }
}

struct Chip: View {
    let symbol: String
    let fill: Color
    let tint: Color
    var size: CGFloat = 32

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.45, weight: .semibold))
            .foregroundStyle(tint)
            .frame(width: size, height: size)
            .background(RoundedRectangle(cornerRadius: size * 0.3).fill(fill))
            .accessibilityHidden(true)
    }
}

private struct SectionLabel: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.system(size: 11.5, weight: .semibold))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 2)
            .padding(.bottom, -6)
    }
}

private struct RowGroup<Content: View>: View {
    @ViewBuilder var content: () -> Content

    var body: some View {
        content()
            .padding(.horizontal, 12)
            .padding(.vertical, 2)
            .background(RoundedRectangle(cornerRadius: 12).fill(Color.macGroup))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Color.macGroupBorder))
    }
}

/// A row like a menu item: highlighted under the pointer, its shortcut on the right.
private struct MenuRow: View {
    let title: String
    let keys: String
    var disabled = false
    let action: () -> Void
    @State private var hovering = false

    var body: some View {
        Button(action: action) {
            HStack {
                Text(title).foregroundStyle(disabled ? .secondary : .primary)
                Spacer()
                Text(keys).foregroundStyle(.secondary)
            }
            .padding(.horizontal, 10)
            .frame(height: 28)
            .background(RoundedRectangle(cornerRadius: 7).fill(hovering && !disabled ? Color.macHover : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .onHover { hovering = $0 }
    }
}

struct SmallIconLabelStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 4) {
            configuration.icon.font(.system(size: 10, weight: .semibold))
            configuration.title
        }
    }
}

/// The orange capsule for a main action, at Mac size.
struct PillButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13, weight: .semibold))
            .padding(.horizontal, 16)
            .frame(height: 30)
            .foregroundStyle(Color(light: 0x2A2117, dark: 0x2A2117))
            .background(Capsule().fill(LinearGradient(colors: [Color(light: 0xFEA001, dark: 0xFEA001), Color(light: 0xFFC53D, dark: 0xFFC53D)], startPoint: .leading, endPoint: .trailing)))
            .opacity(!enabled ? 0.5 : configuration.isPressed ? 0.8 : 1)
            .contentShape(Capsule())
    }
}

/// A capsule outline: the second choice beside an orange one.
struct OutlinePillButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13, weight: .semibold))
            .padding(.horizontal, 14)
            .frame(height: 30)
            .overlay(Capsule().strokeBorder(Color.macFieldBorder))
            .opacity(configuration.isPressed ? 0.7 : 1)
            .contentShape(Capsule())
    }
}

private struct PressableStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.opacity(configuration.isPressed ? 0.85 : 1)
    }
}

extension Color {
    /// A colour with opacity, for each appearance.
    init(light: UInt32, _ lightAlpha: Double, dark: UInt32, _ darkAlpha: Double) {
        self.init(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
                ? NSColor(hex: dark).withAlphaComponent(darkAlpha)
                : NSColor(hex: light).withAlphaComponent(lightAlpha)
        })
    }

    static let macGroup = Color(light: 0xFFFFFF, 0.7, dark: 0xFFFFFF, 0.045)
    static let macGroupBorder = Color(light: 0x785A28, 0.12, dark: 0xFFECC8, 0.09)
    static let macField = Color(light: 0xFFFFFF, 1, dark: 0x000000, 0.28)
    static let macFieldBorder = Color(light: 0x785A28, 0.22, dark: 0xFFECC8, 0.16)
    static let macHover = Color(light: 0x000000, 0.05, dark: 0xFFFFFF, 0.08)
    static let macRing = Color(light: 0xF8F4EC, 1, dark: 0x29221A, 1)
}
