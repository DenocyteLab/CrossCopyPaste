import Foundation

/// What the web UI gives a new device (docs/protocol.md): its server, a one-time
/// token, a one-time secret, which opens the content key that the server hands
/// out for the token, and its name, as `ccopy2-<base64url JSON>`. It arrives as a
/// link, `https://crosscopypaste.com/join#…` (the Cloud's QR code, which opens
/// the app itself) or `ccopy://setup#…` (the join page's button), or pasted.
public struct SetupCode: Equatable, Sendable, Identifiable {
    public let url: URL
    public let token: String
    /// Opens the content key.
    public let secret: Data
    public let name: String
    /// When the token lapses if unused.
    public let expires: Date
    /// The SHA-256 of the server's own CA certificate, if that's what it uses
    /// at `url`; nil otherwise.
    public var caSHA256: Data?

    public var id: String { token }

    /// "clips.example.com" or "192.168.1.10:8443".
    public var host: String { Client.host(of: url) }

    public var isExpired: Bool { Date() >= expires }

    /// Cross Copy Paste Cloud's, rather than your own server's.
    public var isCloud: Bool { url == CloudAPI.url }

    /// Whether a device set up at `url` (trusting `ca`; on the Cloud, in the
    /// account `email`) stays where it is by joining with this code, which
    /// connected trusting `joinedCA`, to the account `joinedEmail`: the same
    /// server, with the same certificate, and on the Cloud the same account.
    /// Anything else leaves that setup, so the apps ask first.
    public func keeps(url: URL, ca: Data?, email: String?, joinedCA: Data?, joinedEmail: String?) -> Bool {
        url == self.url && ca == joinedCA && (!isCloud || email == joinedEmail)
    }

    /// Whether a device set up at `url` (trusting `ca`) stays on that server
    /// by joining with this code, but trusting another certificate there
    /// (`joinedCA`): then that is why the apps ask, and the question says so,
    /// rather than the same address twice.
    public func changesCertificate(url: URL, ca: Data?, joinedCA: Data?) -> Bool {
        !isCloud && url == self.url && ca != joinedCA
    }

    private struct Payload: Decodable {
        let v: Int
        let u: String
        let t: String
        let k: String
        let n: String
        let e: Double
        let c: String?
    }

    /// Reads a setup code, or a link that carries one (`ccopy://setup#ccopy2-…`,
    /// `https://server/join#ccopy2-…`). Nil if `text` isn't one, or is a link to
    /// one server with a code for another.
    public static func parse(_ text: String?) -> SetupCode? {
        guard var raw = text?.trimmingCharacters(in: .whitespacesAndNewlines) else { return nil }
        var link = ""
        if let hash = raw.lastIndex(of: "#") {
            link = String(raw[..<hash])
            raw = String(raw[raw.index(after: hash)...])
        }
        let prefix = "ccopy2-"
        guard raw.hasPrefix(prefix),
              let json = Base64URL.decode(String(raw.dropFirst(prefix.count))),
              let p = try? JSONDecoder().decode(Payload.self, from: json),
              p.v == 2,
              isServerURL(p.u), let url = URL(string: p.u),
              !p.t.isEmpty, p.e > 0, p.e <= latest,
              !p.n.unicodeScalars.contains(where: isHidden),
              let secret = Base64URL.decode(p.k), secret.count == E2E.keyBytes,
              !link.lowercased().hasPrefix("https:") || link == p.u + "/join"
        else { return nil }
        var ca: Data?
        if let c = p.c {
            guard let sum = Base64URL.decode(c), sum.count == 32 else { return nil }
            // The Cloud's certificate is a public one.
            guard url != CloudAPI.url else { return nil }
            ca = sum
        }
        // A longer name (from a server that allows one) is cut, not refused.
        return SetupCode(url: url, token: p.t, secret: secret, name: DeviceName.cut(p.n), expires: Date(timeIntervalSince1970: p.e), caSHA256: ca)
    }

    /// A code's last second: the year 9999.
    private static let latest = 253_402_300_799.0

    /// Whether `s` is a server's address exactly as a browser writes it:
    /// `https://host[:port]`, in lower case, and nothing that could make it
    /// read as another one.
    static func isServerURL(_ s: String) -> Bool {
        let address = #/https://(\[[0-9a-f:.]+\]|[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?)*)(?::([1-9][0-9]{0,4}))?/#
        guard s.utf8.count <= 270, s.allSatisfy(\.isASCII), let m = s.wholeMatch(of: address) else { return false }
        guard m.1.count <= 253 else { return false }
        // The Cloud's host and its subdomains, on any port, are the Cloud: only
        // at its own address, or a code for it would count as somebody's own
        // server, with no account to show and a certificate of its own.
        let cloud = CloudAPI.url.host ?? ""
        if m.1 == cloud || m.1.hasSuffix("." + cloud) { return s == CloudAPI.url.absoluteString }
        guard let port = m.2 else { return true }
        return port != "443" && (Int(port) ?? 0) <= 65535
    }

    /// A character that changes how text reads without being seen.
    private static func isHidden(_ c: Unicode.Scalar) -> Bool {
        c.properties.generalCategory == .control || c.properties.generalCategory == .format
    }
}
