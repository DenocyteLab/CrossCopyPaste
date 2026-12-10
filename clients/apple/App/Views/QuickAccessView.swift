import SwiftUI
import UIKit

/// How to send and receive without opening the app.
struct QuickAccessView: View {
    enum Topic: Hashable {
        case paste, controls, backTap, share
    }

    var scrollTo: Topic?
    /// Settings lists Paste from Other Apps only once iOS has asked, so the
    /// guide to it waits for the first send (Clipboard).
    @AppStorage(Clipboard.readMark) private var readClipboard = false

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Text("Send and receive in one tap, from anywhere.")
                        .font(.subheadline)
                        .foregroundStyle(Color.brandSecondary)
                        .padding(.horizontal, 4)

                    if readClipboard {
                        PasteGuide()
                            .id(Topic.paste)
                    }

                    GuideCard(title: "Control Center", icon: "switch.2", tint: .brandAccent) {
                        Text("Open Control Center, tap **+**, then **Add a Control**. Search for Cross Copy Paste and add both:")
                        HStack(spacing: 36) {
                            ControlPreview(title: "Receive Clip", icon: "arrow.down", color: Color(light: 0xC08A00, dark: 0xFDD24A))
                            ControlPreview(title: "Send Clipboard", icon: "arrow.up", color: .brandAccent)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.top, 8)
                        .padding(.bottom, 4)
                        .accessibilityHidden(true)
                    }
                    .id(Topic.controls)

                    ShortcutGuide()

                    GuideCard(title: "Action button", icon: "button.horizontal.top.press", tint: .brandAccent) {
                        Text("On iPhone 15 Pro and later: **Settings › Action Button**, swipe to **Controls** and choose **Receive Clip**. To receive without opening the app, swipe to **Shortcut** instead and choose the shortcut above.")
                    }

                    GuideCard(title: "Back Tap", icon: "hand.tap", tint: Color(light: 0xFDD24A, dark: 0xFDD24A)) {
                        VStack(alignment: .leading, spacing: 8) {
                            NumberedLine(number: 1, text: "Make the **Receive Clip** shortcut above.")
                            NumberedLine(number: 2, text: "**Settings › Accessibility › Touch › Back Tap › Triple Tap**, and pick that shortcut.")
                        }
                    }
                    .id(Topic.backTap)

                    GuideCard(title: "Share sheet", icon: "square.and.arrow.up", tint: Color(light: 0xFFE7B0, dark: 0x3A3020), iconColor: .brandAccentText) {
                        Text("Select text in any app, tap **Share**, then **Cross Copy Paste**. It sends what you selected, not your clipboard.")
                    }
                    .id(Topic.share)
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 24)
            }
            .onAppear {
                if let scrollTo, scrollTo != .paste { proxy.scrollTo(scrollTo, anchor: .top) }
            }
        }
        .background(Color.brandBackground.ignoresSafeArea())
        .navigationTitle("Quick Access")
        .navigationBarTitleDisplayMode(.large)
        .toolbar(.visible, for: .navigationBar)
    }
}

private struct GuideCard<Content: View>: View {
    let title: String
    let icon: String
    let tint: Color
    var iconColor: Color = .brandOnAccent
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 12) {
                Image(systemName: icon)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(iconColor)
                    .frame(width: 34, height: 34)
                    .background(tint, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                    .accessibilityHidden(true)
                Text(title)
                    .font(.title3.weight(.semibold))
                    .accessibilityAddTraits(.isHeader)
            }
            content
                .font(.subheadline)
                .foregroundStyle(Color.brandSecondary)
                .tint(Color.brandText)
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.brandCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
    }
}

/// Sending reads the clipboard, which iOS asks about each time until it's
/// allowed in Settings (an app can't change that itself).
private struct PasteGuide: View {
    @Environment(\.openURL) private var openURL

    var body: some View {
        GuideCard(title: "Stop the paste question", icon: "doc.on.clipboard", tint: .brandAccent) {
            Text("Sending reads your clipboard, so your iPhone asks each time. You can turn that off:")
            VStack(alignment: .leading, spacing: 8) {
                NumberedLine(number: 1, text: "Tap **Open Settings** below.")
                NumberedLine(number: 2, text: "Tap **Paste from Other Apps**.")
                NumberedLine(number: 3, text: "Choose **Allow**.")
            }
            picture
            Button("Open Settings") {
                if let url = URL(string: UIApplication.openSettingsURLString) { openURL(url) }
            }
            .buttonStyle(CapsuleButtonStyle())
        }
    }

    /// What Settings shows, with Allow chosen.
    private var picture: some View {
        VStack(spacing: 0) {
            option("Ask")
            Divider().padding(.leading, 16)
            option("Deny")
            Divider().padding(.leading, 16)
            option("Allow", chosen: true)
        }
        .foregroundStyle(Color.primary)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Color(uiColor: .separator)))
        .accessibilityHidden(true)
    }

    private func option(_ title: String, chosen: Bool = false) -> some View {
        HStack {
            Text(title)
            Spacer()
            if chosen { Image(systemName: "checkmark").fontWeight(.semibold).foregroundStyle(Color.blue) }
        }
        .padding(.horizontal, 16)
        .frame(minHeight: 44)
    }
}

/// Receive Clip through a shortcut. The app's Control Center button opens the
/// app, because only the app in front may change the clipboard; Shortcuts may
/// do it in the background, so a shortcut receives right where you are.
private struct ShortcutGuide: View {
    @Environment(\.openURL) private var openURL

    var body: some View {
        GuideCard(title: "Receive without leaving your app", icon: "square.3.layers.3d", tint: .brandAccent) {
            Text("One-time setup · about a minute")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(Color.brandAccentText)
                .padding(.horizontal, 10)
                .padding(.vertical, 3)
                .background(Capsule().fill(Color.brandChip))
            Text("The **Receive Clip** button above opens Cross Copy Paste for a moment, because iOS only lets the app in front put text on the clipboard. Shortcuts can do it in the background. So it takes a minute to set up once, but after that the clip arrives right where you are, from the Action button, Back Tap or Control Center.")
            ShortcutPicture()
            HStack(spacing: 10) {
                if let link = Self.link {
                    Button("Add Shortcut") { openURL(link) }.buttonStyle(PillStyle(filled: true))
                }
                Button("Open Shortcuts") {
                    if let url = URL(string: "shortcuts://create-shortcut") { openURL(url) }
                }
                .buttonStyle(PillStyle(filled: false))
            }
            Text(Self.link == nil ? "Build it yourself:" : "**Add Shortcut** adds it in one tap. Or build it yourself:")
                .font(.footnote)
            VStack(alignment: .leading, spacing: 8) {
                NumberedLine(number: 1, text: "In **Shortcuts**, start a new shortcut and name it **Receive Clip**. Give it a symbol (**⌄ › Choose Icon**), so it looks sharp in Control Center.")
                NumberedLine(number: 2, text: "Add **Receive Clip** from Cross Copy Paste, and turn off **Show When Run**.")
                NumberedLine(number: 3, text: "Add **If**, and set it to **Receive Clip** **has any value**.")
                NumberedLine(number: 4, text: "Inside it, add **Copy to Clipboard**. To keep clips off your other Apple devices, tap **›** and turn on **Local Only**.")
                NumberedLine(number: 5, text: "Choose it for the Action button, Back Tap, or Control Center (**+ › Add a Control › Shortcut › Receive Clip**).")
            }
        }
        .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).strokeBorder(Color.brandAccent.opacity(0.4)))
    }

    /// The ready-made shortcut's iCloud link, for a build that sets
    /// CCOPY_SHORTCUT_LINK in Config/Signing.xcconfig. A shared shortcut names
    /// the app by its bundle ID, so it only works with the ID it was made with.
    static let link: URL? = {
        guard let raw = Bundle.main.object(forInfoDictionaryKey: "ShortcutLink") as? String,
              raw.hasPrefix("www.icloud.com/shortcuts/")
        else { return nil }
        return URL(string: "https://" + raw)
    }()
}

/// The shortcut as the Shortcuts app shows it.
private struct ShortcutPicture: View {
    private let card = Color(light: 0xFFFFFF, dark: 0x2C2C2E)

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(spacing: 8) {
                    AppIconTile(size: 24)
                    Text("Receive Clip").fontWeight(.semibold)
                }
                .padding(12)
                Divider()
                HStack {
                    Text("Show When Run")
                    Spacer()
                    Toggle("", isOn: .constant(false)).labelsHidden().allowsHitTesting(false)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
            }
            .background(card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            row {
                Step(symbol: "arrow.triangle.branch", fill: Color(light: 0x8E8E93, dark: 0x8E8E93))
                Text("If")
                Variable(text: "Receive Clip", app: true)
                Variable(text: "has any value", app: false)
            }
            row {
                Step(symbol: "doc.on.doc", fill: Color(light: 0x2F6FD6, dark: 0x2F6FD6))
                Text("Copy")
                Variable(text: "Receive Clip", app: true)
                Text("to clipboard")
                Image(systemName: "chevron.right.circle").foregroundStyle(Color(light: 0x0A64D6, dark: 0x4C9BFF))
            }
            .padding(.leading, 18)
            row {
                Step(symbol: "arrow.triangle.branch", fill: Color(light: 0x8E8E93, dark: 0x8E8E93))
                Text("End If")
            }
        }
        .font(.footnote)
        .foregroundStyle(Color(light: 0x1C1C1E, dark: 0xF2F2F7))
        .padding(10)
        .background(Color(light: 0xF2F2F7, dark: 0x000000), in: RoundedRectangle(cornerRadius: 16, style: .continuous))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("The shortcut: Receive Clip from Cross Copy Paste, with Show When Run off. Then, if Receive Clip has any value, copy Receive Clip to the clipboard.")
    }

    private func row<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        HStack(spacing: 6, content: content)
            .lineLimit(1)
            .minimumScaleFactor(0.75)
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    private struct Step: View {
        let symbol: String
        let fill: Color

        var body: some View {
            Image(systemName: symbol)
                .font(.caption.weight(.bold))
                .foregroundStyle(.white)
                .frame(width: 24, height: 24)
                .background(fill, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
        }
    }

    /// A blue token, like Shortcuts shows a variable or a choice.
    private struct Variable: View {
        let text: String
        let app: Bool

        var body: some View {
            HStack(spacing: 4) {
                if app { AppIconTile(size: 16) }
                Text(text)
            }
            .foregroundStyle(Color(light: 0x0A64D6, dark: 0x4C9BFF))
            .padding(.horizontal, 7)
            .padding(.vertical, 3)
            .background(Color(light: 0xE5EEFB, dark: 0x1F2A3A), in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        }
    }
}

/// A compact capsule button: orange for the main action, plain for the other.
private struct PillStyle: ButtonStyle {
    let filled: Bool

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.semibold))
            .padding(.horizontal, 18)
            .frame(minHeight: 44)
            .foregroundStyle(filled ? Color.brandOnAccent : Color.brandAccentText)
            .background(Capsule().fill(filled ? Color.brandAccent : Color.brandField))
            .opacity(configuration.isPressed ? 0.75 : 1)
            .contentShape(Capsule())
    }
}

/// What the control looks like in Control Center.
private struct ControlPreview: View {
    let title: String
    let icon: String
    let color: Color

    var body: some View {
        VStack(spacing: 8) {
            Image(systemName: icon)
                .font(.title2.weight(.semibold))
                .foregroundStyle(color)
                .frame(width: 62, height: 62)
                .background(Circle().fill(Color(light: 0xEFE6D6, dark: 0x3A3329)))
            Text(title).font(.footnote).foregroundStyle(Color.brandText)
        }
    }
}

private struct NumberedLine: View {
    let number: Int
    let text: LocalizedStringKey

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("\(number).").monospacedDigit()
            Text(text)
        }
    }
}
