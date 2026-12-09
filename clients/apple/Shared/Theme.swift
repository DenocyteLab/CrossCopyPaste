import SwiftUI
#if canImport(UIKit)
import UIKit
typealias PlatformColor = UIColor
#else
import AppKit
typealias PlatformColor = NSColor
#endif

// Colours from the app icon (orange #FEA001, yellow #FEE27B, charcoal), as in
// the web UI and the Android app; each has a light and a dark shade. Shared by
// the iPhone and Mac apps.

extension PlatformColor {
    convenience init(hex: UInt32) {
        self.init(
            red: CGFloat((hex >> 16) & 0xFF) / 255,
            green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255,
            alpha: 1
        )
    }
}

extension Color {
    init(light: UInt32, dark: UInt32) {
        #if canImport(UIKit)
        self.init(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(hex: dark) : UIColor(hex: light) })
        #else
        self.init(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? NSColor(hex: dark) : NSColor(hex: light)
        })
        #endif
    }

    static let brandAccent = Color(light: 0xFEA001, dark: 0xFEA001)
    static let brandOnAccent = Color(light: 0x231E17, dark: 0x231E17)
    static let brandYellow = Color(light: 0xFEE27B, dark: 0xFEE27B)
    static let brandBackground = Color(light: 0xFFFBF3, dark: 0x0C0A08)
    static let brandCard = Color(light: 0xFFFFFF, dark: 0x1C1813)
    static let brandField = Color(light: 0xFFF3DD, dark: 0x2A241C)
    static let brandText = Color(light: 0x231E17, dark: 0xF8F2E7)
    static let brandSecondary = Color(light: 0x6F6556, dark: 0xADA291)
    static let brandAccentText = Color(light: 0xA35C00, dark: 0xFFB52E)
    static let brandChip = Color(light: 0xFFF1C9, dark: 0x2B2314)
    static let brandOk = Color(light: 0x0E7A41, dark: 0x3DDC84)
    static let brandOkSoft = Color(light: 0xE3F5EA, dark: 0x12291B)
    static let brandWarn = Color(light: 0xB86E00, dark: 0xFFB020)
    static let brandWarnSoft = Color(light: 0xFFF6E0, dark: 0x2A2214)
    static let brandWarnBorder = Color(light: 0xF0D9A6, dark: 0x5A4520)
    static let brandWarnText = Color(light: 0x5A4520, dark: 0xF8E3B8)
    static let brandBad = Color(light: 0xB42318, dark: 0xFF6B5E)
    static let brandBadSoft = Color(light: 0xFDECEA, dark: 0x2E1714)
    // The local / web badge.
    static let brandLocal = Color(light: 0x157A43, dark: 0x3DDC84)
    static let brandLocalSoft = Color(light: 0xD9F3E3, dark: 0x173B26)
    static let brandWeb = Color(light: 0x2563C9, dark: 0x7DB4FF)
    static let brandWebSoft = Color(light: 0xDCE9FB, dark: 0x16304F)
}

/// The app icon's two pages, drawn on its 512-unit grid.
struct LogoView: View {
    var size: CGFloat = 64

    var body: some View {
        Canvas { context, canvasSize in
            let s = canvasSize.width / 512
            func at(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: x * s, y: y * s) }
            let back = Path { p in
                p.move(to: at(54.3, 102.1))
                p.addLine(to: at(234.7, 73.5))
                p.addCurve(to: at(308.3, 127), control1: at(269.8, 68), control2: at(302.8, 91.9))
                p.addLine(to: at(351.9, 401.8))
                p.addCurve(to: at(298.4, 475.4), control1: at(357.4, 436.9), control2: at(333.5, 469.9))
                p.addLine(to: at(117.9, 504))
                p.addCurve(to: at(44.3, 450.5), control1: at(82.8, 509.6), control2: at(49.9, 485.6))
                p.addLine(to: at(0.8, 175.7))
                p.addCurve(to: at(54.3, 102.1), control1: at(-4.8, 140.6), control2: at(19.2, 107.7))
                p.closeSubpath()
            }
            let front = Path { p in
                p.move(to: at(261.1, 7.5))
                p.addLine(to: at(415.9, 23.8))
                p.addLine(to: at(512, 142.5))
                p.addLine(to: at(486.2, 388.2))
                p.addCurve(to: at(415.4, 445.4), control1: at(482.5, 423.5), control2: at(450.8, 449.2))
                p.addLine(to: at(217.2, 424.6))
                p.addCurve(to: at(160, 353.9), control1: at(181.9, 420.9), control2: at(156.2, 389.2))
                p.addLine(to: at(190.3, 64.8))
                p.addCurve(to: at(261.1, 7.5), control1: at(194, 29.5), control2: at(225.7, 3.8))
                p.closeSubpath()
            }
            let fold = Path { p in
                p.move(to: at(415.9, 23.8))
                p.addLine(to: at(512, 142.5))
                p.addLine(to: at(449.7, 135.9))
                p.addCurve(to: at(409.4, 86.1), control1: at(424.8, 133.3), control2: at(406.8, 111))
                p.closeSubpath()
            }
            let backLines = Path { p in
                p.move(to: at(85.3, 271.7)); p.addLine(to: at(202.2, 253.1))
                p.move(to: at(99.9, 363.9)); p.addLine(to: at(216.8, 345.4))
            }
            let frontLines = Path { p in
                p.move(to: at(248.1, 210.8)); p.addLine(to: at(427.7, 229.6))
                p.move(to: at(238.3, 303.7)); p.addLine(to: at(353.9, 315.8))
            }
            let ink = GraphicsContext.Shading.color(Color(red: 0x38 / 255, green: 0x38 / 255, blue: 0x38 / 255))
            let stroke = StrokeStyle(lineWidth: 35.3 * s, lineCap: .round)
            context.fill(back, with: .color(.brandAccent))
            context.stroke(backLines, with: ink, style: stroke)
            context.fill(front, with: .color(.brandYellow))
            context.fill(fold, with: .color(.brandAccent))
            context.stroke(frontLines, with: ink, style: stroke)
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// The logo on the app icon's dark tile.
struct AppIconTile: View {
    var size: CGFloat = 96

    var body: some View {
        RoundedRectangle(cornerRadius: size * 0.23, style: .continuous)
            .fill(LinearGradient(colors: [Color(light: 0x2C2721, dark: 0x2C2721), Color(light: 0x16130F, dark: 0x16130F)], startPoint: .top, endPoint: .bottom))
            .frame(width: size, height: size)
            .overlay(LogoView(size: size * 0.66))
            .shadow(color: .black.opacity(0.35), radius: size * 0.1, y: size * 0.05)
            .accessibilityHidden(true)
    }
}

/// "Only continue if…": a warning on a soft amber card.
struct WarningNote: View {
    let text: LocalizedStringKey

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Image(systemName: "exclamationmark.triangle")
                .foregroundStyle(Color.brandWarn)
                .accessibilityHidden(true)
            Text(text)
                .foregroundStyle(Color.brandWarnText)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .font(.subheadline)
        .padding(.horizontal, 16)
        .padding(.vertical, 14)
        .background(RoundedRectangle(cornerRadius: 16, style: .continuous).fill(Color.brandWarnSoft))
        .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color.brandWarnBorder))
    }
}

/// The orange capsule (or, unfilled, a card-coloured one) used for main actions.
struct CapsuleButtonStyle: ButtonStyle {
    var filled = true
    /// Unfilled, with an orange outline instead of the card colour.
    var outlined = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.headline)
            .frame(maxWidth: .infinity, minHeight: 52)
            .foregroundStyle(filled ? Color.brandOnAccent : Color.brandAccentText)
            .background(Capsule().fill(filled ? Color.brandAccent : outlined ? Color.clear : Color.brandField))
            .overlay { if outlined { Capsule().strokeBorder(Color.brandAccent, lineWidth: 1.5) } }
            .contentShape(Capsule())
            .opacity(configuration.isPressed ? 0.75 : 1)
    }
}
