import Foundation

/// Wording shared with the web UI and the Android app.
public enum Labels {
    /// "1 character", "1,204 characters".
    public static func chars(_ n: Int) -> String {
        if n == 1 { return "1 character" }
        let formatter = NumberFormatter()
        formatter.numberStyle = .decimal
        formatter.locale = Locale(identifier: "en_US")
        return "\(formatter.string(from: NSNumber(value: n)) ?? String(n)) characters"
    }

    /// "windows/0.2.0" → "Windows app". Nil for the web UI, which sends none.
    public static func app(_ app: String?) -> String? {
        guard let name = app?.split(separator: "/").first.map(String.init), !name.isEmpty else { return nil }
        switch name {
        case "android": return "Android app"
        case "ios": return "iPhone app"
        case "windows": return "Windows app"
        case "ccopy", "linux": return "Linux app"
        case "macos": return "Mac app"
        default: return name
        }
    }

    /// "Just now", "2 min ago", "3 h ago", "Yesterday", "3 days ago", or a date.
    public static func ago(_ then: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let seconds = min(max(0, now.timeIntervalSince(then)), 1e11)
        if seconds < 60 { return "Just now" }
        if seconds < 3600 { return "\(Int(seconds / 60)) min ago" }
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: then), to: calendar.startOfDay(for: now)).day ?? 0
        switch days {
        case 0: return "\(Int(seconds / 3600)) h ago"
        case 1: return "Yesterday"
        case 2 ..< 7: return "\(days) days ago"
        default:
            let f = DateFormatter()
            f.dateStyle = .medium
            f.timeStyle = .none
            return f.string(from: then)
        }
    }

    /// Time left: "45 s", "8 min", "1 h 20 min".
    public static func left(_ interval: TimeInterval) -> String {
        let s = Int(min(max(0, interval), 1e9).rounded(.up))
        if s < 60 { return "\(s) s" }
        let m = (s + 59) / 60
        if m < 60 { return "\(m) min" }
        return m % 60 == 0 ? "\(m / 60) h" : "\(m / 60) h \(m % 60) min"
    }
}
