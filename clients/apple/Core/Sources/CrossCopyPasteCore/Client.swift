import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
#if canImport(Security)
import Security
#endif

/// What messages call this device.
public enum ThisDevice {
    #if os(macOS)
    public static let name = "Mac"
    #else
    public static let name = "iPhone"
    #endif
}

/// A problem worth showing as-is. The kind decides what the app offers to do.
public enum AppError: Error, Equatable, LocalizedError {
    /// No connection to the server.
    case unreachable(host: String)
    /// This device was revoked, or the secret was changed: set it up again.
    case revoked
    /// The server's certificate isn't trusted.
    case untrusted(host: String)
    /// A clip was sealed with a different key.
    case decrypt
    case notSetUp
    /// The account is suspended (the Cloud): the server's words, like
    /// "This account is suspended: write to support@…".
    case suspended(String)
    case message(String)

    /// A short headline.
    public var title: String {
        switch self {
        case .unreachable(let host): "Can't reach \(host)"
        case .revoked: "This \(ThisDevice.name) was removed"
        case .untrusted: "The server's certificate isn't trusted"
        case .decrypt: "A clip couldn't be decrypted"
        case .notSetUp: "Not set up yet"
        case .suspended: "This account is suspended"
        case .message(let text): text
        }
    }

    /// What it means and what to do.
    public var detail: String? {
        switch self {
        case .unreachable: "Check this \(ThisDevice.name)'s internet connection. Send and Receive work again as soon as it's back."
        case .revoked: "It was revoked in the web UI, or the secret was changed. Set it up again to keep using it."
        case .untrusted(let host): Self.untrustedDetail(host)
        case .decrypt: "It was sent with a different secret. If you changed the secret, set the device that sent it up again."
        case .notSetUp: "Open Cross Copy Paste and set this \(ThisDevice.name) up."
        case .suspended(let text): Self.afterColon(text)
        case .message: nil
        }
    }

    public var errorDescription: String? {
        if let detail { return "\(title). \(detail)" }
        return title
    }

    /// "This account is suspended: write to x@y." as "Write to x@y."; nil without a colon.
    private static func afterColon(_ text: String) -> String? {
        guard let colon = text.range(of: ": ") else { return nil }
        let rest = text[colon.upperBound...]
        return rest.prefix(1).uppercased() + rest.dropFirst()
    }

    private static func untrustedDetail(_ host: String) -> String {
        "The server's certificate changed, or this \(ThisDevice.name) doesn't know it. Set this \(ThisDevice.name) up again, with a new setup code from the web UI opened at https://\(host)."
    }
}

public struct DeviceInfo: Equatable, Sendable {
    public let id: String
    public let name: String
    /// "local" when this device reaches its own server directly on the home
    /// network, "web" through a public address; nil on the Cloud.
    public var via: String?
    /// On Cross Copy Paste Cloud: what this device's account has.
    public var account: AccountInfo?
    /// Whether the account's apps send problem reports (ProblemReports).
    public var reports: Bool = true
}

public struct ReceivedClip: Equatable, Sendable {
    public let text: String
    public let from: String?
    /// The sender's app, like "windows/0.2.0"; nil for the web UI.
    public let fromApp: String?
    /// When it was sent, by the sender's clock.
    public let at: Date
}

/// Talks to a CrossCopyPaste server as one device: its own token, and the
/// content key that clips are encrypted with before they leave.
public struct Client: Sendable {
    public let server: URL
    let token: String
    let key: Data
    /// Sent as X-Ccopy-App, like "ios/0.2.0", for the web UI's device list.
    let app: String
    /// This device's name, for the clips it sends.
    let name: String
    /// The server's own CA certificate (DER), when this device trusts it
    /// itself instead of through the system (directly on the home network).
    /// Nil: the system decides, as for a public certificate.
    public let ca: Data?
    let session: URLSession
    /// Hears whether each request reached the server, if set: the apps'.
    let reports: ProblemReports?

    public init(server: URL, token: String, key: Data = Data(), app: String, name: String = "", trusting ca: Data? = nil, session: URLSession? = nil,
                reports: ProblemReports? = nil) {
        self.server = server
        self.token = token
        self.key = key
        self.app = app
        self.name = name
        self.ca = ca
        self.session = session ?? ca.map(Self.trustingSession) ?? .shared
        self.reports = reports
    }

    public var host: String { Self.host(of: server) }

    /// Cross Copy Paste Cloud, rather than your own server.
    public var isCloud: Bool { server == CloudAPI.url }

    /// How far a clip's time may be from this device's: clips wait a day at
    /// most, on the Cloud or a server of your own. The rest is for clocks that
    /// are off.
    private let maxAge: TimeInterval = 25 * 3600

    /// Swaps the setup code's one-time token (this client's) for the device's
    /// own, and the content key, wrapped with the setup code's secret. Once the
    /// device has used its own token, the setup code is dead.
    public func claim() async throws -> (device: DeviceInfo, token: String, wrappedKey: Data) {
        let claimed = try decode(ClaimJSON.self, try await call("POST", "/device/claim", body: Data("{}".utf8)))
        guard !claimed.token.isEmpty else { throw AppError.message("The server didn't give this \(ThisDevice.name) a token.") }
        return (DeviceInfo(id: claimed.id, name: claimed.name), claimed.token, Base64URL.decode(claimed.wrappedKey) ?? Data())
    }

    /// A client like this one, with another token (the one `claim()` gave).
    public func with(token: String) -> Client {
        Client(server: server, token: token, key: key, app: app, name: name, trusting: ca, session: session)
    }

    /// This device's id and name; also checks the connection and that it's still allowed in.
    public func device() async throws -> DeviceInfo {
        try decode(DeviceJSON.self, try await call("GET", "/device")).info
    }

    /// Renames this device; returns the name the server keeps (tidied up).
    public func rename(to name: String) async throws -> DeviceInfo {
        let body = try JSONEncoder().encode(["name": name])
        return try decode(DeviceJSON.self, try await call("PATCH", "/device", body: body)).info
    }

    /// Removes this device: signing out of the Cloud, which frees its place on the plan.
    public func signOut() async throws {
        _ = try await call("DELETE", "/device")
    }

    /// Which browser is asking this device to unlock it, like "Chrome on Windows",
    /// and since how many seconds.
    public func unlockRequest(_ unlock: PhoneUnlock) async throws -> (browser: String, age: TimeInterval) {
        struct Reply: Decodable {
            let browser: String
            let age: Double?
        }
        let r = try decode(Reply.self, try await call("GET", "/device/unlock/\(unlock.id)"))
        return (String(r.browser.prefix(60)), min(max(0, r.age ?? 0), 3600))
    }

    /// Sends the browser the content key, so that only it can open it.
    public func unlock(_ unlock: PhoneUnlock) async throws {
        let a = try unlock.answer(contentKey: key)
        let body = try JSONEncoder().encode(["publicKey": Base64URL.encode(a.publicKey), "wrappedKey": Base64URL.encode(a.wrappedKey)])
        _ = try await call("POST", "/device/unlock/\(unlock.id)", body: body)
    }

    /// "Not me".
    public func refuse(_ unlock: PhoneUnlock) async throws {
        _ = try await call("DELETE", "/device/unlock/\(unlock.id)")
    }

    /// Deletes the whole Cloud account, with a fresh signature from the
    /// password (`CloudAPI.signedToDelete`).
    public func deleteAccount(_ signed: [String: String]) async throws {
        do {
            _ = try await call("DELETE", "/device/account", body: try JSONEncoder().encode(signed))
        } catch AppError.message(let m) where m == "Wrong password." {
            throw AppError.message("That isn’t your password.")
        }
    }

    /// Encrypts `text` and sends it.
    @discardableResult
    public func send(_ text: String) async throws -> E2E.Sealed {
        let sealed = try E2E.seal(text, key: key, header: E2E.Header(at: Int64(Date().timeIntervalSince1970 * 1000), from: name, app: app))
        let body = try JSONEncoder().encode(ClipBody(iv: sealed.iv, data: sealed.data, chars: sealed.chars))
        _ = try await call("PUT", "/clip", body: body)
        return sealed
    }

    /// Tells the server what kind of problem happened here (ProblemReports):
    /// never what was copied.
    public func report(_ kind: String, system: String) async throws {
        let body = try JSONEncoder().encode(["kind": kind, "os": system])
        _ = try await call("POST", "/device/report", body: body)
    }

    /// Fetches and decrypts the waiting clip; nil if there is none.
    public func receive() async throws -> ReceivedClip? {
        let data = try await call("GET", "/clip")
        if data.isEmpty { return nil }
        let clip = try decode(ClipJSON.self, data)
        let now = Date()
        let opened = try E2E.open(iv: clip.iv, data: clip.data, key: key, now: now, maxAge: maxAge)
        let h = opened.header
        return ReceivedClip(text: opened.text, from: h.from.isEmpty ? nil : h.from, fromApp: h.app.isEmpty ? nil : h.app,
                            at: min(now, Date(timeIntervalSince1970: Double(h.at) / 1000)))
    }

    // MARK: - HTTP

    private struct DeviceJSON: Decodable {
        let id: String
        let name: String
        let via: String?
        let email: String?
        let plan: String?
        let limits: Limits?
        let deviceCount: Int?
        let premium: Limits?
        let reports: Bool?

        var info: DeviceInfo {
            let account = email.map {
                AccountInfo(email: $0, plan: plan ?? "", limits: limits ?? Limits(clipBytes: 0, devices: 0), deviceCount: deviceCount ?? 0, premium: premium)
            }
            return DeviceInfo(id: id, name: name, via: via, account: account, reports: reports ?? true)
        }
    }

    private struct ClaimJSON: Decodable {
        let id: String
        let name: String
        let token: String
        let wrappedKey: String
    }

    private struct ClipBody: Encodable {
        let iv: String
        let data: String
        let chars: Int
    }

    private struct ClipJSON: Decodable {
        let iv: String
        let data: String
    }

    private struct ErrorJSON: Decodable {
        let error: String
        /// The Cloud says so when the account is suspended.
        var suspended: Bool?
    }

    /// The response body (empty for 204), or the error the status means.
    private func call(_ method: String, _ path: String, body: Data? = nil) async throws -> Data {
        guard let url = URL(string: server.absoluteString + path) else { throw AppError.message("The server address isn't valid.") }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 20)
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue(app, forHTTPHeaderField: "X-Ccopy-App")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch let error as URLError {
            let described = describe(error)
            if case .unreachable = described { _ = reports?.reached(false) }
            throw described
        }
        // Back after a spell without the server: say so, in the background.
        if let reports, reports.reached(true) {
            let client = self
            Task { await reports.report(.offline, with: client) }
        }
        guard let http = response as? HTTPURLResponse else { throw AppError.message("The server's answer wasn't HTTP.") }
        switch http.statusCode {
        case 204: return Data()
        case 200 ..< 300: return data
        case 401: throw AppError.revoked
        case 404, 405: throw AppError.message("The server doesn't know this request. Update this app and the server.")
        default:
            if let e = try? JSONDecoder().decode(ErrorJSON.self, from: data), !e.error.isEmpty {
                if e.suspended == true { throw AppError.suspended(Self.sentence(e.error)) }
                throw AppError.message(Self.sentence(e.error))
            }
            throw AppError.message("The server answered with HTTP \(http.statusCode).")
        }
    }

    private func decode<T: Decodable>(_ type: T.Type, _ data: Data) throws -> T {
        do {
            return try JSONDecoder().decode(type, from: data)
        } catch {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
    }

    private func describe(_ error: URLError) -> AppError {
        switch error.code {
        case .serverCertificateUntrusted, .serverCertificateHasBadDate, .serverCertificateHasUnknownRoot,
             .serverCertificateNotYetValid, .clientCertificateRejected, .secureConnectionFailed:
            .untrusted(host: host)
        default:
            .unreachable(host: host)
        }
    }

    // MARK: - Helpers

    /// "clips.example.com", or "192.168.1.10:8443" with its port.
    public static func host(of url: URL) -> String {
        let name = url.host ?? url.absoluteString
        if let port = url.port { return "\(name):\(port)" }
        return name
    }

    /// "the clip is empty" → "The clip is empty."
    static func sentence(_ s: String) -> String {
        let t = s.prefix(1).uppercased() + s.dropFirst()
        return t.hasSuffix(".") ? t : t + "."
    }

    // MARK: - The server's own certificate

    /// The DER bytes of the first certificate in PEM text, or nil.
    static func der(fromPEM data: Data) -> Data? {
        guard let text = String(data: data, encoding: .utf8),
              let begin = text.range(of: "-----BEGIN CERTIFICATE-----"),
              let end = text.range(of: "-----END CERTIFICATE-----", range: begin.upperBound ..< text.endIndex)
        else { return nil }
        let base64 = text[begin.upperBound ..< end.lowerBound].filter { !$0.isWhitespace }
        return Data(base64Encoded: String(base64))
    }

    #if canImport(Security)
    /// Sets this device up with `code`: swaps its token for the device's own and
    /// the content key, and connects once with it, which finishes the setup on
    /// the server and kills the code. If the system doesn't trust the server's
    /// certificate, the one whose fingerprint is in the code is.
    public static func setUp(_ code: SetupCode, app: String) async throws -> (device: DeviceInfo, token: String, key: Data, ca: Data?) {
        try await setUp(code, app: app, trusting: nil)
    }

    private static func setUp(_ code: SetupCode, app: String, trusting ca: Data?) async throws -> (device: DeviceInfo, token: String, key: Data, ca: Data?) {
        let setup = Client(server: code.url, token: code.token, app: app, trusting: ca)
        do {
            let claimed = try await setup.claim()
            let key = try CloudKeys.setupKey(secret: code.secret, wrapped: claimed.wrappedKey)
            return (try await setup.with(token: claimed.token).device(), claimed.token, key, ca)
        } catch AppError.untrusted where ca == nil && code.caSHA256 != nil {
            let own = try await fetchCA(server: code.url)
            guard Data(SHA256.hash(data: own)) == code.caSHA256 else {
                throw AppError.message("The certificate at \(code.host) isn't your server's: something else may be answering there. Nothing was set up.")
            }
            return try await setUp(code, app: app, trusting: own)
        }
    }

    /// Fetches the server's own CA certificate (DER) without checking the
    /// connection: its fingerprint has to be checked before trusting it.
    static func fetchCA(server: URL) async throws -> Data {
        guard let url = URL(string: server.absoluteString + "/ca.crt") else { throw AppError.message("The server address isn't valid.") }
        let session = URLSession(configuration: .ephemeral, delegate: ServerTrust(.unchecked), delegateQueue: nil)
        defer { session.finishTasksAndInvalidate() }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(from: url)
        } catch {
            throw AppError.unreachable(host: host(of: server))
        }
        guard (response as? HTTPURLResponse)?.statusCode == 200, let der = certificate(data) else {
            throw AppError.message("The server didn't send its certificate.")
        }
        return der
    }

    /// The DER bytes of the certificate in `data` (PEM or DER), if it is one.
    static func certificate(_ data: Data) -> Data? {
        let der = der(fromPEM: data) ?? data
        return SecCertificateCreateWithData(nil, der as CFData) == nil ? nil : der
    }

    private static let sessions = SessionCache()

    /// One session per trusted CA, which accepts the server only if its
    /// certificate was issued by that CA (for the server's address).
    private static func trustingSession(_ ca: Data) -> URLSession {
        sessions.session(for: ca) {
            // One that can't be read is trusted for nothing, rather than anything.
            let anchor = SecCertificateCreateWithData(nil, ca as CFData)
            return URLSession(configuration: .default, delegate: ServerTrust(anchor.map(ServerTrust.Mode.anchor) ?? .nothing), delegateQueue: nil)
        }
    }
    #else
    private static func trustingSession(_ ca: Data) -> URLSession { .shared }
    #endif
}

#if canImport(Security)
/// Checks the server's certificate against one CA.
private final class ServerTrust: NSObject, URLSessionDelegate, @unchecked Sendable {
    enum Mode {
        case anchor(SecCertificate)
        /// Any certificate: only for fetching ca.crt, which is then checked.
        case unchecked
        case nothing
    }

    let mode: Mode

    init(_ mode: Mode) {
        self.mode = mode
    }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = challenge.protectionSpace.serverTrust
        else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        switch mode {
        case .nothing:
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        case .unchecked:
            break
        case .anchor(let anchor):
            SecTrustSetAnchorCertificates(trust, [anchor] as CFArray)
            SecTrustSetAnchorCertificatesOnly(trust, true)
            guard SecTrustEvaluateWithError(trust, nil) else {
                // Let the system fail it, so it reads as an untrusted certificate.
                completionHandler(.performDefaultHandling, nil)
                return
            }
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}

private final class SessionCache: @unchecked Sendable {
    private let lock = NSLock()
    private var sessions: [Data: URLSession] = [:]

    func session(for ca: Data, make: () -> URLSession) -> URLSession {
        lock.lock()
        defer { lock.unlock() }
        if let s = sessions[ca] { return s }
        let s = make()
        sessions[ca] = s
        return s
    }
}
#endif
