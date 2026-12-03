import AppKit
import CrossCopyPasteCore
import SwiftUI
import UniformTypeIdentifiers

/// First run: sign in to Cross Copy Paste Cloud (or create an account). With
/// "Use Your Own Server" (and "Set Up Again"): paste the setup code from the
/// web UI, and directly on the home network check the server's certificate next.
/// Last, whose account it is gets confirmed.
struct SetupView: View {
    @Environment(MacModel.self) private var model

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                LogoView(size: 40)
                VStack(alignment: .leading, spacing: 1) {
                    Text("Cross Copy Paste").font(.system(size: 17, weight: .semibold))
                    Text("Your clipboard, on every device").font(.system(size: 12)).foregroundStyle(.secondary)
                }
            }
            Group {
                if let joining = model.joining {
                    JoinStep(joining: joining)
                } else if let trusting = model.trusting {
                    TrustStep(trust: trusting)
                } else if model.ownServer {
                    CodeStep()
                } else {
                    CloudStep()
                }
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 18)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 12).fill(Color.macGroup))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Color.macGroupBorder))

            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "lock").foregroundStyle(Color.brandAccentText)
                Text(model.ownServer
                    ? "Clips are encrypted on your devices. The server, and anything in between, only ever sees scrambled data."
                    : "Your password never leaves this Mac. Passwords and iCloud Keychain can fill it in.")
                    .fixedSize(horizontal: false, vertical: true)
            }
            .font(.system(size: 12))
            .foregroundStyle(.secondary)

            Divider()
            if model.ownServer {
                HStack(spacing: 4) {
                    Text("No server yet?").foregroundStyle(.secondary)
                    Link("Setup guide", destination: URL(string: "https://crosscopypaste.com/guides/self-host")!)
                    if !model.isSetUp, model.trusting == nil, model.joining == nil {
                        Text("·").foregroundStyle(.secondary)
                        Button("Back to Cross Copy Paste Cloud") { model.ownServer = false }.buttonStyle(.link)
                    }
                }
                .font(.system(size: 12))
                .frame(maxWidth: .infinity)
            } else {
                HStack(spacing: 4) {
                    Text("Self-Hosting?").foregroundStyle(.secondary)
                    Button("Use Your Own Server") { model.ownServer = true }.buttonStyle(.link)
                }
                .font(.system(size: 13))
                .frame(maxWidth: .infinity)
            }
        }
        .padding(EdgeInsets(top: 22, leading: 26, bottom: 20, trailing: 26))
        .frame(width: 540)
        .tint(.brandAccentText)
    }
}

private struct CodeStep: View {
    @Environment(MacModel.self) private var model
    @FocusState private var focused: Bool

    var body: some View {
        @Bindable var model = model
        let code = SetupCode.parse(model.setupText)
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Set up this Mac").font(.system(size: 20, weight: .semibold))
                Text("It takes a minute, and you only do it once.").foregroundStyle(.secondary)
            }
            VStack(alignment: .leading, spacing: 10) {
                Step(number: 1, text: "On any device, open your server's web UI and choose **Add device**.")
                Step(number: 2, text: "Name this Mac, choose **Copy** next to its setup code, and paste it here.")
            }
            VStack(alignment: .leading, spacing: 6) {
                Text("Setup code").font(.system(size: 12, weight: .semibold)).foregroundStyle(.secondary)
                HStack(spacing: 6) {
                    TextField("ccopy1-…", text: $model.setupText)
                        .textFieldStyle(.plain)
                        .font(.system(size: 12, design: .monospaced))
                        .focused($focused)
                        .onSubmit { Task { await model.connect() } }
                    Button("Paste ⌘V") {
                        if let text = NSPasteboard.general.string(forType: .string) { model.setupText = text }
                    }
                    .controlSize(.small)
                }
                .padding(.leading, 12)
                .padding(.trailing, 5)
                .frame(height: 38)
                .background(RoundedRectangle(cornerRadius: 9).fill(Color.macField))
                .overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(Color.brandAccent, lineWidth: 2))
            }
            if let error = model.setupError {
                Text(error).font(.system(size: 12)).foregroundStyle(Color.brandBad).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 12) {
                Button(model.connecting ? "Connecting…" : "Connect") { Task { await model.connect() } }
                    .buttonStyle(PillButtonStyle())
                    .disabled(model.connecting || model.setupText.isEmpty)
                if let code {
                    TimelineView(.periodic(from: .now, by: 1)) { context in
                        let left = code.expires.timeIntervalSince(context.date)
                        Text(left > 0 ? "For \(code.name) on \(code.host) · \(Labels.left(left)) left" : "This code has expired. Add this Mac again in the web UI.")
                            .font(.system(size: 12))
                            .foregroundStyle(left > 0 ? Color.secondary : Color.brandBad)
                    }
                }
            }
        }
        .onAppear { focused = true }
    }
}

private struct JoinStep: View {
    @Environment(MacModel.self) private var model
    let joining: Joining

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Join this account?").font(.system(size: 20, weight: .semibold))
            VStack(spacing: 0) {
                row("Account", joining.account)
                Divider()
                row("On", joining.code.host)
                if let leaves = Joining.leaves(model.state.setup) {
                    Divider()
                    row("This Mac leaves", leaves)
                }
            }
            .background(RoundedRectangle(cornerRadius: 10).fill(Color.macField))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.macFieldBorder))
            WarningNote(text: "**Only continue if you just chose Add device yourself.** Whoever made this code can read what this Mac sends.")
            HStack(spacing: 14) {
                Button("Join This Account") { model.join() }
                    .buttonStyle(PillButtonStyle())
                Button("Cancel") { model.cancelJoin() }.buttonStyle(.link)
            }
        }
    }

    /// The value is shown whole: the start of a long address can look like another's.
    private func row(_ label: LocalizedStringKey, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label).foregroundStyle(.secondary).frame(width: 110, alignment: .leading)
            Text(verbatim: value).fontWeight(.semibold).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }
}

private struct TrustStep: View {
    @Environment(MacModel.self) private var model
    let trust: MacModel.Trust

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Trust your server’s certificate?").font(.system(size: 20, weight: .semibold))
            (Text("You’re reaching ") + Text(trust.code.host).fontWeight(.semibold)
                + Text(" directly on your network, where it uses its own certificate. Check that this fingerprint matches the one in the server log:"))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 12) {
                Image(systemName: "checkmark.shield").font(.system(size: 18)).foregroundStyle(Color.brandAccentText)
                Text(Self.twoLines(trust.fingerprint))
                    .font(.system(size: 12, design: .monospaced))
                    .lineSpacing(3)
                    .textSelection(.enabled)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 10).fill(Color.macField))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.macFieldBorder))
            Text("Cross Copy Paste trusts it for this server only; nothing is added to your Mac’s keychain. Through a tunnel with a public address, like a Cloudflare Tunnel, this isn’t needed.")
                .font(.system(size: 12))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let error = model.setupError {
                Text(error).font(.system(size: 12)).foregroundStyle(Color.brandBad).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 10) {
                Button(model.connecting ? "Connecting…" : "Trust and Connect") { Task { await model.trust() } }
                    .buttonStyle(PillButtonStyle())
                    .disabled(model.connecting)
                Button("Choose ca.crt…") { chooseFile() }.disabled(model.connecting)
                Spacer()
                Button("Back") { model.cancelTrust() }.buttonStyle(.link)
            }
        }
    }

    /// The fingerprint in two halves of 16 bytes, as the server log prints it.
    static func twoLines(_ fingerprint: String) -> String {
        let parts = fingerprint.split(separator: ":")
        guard parts.count > 16 else { return fingerprint }
        return parts[..<16].joined(separator: ":") + ":\n" + parts[16...].joined(separator: ":")
    }

    private func chooseFile() {
        let panel = NSOpenPanel()
        panel.title = "Choose the server’s ca.crt"
        panel.message = "It’s in the server’s data folder."
        panel.allowedContentTypes = [UTType(filenameExtension: "crt") ?? .data, UTType(filenameExtension: "pem") ?? .data, .x509Certificate]
        panel.allowsMultipleSelection = false
        guard panel.runModal() == .OK, let url = panel.url else { return }
        Task { await model.trust(file: url) }
    }
}

private struct Step: View {
    let number: Int
    let text: LocalizedStringKey

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text("\(number)")
                .font(.system(size: 12, weight: .bold))
                .foregroundStyle(Color.brandAccentText)
                .frame(width: 24, height: 24)
                .background(Circle().fill(Color.brandChip))
                .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 4 }
            Text(text).fixedSize(horizontal: false, vertical: true)
        }
    }
}
