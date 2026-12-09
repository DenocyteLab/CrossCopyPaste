import CrossCopyPasteCore
import SwiftUI

/// After scanning a device QR code (or pasting a setup code): confirm, connect,
/// confirm whose account it is, done.
struct JoinSheet: View {
    let code: SetupCode
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var connecting = false
    /// Connecting: stopped (and what it got given up) if the sheet closes.
    @State private var connection: Task<Void, Never>?
    /// Connected, but not saved: the account is yet to be confirmed.
    @State private var joined: Joining?
    @State private var expired = false
    @State private var done = false
    @State private var error: String?

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Button { dismiss() } label: {
                    Image(systemName: "xmark")
                        .font(.body.weight(.semibold))
                        .foregroundStyle(Color.brandSecondary)
                        .frame(width: 44, height: 44)
                        .background(Circle().fill(Color.brandField))
                }
                .accessibilityLabel("Cancel")
                Spacer()
            }
            ScrollView {
                if done {
                    doneView
                } else if let joined {
                    accountView(joined)
                } else if expired || code.isExpired {
                    expiredView
                } else {
                    confirmView
                }
            }
        }
        .padding(20)
        .background(Color.brandCard.ignoresSafeArea())
        .interactiveDismissDisabled(connecting)
        .onDisappear {
            connection?.cancel()
            joined?.release()
            joined = nil
        }
    }

    private var confirmView: some View {
        VStack(spacing: 18) {
            AppIconTile(size: 60)
                .padding(.top, 8)
            Text("Add This iPhone?")
                .font(.title.bold())
                .multilineTextAlignment(.center)
            rows {
                row("Joins", code.host)
                Divider()
                row("As", code.name)
            }
            WarningNote(text: "**Only continue if you just chose Add device yourself.** Whoever made this code can read what this iPhone sends.")
            TimelineView(.periodic(from: .now, by: 15)) { context in
                Text("\(Labels.left(code.expires.timeIntervalSince(context.date))) left")
                    .font(.footnote)
                    .foregroundStyle(Color.brandSecondary)
            }
            errorText
            VStack(spacing: 4) {
                Button {
                    connect()
                } label: {
                    if connecting {
                        ProgressView().tint(Color.brandOnAccent)
                    } else {
                        Text("Connect")
                    }
                }
                .buttonStyle(CapsuleButtonStyle())
                Button("Cancel") { dismiss() }.frame(minHeight: 44)
            }
            .disabled(connecting)
        }
    }

    /// Then: whose account it is, before this iPhone joins it.
    private func accountView(_ joined: Joining) -> some View {
        VStack(spacing: 18) {
            AppIconTile(size: 60)
                .padding(.top, 8)
            Text("Join This Account?")
                .font(.title.bold())
                .multilineTextAlignment(.center)
            rows {
                row("Account", joined.account)
                Divider()
                row("On", joined.code.host)
            }
            if joined.changesCertificate(of: model.state.setup) {
                note(Text("This server’s certificate changed. Join only if you set it up again."))
            } else if let leaves = Joining.leaves(model.state.setup) {
                note(Text("This iPhone leaves \(leaves)."))
            }
            WarningNote(text: "**Is this your account?** If you don’t know it, choose Cancel.")
            VStack(spacing: 4) {
                Button("Join This Account") { save(joined) }
                    .buttonStyle(CapsuleButtonStyle())
                Button("Cancel") { dismiss() }.frame(minHeight: 44)
            }
        }
    }

    /// The line under the rows: what joining leaves, or why it asks.
    private func note(_ text: Text) -> some View {
        text
            .font(.subheadline)
            .foregroundStyle(Color.brandSecondary)
            .multilineTextAlignment(.center)
    }

    private func rows(@ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 0) { content() }
            .background(RoundedRectangle(cornerRadius: 18, style: .continuous).fill(Color.brandField))
    }

    /// The value is shown whole: the start of a long address can look like another's.
    private func row(_ label: LocalizedStringKey, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).font(.footnote).foregroundStyle(Color.brandSecondary)
            Text(verbatim: value).fontWeight(.semibold).fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var errorText: some View {
        if let error {
            Text(error)
                .font(.footnote)
                .foregroundStyle(Color.brandBad)
                .multilineTextAlignment(.center)
        }
    }

    private var doneView: some View {
        result(
            icon: "checkmark", tint: .brandOk, background: .brandOkSoft,
            title: "This iPhone is set up",
            detail: "Try it: copy something on another device, then tap **Receive**.",
            button: "Done"
        )
    }

    private var expiredView: some View {
        result(
            icon: "clock", tint: .brandWarn, background: .brandChip,
            title: "This setup code expired",
            detail: "Setup codes work for 10 minutes. Add the device again in the web UI for a new one.",
            button: "Close"
        )
    }

    private func result(icon: String, tint: Color, background: Color, title: String, detail: LocalizedStringKey, button: String) -> some View {
        VStack(spacing: 14) {
            Image(systemName: icon)
                .font(.system(size: 34, weight: .semibold))
                .foregroundStyle(tint)
                .frame(width: 76, height: 76)
                .background(Circle().fill(background))
                .padding(.top, 28)
                .accessibilityHidden(true)
            Text(title)
                .font(.title.bold())
                .multilineTextAlignment(.center)
            Text(detail)
                .font(.subheadline)
                .foregroundStyle(Color.brandSecondary)
                .multilineTextAlignment(.center)
                .padding(.bottom, 12)
            Button(button) { dismiss() }
                .buttonStyle(CapsuleButtonStyle())
        }
    }

    private func connect() {
        guard !code.isExpired else {
            expired = true
            return
        }
        connecting = true
        error = nil
        connection = Task {
            defer { connecting = false }
            do {
                let got = try await Joining.connect(code)
                let setup = model.state.setup
                if Task.isCancelled || model.joining != code {
                    got.release() // closed meanwhile
                } else if got.staysWhere(setup) || (setup == nil && !got.isCloud) {
                    save(got)
                } else {
                    joined = got
                }
            } catch AppError.revoked {
                error = "The server doesn't know this setup code. It may have been used already, or it expired: add the device again in the web UI."
            } catch let e as AppError {
                error = e.errorDescription
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func save(_ joined: Joining) {
        self.joined = nil
        do {
            try model.join(joined)
            done = true
        } catch {
            // Not saved: nothing changed, and its place is given up again.
            joined.release()
            self.error = (error as? AppError)?.errorDescription ?? error.localizedDescription
        }
    }
}
