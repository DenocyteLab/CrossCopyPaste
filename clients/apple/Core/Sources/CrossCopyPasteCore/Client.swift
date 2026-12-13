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

/// Device names: at most 24 characters (Unicode code points, as the server
/// counts them), so they fit every app's one-line rows. A longer one is cut,
/// never refused: the server does the same.
public enum DeviceName {
    public static let maxLength = 24

    /// `name` cut to maxLength, without the spaces a cut can leave at its end.
    public static func cut(_ name: String) -> String {
        guard name.unicodeScalars.count > maxLength else { return name }
        var kept = String.UnicodeScalarView()
        kept.append(contentsOf: name.unicodeScalars.prefix(maxLength))
        var cut = String(kept)
        while cut.last?.isWhitespace == true { cut.removeLast() }
        return cut
    }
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
    /// A clip opened, but isn't laid out as one: its sender's app may be
    /// older or newer than this one.
    case unreadable
    case notSetUp
    /// The account is suspended (the Cloud): the server's words, like
    /// "This account is suspended: write to support@…".
    case suspended(String)
    /// The server needs a newer version of this app: `min` or newer, if it says.
    case tooOld(min: String?)
    case message(String)

    /// Where the apps are downloaded, for updating one that's too old.
    public static let downloadPage = URL(string: "https://crosscopypaste.com/download")!

    /// A short headline.
    public var title: String {
        switch self {
        case .unreachable(let host): "Can't reach \(host)"
        case .revoked: "This \(ThisDevice.name) was removed"
        case .untrusted: "The server's certificate isn't trusted"
        case .decrypt: "A clip couldn't be decrypted"
        case .unreadable: "A clip couldn't be read"
        case .notSetUp: "Not set up yet"
        case .suspended: "This account is suspended"
        case .tooOld: "Update Cross Copy Paste"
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
        case .unreadable: "The device that sent it may need an update."
        case .notSetUp: "Open Cross Copy Paste and set this \(ThisDevice.name) up."
        case .suspended(let text): Self.afterColon(text)
        case .tooOld(let min):
            "This version is too old for the server\(min.map { ", which needs \($0) or newer" } ?? ""). Update it to keep sending and receiving."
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
    /// The largest clip the server takes, in bytes (its plan's `limits`); 0
    /// if it didn't say.
    public var clipBytes: Int64 = 0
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
    /// For sending and receiving a clip, which may take longer (`clipTimeout`).
    let clipSession: URLSession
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
        self.session = session ?? ca.map { Self.trustingSession($0) } ?? Self.systemSession
        self.clipSession = session ?? ca.map { Self.trustingSession($0, clips: true) } ?? Self.systemClipSession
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
    /// device has used its own token, the setup code is dead. `claimKey` is the
    /// app's own, kept (`claimValue`): claiming again after a lost answer works,
    /// but somebody who copied the code gets 409, in the server's words.
    public func claim(key claimKey: Data) async throws -> (device: DeviceInfo, token: String, wrappedKey: Data) {
        let body = try JSONEncoder().encode(["claim": Self.claimValue(key: claimKey, token: token)])
        let claimed = try decode(ClaimJSON.self, try await call("POST", "/device/claim", body: body))
        guard !claimed.token.isEmpty else { throw AppError.message("The server didn't give this \(ThisDevice.name) a token.") }
        return (DeviceInfo(id: claimed.id, name: claimed.name), claimed.token, Base64URL.decode(claimed.wrappedKey) ?? Data())
    }

    /// What this app claims a setup code with (docs/protocol.md, Devices):
    /// HMAC-SHA256 of the setup token, keyed with 32 random bytes that the app
    /// made once and keeps. So it's the same each time, even after the app was
    /// closed, and only this app can make it.
    static func claimValue(key: Data, token: String) -> String {
        Base64URL.encode(Data(HMAC<SHA256>.authenticationCode(for: Data(token.utf8), using: SymmetricKey(data: key))))
    }

    /// A client like this one, with another token (the one `claim(key:)` gave).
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

    /// Has the Cloud keep the content key, wrapped with a key only this device
    /// has, for a passkey that can't unlock by itself (docs/protocol.md,
    /// Passkeys): next time the passkey alone signs in and unlocks. `browser`
    /// is what this device calls itself.
    public func rememberPasskey(credentialId: String, browser: String, wrapped: Data) async throws {
        let body = try JSONEncoder().encode(["credentialId": credentialId, "browser": browser, "wrappedKey": Base64URL.encode(wrapped)])
        _ = try await call("POST", "/device/passkey", body: body)
    }

    /// Which browser is asking this device to unlock it, like "Chrome on Windows",
    /// and since how many seconds.
    /// A 404 here means the code expired, or it's another account's.
    public func unlockRequest(_ unlock: PhoneUnlock) async throws -> (browser: String, age: TimeInterval) {
        struct Reply: Decodable {
            let browser: String
            let age: Double?
        }
        let r = try decode(Reply.self, try await call("GET", "/device/unlock/\(unlock.id)", known: [404: PhoneUnlock.expired]))
        return (String(r.browser.prefix(60)), min(max(0, r.age ?? 0), 3600))
    }

    /// Sends the browser the content key, so that only it can open it.
    public func unlock(_ unlock: PhoneUnlock) async throws {
        let a = try unlock.answer(contentKey: key)
        let body = try JSONEncoder().encode(["publicKey": Base64URL.encode(a.publicKey), "wrappedKey": Base64URL.encode(a.wrappedKey)])
        _ = try await call("POST", "/device/unlock/\(unlock.id)", body: body, known: [404: PhoneUnlock.expired])
    }

    /// "Not me".
    public func refuse(_ unlock: PhoneUnlock) async throws {
        _ = try await call("DELETE", "/device/unlock/\(unlock.id)", known: [404: PhoneUnlock.expired])
    }

    /// Encrypts `text` and sends it. A text of more than `limit` bytes (the
    /// plan's clip size as last heard; 0 if unknown) isn't, unless the plan
    /// has grown since: the server would refuse it.
    @discardableResult
    public func send(_ text: String, limit: Int64 = 0) async throws -> E2E.Sealed {
        let size = Int64(text.utf8.count)
        if limit > 0, size > limit {
            let now = try await device().clipBytes
            if now > 0, size > now { throw Self.tooLarge(now, cloud: isCloud) }
        }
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
        // The Cloud's, for the Account page.
        let price: String?
        let passkeys: Bool?
        let passwordChanged: String?
        let emailChange: EmailChangeJSON?
        let emailChangeAfter: String?

        var info: DeviceInfo {
            let account = email.map {
                AccountInfo(email: $0, plan: plan ?? "", limits: limits ?? Limits(clipBytes: 0, devices: 0), deviceCount: deviceCount ?? 0, premium: premium,
                            price: price, passkeys: passkeys, passwordChanged: passwordChanged.flatMap(ServerTime.parse),
                            emailChange: emailChange?.change, emailChangeAfter: emailChangeAfter.flatMap(ServerTime.parse))
            }
            return DeviceInfo(id: id, name: name, via: via, account: account, reports: reports ?? true, clipBytes: limits?.clipBytes ?? 0)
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

    /// A 413: the clip size the plan takes.
    private struct TooLargeJSON: Decodable {
        let limit: Int64?
    }

    /// A 426 answer: the server needs a newer app.
    static func tooOld(_ data: Data) -> AppError {
        struct TooOld: Decodable { var min: String? }
        return .tooOld(min: (try? JSONDecoder().decode(TooOld.self, from: data))?.min)
    }

    /// A clip over the plan's size (`limit` bytes), with what it takes in words.
    static func tooLarge(_ limit: Int64, cloud: Bool) -> AppError {
        .message("This clip is too long for your \(cloud ? "plan" : "server"), which takes clips of up to \(Words.clip(limit)).")
    }

    /// The most this app takes in one answer: a clip of the most a server
    /// allows (16 MiB), encrypted, in base64 and JSON. A broken or hostile
    /// server can't fill this device's memory.
    static let maxAnswer = 24 << 20

    /// How long a request may take: `quietTimeout` without a byte from the
    /// server (which covers connecting), `wholeTimeout` in all, or
    /// `clipTimeout` to send or receive a clip. No request waits on the
    /// server on purpose, so a longer wait means it can't be reached.
    static let quietTimeout: TimeInterval = 8
    static let wholeTimeout: TimeInterval = 15
    static let clipTimeout: TimeInterval = 30

    /// A session configuration with those limits.
    static func limited(_ configuration: URLSessionConfiguration, clips: Bool = false) -> URLSessionConfiguration {
        configuration.timeoutIntervalForRequest = quietTimeout
        configuration.timeoutIntervalForResource = clips ? clipTimeout : wholeTimeout
        return configuration
    }

    /// `session.data(for:)`, but no more than `limit` bytes of it. A request
    /// that's safe to repeat (GET) is tried once more at once if the
    /// connection was dropped: iOS closes an app's connections while it's in
    /// the background, and the first request after reuses one.
    static func fetch(_ request: URLRequest, with session: URLSession, limit: Int = maxAnswer) async throws -> (Data, URLResponse) {
        do {
            return try await fetchOnce(request, with: session, limit: limit)
        } catch let error as URLError where error.code == .networkConnectionLost && (request.httpMethod ?? "GET") == "GET" {
            return try await fetchOnce(request, with: session, limit: limit)
        }
    }

    private static func fetchOnce(_ request: URLRequest, with session: URLSession, limit: Int) async throws -> (Data, URLResponse) {
        let tooLong = AppError.message("The server's answer wasn't what this app expects.")
        #if canImport(FoundationNetworking)
        let (data, response) = try await session.data(for: request)
        guard data.count <= limit else { throw tooLong }
        return (data, response)
        #else
        let (bytes, response) = try await session.bytes(for: request)
        guard response.expectedContentLength <= Int64(limit) else {
            bytes.task.cancel()
            throw tooLong
        }
        var data = Data()
        data.reserveCapacity(Int(max(0, response.expectedContentLength)))
        for try await byte in bytes {
            guard data.count < limit else {
                bytes.task.cancel()
                throw tooLong
            }
            data.append(byte)
        }
        return (data, response)
        #endif
    }

    /// The newest version of each app the server knows of, by kind ("macos"):
    /// GET /api/status's "apps" (docs/protocol.md, Update notices); empty when
    /// it names none, nil when it didn't answer. Without this device's token,
    /// which the status doesn't need, and without counting toward an outage
    /// (ProblemReports): it's only for the update notice.
    public func newestApps() async -> [String: String]? {
        struct Status: Decodable { var apps: [String: String]? }
        guard let url = URL(string: server.absoluteString + "/api/status") else { return nil }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: Self.quietTimeout)
        request.setValue(app, forHTTPHeaderField: "X-Ccopy-App")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        guard let answer = try? await Self.fetch(request, with: session),
              (answer.1 as? HTTPURLResponse)?.statusCode == 200,
              let status = try? JSONDecoder().decode(Status.self, from: answer.0) else { return nil }
        return status.apps ?? [:]
    }

    /// The response body (empty for 204), or the error the status means.
    /// `known`: what a status means here, beyond what it means everywhere
    /// (a 404 for an unlock code that expired). `ownWords`: statuses whose
    /// error the server says best itself, if it says one (a 404 for a promo
    /// code that isn't right).
    func call(_ method: String, _ path: String, body: Data? = nil, known: [Int: AppError] = [:], ownWords: Set<Int> = []) async throws -> Data {
        guard let url = URL(string: server.absoluteString + path) else { throw AppError.message("The server address isn't valid.") }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: Self.quietTimeout)
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue(app, forHTTPHeaderField: "X-Ccopy-App")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        #if canImport(Security)
        // A stored CA that can't be read trusts nothing: that's an untrusted
        // certificate (set up again), not a server that can't be reached.
        if let ca, SecCertificateCreateWithData(nil, ca as CFData) == nil { throw AppError.untrusted(host: host) }
        #endif
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await Self.fetch(request, with: path.hasPrefix("/clip") ? clipSession : session)
        } catch let error as URLError {
            // Cancelled (the app or a screen stopped waiting): not a server
            // that can't be reached, and nothing to show.
            if error.code == .cancelled { throw CancellationError() }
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
        if let meaning = known[http.statusCode] {
            // Unless the account is suspended, which the Cloud says with any refusal.
            if let e = try? JSONDecoder().decode(ErrorJSON.self, from: data), e.suspended == true, !e.error.isEmpty {
                throw AppError.suspended(Self.sentence(e.error))
            }
            throw meaning
        }
        if ownWords.contains(http.statusCode), let e = try? JSONDecoder().decode(ErrorJSON.self, from: data), !e.error.isEmpty {
            if e.suspended == true { throw AppError.suspended(Self.sentence(e.error)) }
            throw AppError.message(Self.sentence(e.error))
        }
        if http.statusCode == 413, let limit = (try? JSONDecoder().decode(TooLargeJSON.self, from: data))?.limit, limit > 0 {
            throw Self.tooLarge(limit, cloud: isCloud)
        }
        switch http.statusCode {
        case 204: return Data()
        case 200 ..< 300: return data
        case 401: throw AppError.revoked
        case 426: throw Self.tooOld(data)
        case 404, 405: throw AppError.message("The server doesn't know this request. Update this app and the server.")
        default:
            if let e = try? JSONDecoder().decode(ErrorJSON.self, from: data), !e.error.isEmpty {
                if e.suspended == true { throw AppError.suspended(Self.sentence(e.error)) }
                throw AppError.message(Self.sentence(e.error))
            }
            throw AppError.message("The server answered with HTTP \(http.statusCode).")
        }
    }

    func decode<T: Decodable>(_ type: T.Type, _ data: Data) throws -> T {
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

    /// `ca` if it's the certificate the code names (its SHA-256); otherwise
    /// something else is answering at the code's address.
    static func checked(_ ca: Data, for code: SetupCode) throws -> Data {
        guard Data(SHA256.hash(data: ca)) == code.caSHA256 else {
            throw AppError.message("The certificate at \(code.host) isn't your server's: something else may be answering there. Nothing was set up.")
        }
        return ca
    }

    #if canImport(Security)
    /// Sets this device up with `code`: swaps its token for the device's own and
    /// the content key, and connects once with it, which finishes the setup on
    /// the server and kills the code. If the system doesn't trust the server's
    /// certificate, the one whose fingerprint is in the code is. `claimKey` is
    /// the app's, made once and kept (`claimValue`).
    public static func setUp(_ code: SetupCode, app: String, claimKey: Data) async throws -> (device: DeviceInfo, token: String, key: Data, ca: Data?) {
        try await setUp(code, app: app, claimKey: claimKey, trusting: nil)
    }

    private static func setUp(_ code: SetupCode, app: String, claimKey: Data, trusting ca: Data?) async throws -> (device: DeviceInfo, token: String, key: Data, ca: Data?) {
        let setup = Client(server: code.url, token: code.token, app: app, trusting: ca)
        do {
            let claimed = try await setup.claim(key: claimKey)
            let key = try CloudKeys.setupKey(secret: code.secret, wrapped: claimed.wrappedKey)
            return (try await setup.with(token: claimed.token).device(), claimed.token, key, ca)
        } catch AppError.untrusted where ca == nil && code.caSHA256 != nil {
            let own = try checked(try await fetchCA(server: code.url), for: code)
            return try await setUp(code, app: app, claimKey: claimKey, trusting: own)
        }
    }

    /// Fetches the server's own CA certificate (DER) without checking the
    /// connection: its fingerprint has to be checked before trusting it.
    static func fetchCA(server: URL) async throws -> Data {
        guard let url = URL(string: server.absoluteString + "/ca.crt") else { throw AppError.message("The server address isn't valid.") }
        let session = URLSession(configuration: limited(.ephemeral), delegate: ServerTrust(.unchecked), delegateQueue: nil)
        defer { session.finishTasksAndInvalidate() }
        let data: Data
        let response: URLResponse
        do {
            // A certificate is a kilobyte or two.
            (data, response) = try await fetch(URLRequest(url: url), with: session, limit: 64 << 10)
        } catch let error as AppError {
            throw error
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
    private static let clipSessions = SessionCache()

    /// The system's trust, as for a public certificate (Cross Copy Paste
    /// Cloud's); and the same for clips.
    static let systemSession = URLSession(configuration: limited(.default), delegate: ServerTrust(.system), delegateQueue: nil)
    static let systemClipSession = URLSession(configuration: limited(.default, clips: true), delegate: ServerTrust(.system), delegateQueue: nil)

    /// One session per trusted CA (and one for clips), which accepts the
    /// server only if its certificate was issued by that CA (for the
    /// server's address).
    private static func trustingSession(_ ca: Data, clips: Bool = false) -> URLSession {
        (clips ? clipSessions : sessions).session(for: ca) {
            URLSession(configuration: limited(.default, clips: clips), delegate: ServerTrust(ServerTrust.Mode(trusting: ca)), delegateQueue: nil)
        }
    }
    #else
    static var systemSession: URLSession { .shared }
    static var systemClipSession: URLSession { .shared }
    private static func trustingSession(_ ca: Data, clips: Bool = false) -> URLSession { .shared }
    #endif
}

#if canImport(Security)
/// Checks the server's certificate against one CA, or leaves it to the
/// system. Either way, redirects aren't followed: a request (and its token)
/// goes only to the address it was made for.
final class ServerTrust: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    enum Mode {
        case anchor(SecCertificate)
        /// The system's trust.
        case system
        /// Any certificate: only for fetching ca.crt, which is then checked.
        case unchecked
        case nothing

        /// Only `ca`. One that can't be read is trusted for nothing, rather than anything.
        init(trusting ca: Data) {
            self = SecCertificateCreateWithData(nil, ca as CFData).map(Mode.anchor) ?? .nothing
        }
    }

    let mode: Mode

    init(_ mode: Mode) {
        self.mode = mode
    }

    /// Whether `trust` holds a certificate that `anchor` issued, for the
    /// address it was made for.
    static func trusts(_ trust: SecTrust, anchor: SecCertificate) -> Bool {
        SecTrustSetAnchorCertificates(trust, [anchor] as CFArray)
        SecTrustSetAnchorCertificatesOnly(trust, true)
        return SecTrustEvaluateWithError(trust, nil)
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
        case .system:
            completionHandler(.performDefaultHandling, nil)
            return
        case .nothing:
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        case .unchecked:
            break
        case .anchor(let anchor):
            guard Self.trusts(trust, anchor: anchor) else {
                // Let the system fail it, so it reads as an untrusted certificate.
                completionHandler(.performDefaultHandling, nil)
                return
            }
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }

    /// A redirect's answer is taken as it is, like any other the app doesn't expect.
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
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
