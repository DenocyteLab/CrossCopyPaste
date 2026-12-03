import SwiftUI

/// "Use Your Own Server" (and "Set Up Again"): how to set this iPhone up with
/// a setup code from your server's web UI.
struct WelcomeView: View {
    @Environment(AppModel.self) private var model
    @State private var noCode = false

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                AppIconTile(size: 96)
                    .padding(.top, 40)
                Text("Cross Copy Paste")
                    .font(.largeTitle.bold())
                    .multilineTextAlignment(.center)
                    .padding(.top, 22)
                Text("Your clipboard, on every device")
                    .foregroundStyle(Color.brandSecondary)
                    .padding(.top, 6)

                VStack(alignment: .leading, spacing: 8) {
                    Text("Set up this iPhone")
                        .font(.footnote)
                        .textCase(.uppercase)
                        .foregroundStyle(Color.brandSecondary)
                        .padding(.leading, 16)
                        .accessibilityAddTraits(.isHeader)
                    VStack(spacing: 0) {
                        StepRow(number: 1, text: "On your computer, open your server's web UI and choose **Add device**.")
                        Divider().padding(.leading, 58)
                        StepRow(number: 2, text: "Scan the QR code with the **Camera** app.")
                        Divider().padding(.leading, 58)
                        StepRow(number: 3, text: "Tap **Open Cross Copy Paste**, then **Connect**.")
                    }
                    .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
                    Text("Clips are encrypted on your devices. The server only ever sees scrambled data.")
                        .font(.footnote)
                        .foregroundStyle(Color.brandSecondary)
                        .padding(.horizontal, 16)
                }
                .padding(.top, 36)

                if model.state.setup != nil || model.ownServer {
                    Button("Back") {
                        model.settingUpAgain = false
                        model.ownServer = false
                    }
                        .frame(minHeight: 44)
                        .padding(.top, 16)
                }
            }
            .padding(.horizontal, 20)
            .padding(.bottom, 24)
        }
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 10) {
                if noCode {
                    Text("The clipboard doesn't hold a setup code. Copy it from the web UI's Add device window, then try again.")
                        .font(.footnote)
                        .foregroundStyle(Color.brandBad)
                        .multilineTextAlignment(.center)
                }
                Button {
                    noCode = !model.pasteSetupCode()
                } label: {
                    Label("Paste Setup Code", systemImage: "doc.on.clipboard")
                }
                .buttonStyle(CapsuleButtonStyle())
                Link("No server yet? Setup Guide", destination: URL(string: "https://crosscopypaste.com/guides/self-host")!)
                    .font(.subheadline)
                    .frame(minHeight: 44)
            }
            .padding(.horizontal, 20)
            .padding(.top, 8)
            .background(Color.brandBackground)
        }
        .background(Color.brandBackground.ignoresSafeArea())
    }
}

/// A numbered step. Baseline-aligned, so the number sits level with the first line.
struct StepRow: View {
    let number: Int
    let text: LocalizedStringKey

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 14) {
            Text("\(number)")
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(Color.brandOnAccent)
                .frame(width: 28, height: 28)
                .background(Circle().fill(Color.brandAccent))
                .accessibilityHidden(true)
            Text(text)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
    }
}
