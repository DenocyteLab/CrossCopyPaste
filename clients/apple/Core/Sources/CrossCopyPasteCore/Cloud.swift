import CArgon2
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// Cross Copy Paste Cloud's keys (docs/protocol.md, "Keys at a glance"). The
/// password makes the unlock key here, with Argon2id; from it come the
/// sign-in key (Ed25519, whose public half the server keeps) and the wrap
/// key, which opens the content key the server keeps wrapped. The password
/// never leaves the device.
public enum CloudKeys {
    static let hkdfSalt = Data("CrossCopyPaste".utf8)
    static let wrapAAD = Data("ccopy v2 wrap".utf8)

    /// An account's password hashing: Argon2id with its salt and costs.
    public struct KDF: Codable, Equatable, Sendable {
        public var type = "argon2id"
        public var salt: String
        public var m: UInt32
        public var t: UInt32
        public var p: UInt32

        public init(salt: Data, m: UInt32, t: UInt32, p: UInt32) {
            self.salt = Base64URL.encode(salt)
            self.m = m
            self.t = t
            self.p = p
        }

        /// A new account's: 16 random bytes of salt, 64 MiB, 3 passes, 4 lanes.
        public static func new() -> KDF {
            KDF(salt: SymmetricKey(size: .bits128).withUnsafeBytes { Data($0) }, m: 65536, t: 3, p: 4)
        }

        /// The server's, refused outside the protocol's bounds so a server
        /// can't weaken the key or stall the device.
        public func checked() throws -> (salt: Data, m: UInt32, t: UInt32, p: UInt32) {
            guard type == "argon2id" else { throw AppError.message("This server signs in a way this app doesn't know. Update Cross Copy Paste.") }
            guard let bytes = Base64URL.decode(salt), (16 ... 64).contains(bytes.count),
                  (65536 ... 262_144).contains(m), (3 ... 4).contains(t), (4 ... 16).contains(p)
            else {
                throw AppError.message("The server asked for weaker (or far slower) password hashing than Cross Copy Paste uses, so the app stopped.")
            }
            return (bytes, m, t, p)
        }
    }

    /// Argon2id of the password in Unicode NFC, so any keyboard gives the same key.
    public static func unlockKey(password: String, kdf: KDF) throws -> Data {
        let k = try kdf.checked()
        let nfc = Data(password.precomposedStringWithCanonicalMapping.utf8)
        guard let key = Argon2.id(password: nfc, salt: k.salt, t: k.t, m: k.m, p: k.p) else {
            throw AppError.message("There isn't enough memory to check the password. Close some apps and try again.")
        }
        return key
    }

    /// The keys that come from the unlock key.
    public struct Keys: Sendable {
        let signing: Curve25519.Signing.PrivateKey
        public let wrapKey: Data

        public init(unlock: Data) throws {
            signing = try Curve25519.Signing.PrivateKey(rawRepresentation: CloudKeys.hkdf(unlock, info: "ccopy v2 login"))
            wrapKey = CloudKeys.hkdf(unlock, info: "ccopy v2 wrap")
        }

        public var publicKey: Data { signing.publicKey.rawRepresentation }

        /// Signs a challenge from /api/login/start, for one purpose: "login",
        /// "get-key" or a `ProofPurpose`.
        public func sign(_ purpose: String, challenge: String) throws -> Data {
            try signing.signature(for: Data("ccopy v2 \(purpose):\(challenge)".utf8))
        }

        var seed: Data { signing.rawRepresentation }
    }

    static func hkdf(_ unlock: Data, info: String) -> Data {
        HKDF<SHA256>.deriveKey(inputKeyMaterial: SymmetricKey(data: unlock), salt: hkdfSalt, info: Data(info.utf8), outputByteCount: 32)
            .withUnsafeBytes { Data($0) }
    }

    /// What a passkey's PRF is asked for: the UTF-8 bytes of "ccopy v2 passkey".
    public static let prfInput = Data("ccopy v2 passkey".utf8)

    /// The key a passkey's PRF output makes, which unwraps the content key.
    public static func passkeyWrapKey(prf: Data) -> Data {
        hkdf(prf, info: "ccopy v2 passkey")
    }

    /// The content key that comes with a new device's token, opened with its setup code's secret.
    public static func setupKey(secret: Data, wrapped: Data) throws -> Data {
        do {
            return try unwrap(wrapped, with: hkdf(secret, info: "ccopy v2 setup"))
        } catch {
            throw AppError.message("The setup code didn't open the key to your clips. Add this \(ThisDevice.name) again in the web UI.")
        }
    }

    public static func newContentKey() -> Data {
        SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) }
    }

    /// IV (12 random bytes) ‖ AES-256-GCM(wrap key, content key), "ccopy v2 wrap" as additional data.
    public static func wrap(_ contentKey: Data, with wrapKey: Data, nonce: AES.GCM.Nonce = AES.GCM.Nonce()) throws -> Data {
        let box = try AES.GCM.seal(contentKey, using: SymmetricKey(data: wrapKey), nonce: nonce, authenticating: wrapAAD)
        return nonce.withUnsafeBytes { Data($0) } + box.ciphertext + box.tag
    }

    public static func unwrap(_ wrapped: Data, with wrapKey: Data) throws -> Data {
        guard wrapped.count == 12 + E2E.keyBytes + 16 else {
            throw AppError.message("The server's wrapped key isn't one.")
        }
        let w = Data(wrapped)
        do {
            let box = try AES.GCM.SealedBox(nonce: AES.GCM.Nonce(data: w.prefix(12)), ciphertext: w.dropFirst(12).dropLast(16), tag: w.suffix(16))
            return try AES.GCM.open(box, using: SymmetricKey(data: wrapKey), authenticating: wrapAAD)
        } catch {
            throw AppError.message("Your password didn't open the key to your clips. If you just reset it, try again.")
        }
    }
}

/// Argon2id (RFC 9106), from the CArgon2 target.
public enum Argon2 {
    public static func id(password: Data, salt: Data, t: UInt32, m: UInt32, p: UInt32,
                          secret: Data = Data(), associated: Data = Data(), length: Int = 32) -> Data? {
        var out = Data(count: length)
        let status = out.withUnsafeMutableBytes { o in
            password.withUnsafeBytes { pw in
                salt.withUnsafeBytes { s in
                    secret.withUnsafeBytes { k in
                        associated.withUnsafeBytes { x in
                            ccopy_argon2id(pw.bindMemory(to: UInt8.self).baseAddress, pw.count,
                                         s.bindMemory(to: UInt8.self).baseAddress, s.count,
                                         k.bindMemory(to: UInt8.self).baseAddress, k.count,
                                         x.bindMemory(to: UInt8.self).baseAddress, x.count,
                                         t, m, p, o.bindMemory(to: UInt8.self).baseAddress, length)
                        }
                    }
                }
            }
        }
        return status == 0 ? out : nil
    }
}

/// A new password's rules, as on the web: at least 10 characters, an
/// uppercase letter, a lowercase letter and a number.
public struct PasswordRules: Equatable, Sendable {
    public let length: Bool
    public let upper: Bool
    public let lower: Bool
    public let digit: Bool

    public init(_ password: String) {
        length = password.unicodeScalars.count >= 10
        upper = password.unicodeScalars.contains { $0.properties.isUppercase }
        lower = password.unicodeScalars.contains { $0.properties.isLowercase }
        digit = password.unicodeScalars.contains { $0.properties.numericType == .decimal }
    }

    public var met: Int { [length, upper, lower, digit].filter { $0 }.count }
    public var ok: Bool { met == 4 }

    /// One rule, and whether it's met.
    public struct Rule: Hashable, Sendable {
        public let label: String
        public let met: Bool
    }

    /// The rules, in order.
    public var list: [Rule] {
        [Rule(label: "At least 10 characters", met: length), Rule(label: "An uppercase letter", met: upper),
         Rule(label: "A lowercase letter", met: lower), Rule(label: "A number", met: digit)]
    }
}

/// How much text a plan's clip size holds, in words people understand rather
/// than bytes: "about 2,500 words". Round figures, rounded down, as the
/// website says it (server/internal/site/words.go).
public enum Words {
    public static func clip(_ bytes: Int64) -> String {
        "about \(thousands(roundDown(Double(bytes) / 6))) words"
    }

    /// And in pages: "a whole novel", "around 5 pages".
    public static func pages(_ bytes: Int64) -> String {
        let pages = roundDown(Double(roundDown(Double(bytes) / 6)) / 500)
        switch pages {
        case 600...: return "several novels"
        case 250...: return "a whole novel"
        case 1: return "around 1 page"
        case 2...: return "around \(thousands(pages)) pages"
        default: return "a few paragraphs"
        }
    }

    static func roundDown(_ n: Double) -> Int64 {
        if n < 1 { return 0 }
        let n = min(n, 1e15) // no clip is that long, and it can't overflow
        var mag: Int64 = 1
        while Double(mag * 10) <= n { mag *= 10 }
        var best: Int64 = 0
        for f in [1, 1.5, 2, 2.5, 3, 4, 5, 6, 7.5, 8] {
            let v = Int64(f * Double(mag))
            if Double(v) <= n, v > best { best = v }
        }
        return best
    }

    static func thousands(_ n: Int64) -> String {
        var s = String(n)
        var i = s.count - 3
        while i > 0 {
            s.insert(",", at: s.index(s.startIndex, offsetBy: i))
            i -= 3
        }
        return s
    }
}

/// What a plan gives.
public struct Limits: Codable, Equatable, Sendable {
    public let clipBytes: Int64
    public let devices: Int

    public init(clipBytes: Int64, devices: Int) {
        self.clipBytes = clipBytes
        self.devices = devices
    }

    // A self-hosted server with no device limit leaves "devices" out.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        clipBytes = try c.decodeIfPresent(Int64.self, forKey: .clipBytes) ?? 0
        devices = try c.decodeIfPresent(Int.self, forKey: .devices) ?? 0
    }
}

/// A Cloud account, as a device sees it: for the account menu and the
/// Account page. What's optional may be missing from what an earlier version
/// kept, or from an older Cloud.
public struct AccountInfo: Codable, Equatable, Sendable {
    public let email: String
    public let plan: String
    public let limits: Limits
    public let deviceCount: Int
    public let premium: Limits?
    /// Premium's one-time price, like "$4.99" ("" if the Cloud couldn't say).
    public var price: String?
    /// Whether the Cloud has passkeys on.
    public var passkeys: Bool?
    /// When the password was last changed, if it was.
    public var passwordChanged: Date?
    /// A new address waiting for its link to be opened.
    public var emailChange: EmailChange?
    /// When the address can change again, if not yet (once a month).
    public var emailChangeAfter: Date?

    public init(email: String, plan: String, limits: Limits, deviceCount: Int, premium: Limits?, price: String? = nil, passkeys: Bool? = nil,
                passwordChanged: Date? = nil, emailChange: EmailChange? = nil, emailChangeAfter: Date? = nil) {
        self.email = email
        self.plan = plan
        self.limits = limits
        self.deviceCount = deviceCount
        self.premium = premium
        self.price = price
        self.passkeys = passkeys
        self.passwordChanged = passwordChanged
        self.emailChange = emailChange
        self.emailChangeAfter = emailChangeAfter
    }

    /// Whether the address can't change yet, at `now`.
    public func emailLocked(now: Date = Date()) -> Bool {
        (emailChangeAfter ?? .distantPast) > now
    }

    public var isPremium: Bool { plan == "premium" }

    /// "Free plan · 2 of 3 devices", "Premium · 5 of 24 devices".
    public var planLine: String {
        let name = isPremium ? "Premium" : "Free plan"
        return limits.devices > 0 ? "\(name) · \(deviceCount) of \(limits.devices) devices" : name
    }
}

/// A device on the account, for "Room for 3 devices".
public struct AccountDevice: Equatable, Sendable, Identifiable {
    public let id: String
    public let name: String
    public let app: String?
    public let lastSeen: Date?
}

/// This device, signed in to the Cloud: its own token and the content key.
public struct CloudSession: Sendable {
    public let name: String
    public let token: String
    public let contentKey: Data
}

/// What to ask a passkey for (docs/protocol.md, Passkeys): the server's
/// challenge, for its relying party, crosscopypaste.com.
public struct PasskeyOptions: Sendable {
    public let challenge: Data
    public let rpId: String
    /// The passkeys that may answer (confirming a change: the account's
    /// own); empty for any of the site's.
    public let allowed: [Data]

    public init(challenge: Data, rpId: String, allowed: [Data] = []) {
        self.challenge = challenge
        self.rpId = rpId
        self.allowed = allowed
    }
}

/// A passkey's answer: what the server gets (WebAuthn's
/// AuthenticationResponseJSON, without clientExtensionResults), and the PRF
/// output, which never leaves this device.
public struct PasskeyAnswer: Sendable {
    public let credentialID: Data
    let clientDataJSON: Data
    let authenticatorData: Data
    let signature: Data
    let userHandle: Data?
    /// 32 bytes, or nil when the passkey has no PRF.
    public let prf: Data?

    public init(credentialID: Data, clientDataJSON: Data, authenticatorData: Data, signature: Data, userHandle: Data?, prf: Data?) {
        self.credentialID = credentialID
        self.clientDataJSON = clientDataJSON
        self.authenticatorData = authenticatorData
        self.signature = signature
        self.userHandle = userHandle
        self.prf = prf?.count == 32 ? prf : nil
    }

    /// The passkey's ID, as the server names it.
    public var credentialId: String { Base64URL.encode(credentialID) }

    var json: [String: Any] {
        var response = [
            "clientDataJSON": Base64URL.encode(clientDataJSON),
            "authenticatorData": Base64URL.encode(authenticatorData),
            "signature": Base64URL.encode(signature),
        ]
        if let userHandle, !userHandle.isEmpty { response["userHandle"] = Base64URL.encode(userHandle) }
        return ["id": credentialId, "rawId": credentialId, "type": "public-key", "response": response]
    }
}

/// How signing in with a passkey ended.
public enum PasskeySignIn: Sendable {
    /// Signed in and unlocked.
    case done(CloudSession, email: String)
    /// This device is one of the account's now, but the passkey can't unlock
    /// the clips (it has no PRF): the password does, here, once.
    case unlock(PasskeyUnlock)
}

/// A device that a passkey signed in, waiting for the password to unlock its
/// clips (`CloudAPI.unlock`). The passkey's answer doesn't have the password's
/// wrapped key, which would let whoever can use the passkey guess the password
/// offline: the password is proved first, as when signing in. Apps keep it
/// until it's unlocked or left, also when they're closed meanwhile.
public struct PasskeyUnlock: Codable, Hashable, Sendable {
    public let email: String
    public let token: String
    public let credentialId: String
    let name: String
}

/// Why signing in or creating an account didn't work, when there's more to
/// do than read the message.
public enum CloudError: Error, Equatable, LocalizedError {
    /// Every place on the plan is taken; these devices fill it.
    case planFull(plan: String, limit: Int, devices: [AccountDevice])
    /// The emailed code was wrong or expired: back to the code.
    case badCode(String)
    /// The address already has an account: back to the email.
    case exists(String)

    public var errorDescription: String? {
        switch self {
        case .planFull(_, let limit, _): "Your plan has room for \(limit) devices, and they're all in use."
        case .badCode(let m), .exists(let m): m
        }
    }
}

/// Cross Copy Paste Cloud's account API, before this device has a token:
/// signing in and creating an account. Afterwards it's a device like any
/// other (`Client`).
public struct CloudAPI: Sendable {
    public static let url = URL(string: "https://crosscopypaste.com")!
    /// Whose passkeys the apps ask for: the site's own, whatever a server says.
    static let rpId = "crosscopypaste.com"
    public let server: URL
    let app: String
    let session: URLSession

    public init(app: String, server: URL = CloudAPI.url, session: URLSession? = nil) {
        self.app = app
        self.server = server
        self.session = session ?? Client.systemSession
    }

    /// What the free and premium plans give, for the welcome; nil when the Cloud can't be reached.
    public func plans() async -> (free: Limits, premium: Limits)? {
        struct Status: Decodable {
            let free: Limits?
            let premium: Limits?
        }
        guard let (status, data) = try? await request("GET", "/api/status"), status == 200,
              let s = try? JSONDecoder().decode(Status.self, from: data), let free = s.free, let premium = s.premium
        else { return nil }
        return (free, premium)
    }

    /// Signs this device in as a new device named `deviceName`.
    public func signIn(email: String, password: String, deviceName: String) async throws -> CloudSession {
        let (challenge, kdf) = try await start(email: email)
        let keys = try CloudKeys.Keys(unlock: try CloudKeys.unlockKey(password: password, kdf: kdf))
        let body: [String: Any] = [
            "challenge": challenge,
            "signature": Base64URL.encode(try keys.sign("login", challenge: challenge)),
            "device": ["name": deviceName],
        ]
        return try session(try await request("POST", "/api/login", json: body), keys: keys, signUp: false)
    }

    /// Step 1 of signing in with a passkey: what to ask it.
    public func passkeyOptions() async throws -> PasskeyOptions {
        struct Start: Decodable {
            struct Options: Decodable {
                let challenge: String
                let rpId: String
            }
            let publicKey: Options
        }
        let (status, data) = try await request("POST", "/api/passkey/login/start", json: [:])
        guard status == 200 else { throw failure(status, data) }
        guard let s = try? JSONDecoder().decode(Start.self, from: data), let challenge = Base64URL.decode(s.publicKey.challenge),
              !challenge.isEmpty, s.publicKey.rpId == Self.rpId
        else { throw AppError.message("The server's answer wasn't what this app expects.") }
        return PasskeyOptions(challenge: challenge, rpId: Self.rpId)
    }

    /// Step 2: sends the passkey's answer (never its PRF output), which signs
    /// this device in as a new device named `deviceName`. With PRF the passkey
    /// unlocks the content key here; without, the key this device kept does
    /// (`browser` is what it called itself then, `unwrap` opens it), and the
    /// first time the password.
    public func passkeySignIn(_ answer: PasskeyAnswer, deviceName: String, browser: String?,
                              unwrap: (Data) throws -> Data) async throws -> PasskeySignIn {
        var body: [String: Any] = ["credential": answer.json, "device": ["name": deviceName]]
        if let browser { body["browser"] = browser }
        let (status, data) = try await request("POST", "/api/passkey/login", json: body)
        switch status {
        case 201: break
        case 403: throw Self.planFull(data) ?? failure(status, data)
        default: throw failure(status, data)
        }
        return try Self.passkeySession(data, answer: answer, unwrap: unwrap)
    }

    /// The server's answer to a passkey, unlocked with its PRF output or the
    /// key this device kept, if it can be.
    static func passkeySession(_ data: Data, answer: PasskeyAnswer, unwrap: (Data) throws -> Data) throws -> PasskeySignIn {
        struct Signed: Decodable {
            let name: String?
            let token: String
            let email: String?
            let passkeyWrappedKey: String?
            let browserWrappedKey: String?
        }
        guard let s = try? JSONDecoder().decode(Signed.self, from: data), !s.token.isEmpty else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        func open(_ field: String?, _ unwrap: (Data) throws -> Data) -> Data? {
            guard let field, let wrapped = Base64URL.decode(field) else { return nil }
            return try? unwrap(wrapped)
        }
        let withPRF = answer.prf.flatMap { prf in
            open(s.passkeyWrappedKey) { try CloudKeys.unwrap($0, with: CloudKeys.passkeyWrapKey(prf: prf)) }
        }
        if let key = withPRF ?? open(s.browserWrappedKey, unwrap) {
            return .done(CloudSession(name: s.name ?? "", token: s.token, contentKey: key), email: s.email ?? "")
        }
        // The password unlocks it then, proved for the account by its address.
        guard let email = s.email, !email.isEmpty else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        return .unlock(PasskeyUnlock(email: email, token: s.token, credentialId: answer.credentialId, name: s.name ?? ""))
    }

    /// Opens the content key with the password, for a device that a passkey
    /// signed in but couldn't unlock (docs/protocol.md, Passkeys). The password
    /// is proved as when signing in, signed for "get-key" and sent with the
    /// device's new token; the answer is the key it wraps.
    public func unlock(_ pending: PasskeyUnlock, password: String) async throws -> CloudSession {
        struct Key: Decodable {
            let wrappedKey: String
        }
        let (challenge, kdf) = try await start(email: pending.email)
        let keys = try CloudKeys.Keys(unlock: try CloudKeys.unlockKey(password: password, kdf: kdf))
        let body = ["challenge": challenge, "signature": Base64URL.encode(try keys.sign("get-key", challenge: challenge))]
        let (status, data) = try await request("POST", "/device/key", json: body, token: pending.token)
        switch status {
        case 200: break
        case 401: throw AppError.message("That isn’t your password.")
        default: throw failure(status, data)
        }
        guard let k = try? JSONDecoder().decode(Key.self, from: data), let wrapped = Base64URL.decode(k.wrappedKey) else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        return CloudSession(name: pending.name, token: pending.token, contentKey: try CloudKeys.unwrap(wrapped, with: keys.wrapKey))
    }

    /// Step 1 of creating an account: the server emails a code (or says the
    /// address has an account). Returns the attempt that the code is tied to,
    /// which finishing sends, so that nobody else's guesses count against it.
    /// Asking for a new code sends the `attempt` there is, which the new code
    /// joins, so an email that arrives late still works; keep what's returned.
    public func startSignUp(email: String, attempt: String? = nil) async throws -> String {
        struct Started: Decodable {
            let attempt: String
        }
        var body = ["email": email]
        if let attempt, !attempt.isEmpty { body["attempt"] = attempt }
        let (status, data) = try await request("POST", "/api/signup", json: body)
        guard (200 ..< 300).contains(status) else { throw failure(status, data) }
        guard let s = try? JSONDecoder().decode(Started.self, from: data), !s.attempt.isEmpty else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        return s.attempt
    }

    /// Step 3: makes the account's salt and content key here, and its keys
    /// from the password, and creates the account with the emailed code and
    /// the attempt `startSignUp` gave. This device becomes its first.
    public func finishSignUp(email: String, attempt: String, code: String, password: String, deviceName: String) async throws -> CloudSession {
        let new = try PasswordKeys(password: password, contentKey: CloudKeys.newContentKey())
        var body = new.json
        body["email"] = email
        body["attempt"] = attempt
        body["code"] = code
        body["device"] = ["name": deviceName]
        return try session(try await request("POST", "/api/signup/finish", json: body), keys: new.keys, signUp: true)
    }

    /// A fresh signature from the password, for one change (docs/protocol.md, Proofs).
    public func proof(email: String, password: String, for purpose: ProofPurpose) async throws -> Proof {
        let (challenge, kdf) = try await start(email: email)
        let keys = try CloudKeys.Keys(unlock: try CloudKeys.unlockKey(password: password, kdf: kdf))
        return .signature(challenge: challenge, signature: try keys.sign(purpose.rawValue, challenge: challenge))
    }

    /// The password's sign-in key, for signing a change later
    /// (`proof(email:keys:for:)`): each signature needs a fresh challenge,
    /// which works for two minutes.
    public func signingKeys(email: String, password: String) async throws -> CloudKeys.Keys {
        let (_, kdf) = try await start(email: email)
        return try CloudKeys.Keys(unlock: try CloudKeys.unlockKey(password: password, kdf: kdf))
    }

    /// A fresh signature from keys `signingKeys` made.
    public func proof(email: String, keys: CloudKeys.Keys, for purpose: ProofPurpose) async throws -> Proof {
        let (challenge, _) = try await start(email: email)
        return .signature(challenge: challenge, signature: try keys.sign(purpose.rawValue, challenge: challenge))
    }

    // MARK: - HTTP

    private func start(email: String) async throws -> (String, CloudKeys.KDF) {
        struct Start: Decodable {
            let challenge: String
            let kdf: CloudKeys.KDF
        }
        let (status, data) = try await request("POST", "/api/login/start", json: ["email": email])
        guard status == 200 else { throw failure(status, data) }
        guard let s = try? JSONDecoder().decode(Start.self, from: data) else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        return (s.challenge, s.kdf)
    }

    private func session(_ answer: (Int, Data), keys: CloudKeys.Keys, signUp: Bool) throws -> CloudSession {
        struct Signed: Decodable {
            let name: String
            let token: String
            let wrappedKey: String
        }
        let (status, data) = answer
        switch status {
        case 201: break
        case 400 where signUp: throw CloudError.badCode("That code isn't right, or it expired. Check the email, or ask for a new one.")
        case 409 where signUp: throw CloudError.exists("This address already has an account. Sign in instead.")
        case 401: throw AppError.message("Wrong email or password.")
        case 403: throw Self.planFull(data) ?? failure(status, data)
        default: throw failure(status, data)
        }
        guard let s = try? JSONDecoder().decode(Signed.self, from: data), !s.token.isEmpty, let wrapped = Base64URL.decode(s.wrappedKey) else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        return CloudSession(name: s.name, token: s.token, contentKey: try CloudKeys.unwrap(wrapped, with: keys.wrapKey))
    }

    /// The 403 of a full plan, with the devices that fill it.
    static func planFull(_ data: Data) -> CloudError? {
        struct Device: Decodable {
            let id: String
            let name: String
            let app: String?
            let lastSeen: String?
        }
        struct Full: Decodable {
            let plan: String?
            let limit: Int?
            let devices: [Device]?
        }
        guard let f = try? JSONDecoder().decode(Full.self, from: data), let limit = f.limit, limit > 0 else { return nil }
        let dates = ISO8601DateFormatter()
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let devices = (f.devices ?? []).map { d in
            AccountDevice(id: d.id, name: d.name, app: d.app, lastSeen: d.lastSeen.flatMap { dates.date(from: $0) ?? fractional.date(from: $0) })
        }
        return .planFull(plan: f.plan ?? "", limit: limit, devices: devices)
    }

    private func failure(_ status: Int, _ data: Data) -> Error {
        struct ErrorJSON: Decodable {
            let error: String
        }
        if status == 426 { return Client.tooOld(data) }
        if status == 429 { return AppError.message("Too many tries. Wait a moment, then try again.") }
        if let e = try? JSONDecoder().decode(ErrorJSON.self, from: data), !e.error.isEmpty {
            return AppError.message(Client.sentence(e.error))
        }
        return AppError.message("The server answered with HTTP \(status).")
    }

    /// `token`: a device's own, for what it asks as one (`unlock`).
    private func request(_ method: String, _ path: String, json: [String: Any]? = nil, token: String? = nil) async throws -> (Int, Data) {
        guard let url = URL(string: server.absoluteString + path) else { throw AppError.message("The server address isn't valid.") }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: Client.quietTimeout)
        request.httpMethod = method
        if let token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        request.setValue(app, forHTTPHeaderField: "X-Ccopy-App")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let json {
            request.httpBody = try JSONSerialization.data(withJSONObject: json)
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        do {
            let (data, response) = try await Client.fetch(request, with: session)
            return ((response as? HTTPURLResponse)?.statusCode ?? 0, data)
        } catch let error as AppError {
            throw error
        } catch let error as URLError where error.code == .cancelled {
            throw CancellationError()
        } catch is CancellationError {
            throw CancellationError()
        } catch {
            throw AppError.unreachable(host: Client.host(of: server))
        }
    }
}
