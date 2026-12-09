import AppKit
import CrossCopyPasteCore
import SwiftUI

/// First run: sign in to Cross Copy Paste Cloud (or create an account). With
/// "Use Your Own Server" (and "Set Up Again"): paste the setup code from the
/// web UI. Then whose account it is gets confirmed.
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
                    : model.unlocking != nil
                    ? "Your password never leaves this Mac. After this, your passkey unlocks your clips here by itself."
                    : "Your password never leaves this Mac. Passwords and iCloud Keychain can fill it in.")
                    .fixedSize(horizontal: false, vertical: true)
            }
            .font(.system(size: 12))
            .foregroundStyle(.secondary)

            if model.unlocking != nil {
                // Only Unlock or Sign Out, above.
            } else if model.ownServer {
                Divider()
                HStack(spacing: 4) {
                    Text("No server yet?").foregroundStyle(.secondary)
                    Link("Setup guide", destination: URL(string: "https://crosscopypaste.com/guides/self-host")!)
                    if !model.isSetUp, model.joining == nil {
                        Text("·").foregroundStyle(.secondary)
                        Button("Back to Cross Copy Paste Cloud") { model.ownServer = false }.buttonStyle(.link)
                    }
                }
                .font(.system(size: 12))
                .frame(maxWidth: .infinity)
            } else {
                Divider()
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
                    TextField("ccopy2-…", text: $model.setupText)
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
                if joining.changesCertificate(of: model.state.setup) {
                    // Why it asks, rather than the same address twice.
                    Divider()
                    Text("This server’s certificate changed. Join only if you set it up again.")
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 10)
                } else if let leaves = Joining.leaves(model.state.setup) {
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
