import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// The apps' Account page on Cross Copy Paste Cloud (docs/protocol.md,
// Accounts: "From an app"): changing the password or the address, the
// account's passkeys, deleting it, and on the Mac a promo code. Each change
// takes a fresh proof of the password, or a passkey's answer.

/// A change of address waiting for its link to be opened.
public struct EmailChange: Codable, Equatable, Sendable {
    public let email: String
    public let expires: Date

    public init(email: String, expires: Date) {
        self.email = email
        self.expires = expires
    }
}

/// One of the account's passkeys.
public struct Passkey: Equatable, Sendable, Identifiable {
    public let id: String
    /// Where it's kept, as the Cloud names it: "iCloud Keychain", "Bitwarden"…
    public let name: String
    public let credentialId: String
    /// It has PRF, so it unlocks the clips by itself.
    public let unlocks: Bool
    public let created: Date?
    public let lastUsed: Date?

    public init(id: String, name: String, credentialId: String, unlocks: Bool, created: Date?, lastUsed: Date?) {
        self.id = id
        self.name = name
        self.credentialId = credentialId
        self.unlocks = unlocks
        self.created = created
        self.lastUsed = lastUsed
    }
}

/// The account's passkeys, and the Cloud's time to say "Used today" by.
public struct PasskeyList: Equatable, Sendable {
    public let passkeys: [Passkey]
    public let now: Date
}

/// What a proof is for: a signature (or a passkey's answer) is good for one
/// thing only (docs/protocol.md, Proofs).
public enum ProofPurpose: String, CaseIterable, Sendable {
    case changePassword = "change-password"
    case changeEmail = "change-email"
    case addPasskey = "add-passkey"
    case deleteAccount = "delete-account"
}

/// A fresh proof that it's the account's owner: the password's signature
/// of a challenge from /api/login/start (`CloudAPI.proof`), or a passkey's
/// answer to a challenge from /device/passkey/confirm/start. Each works once.
public enum Proof: Sendable {
    case signature(challenge: String, signature: Data)
    case passkey(PasskeyAnswer)

    var json: [String: Any] {
        switch self {
        case .signature(let challenge, let signature):
            return ["challenge": challenge, "signature": Base64URL.encode(signature)]
        case .passkey(let answer):
            return ["passkey": answer.json]
        }
    }

    var byPasskey: Bool {
        if case .passkey = self { return true }
        return false
    }
}

/// A password's keys, made exactly as creating an account makes them: a new
/// salt and costs, the sign-in key (whose public half the Cloud keeps), and
/// the content key wrapped with the new wrap key.
public struct PasswordKeys: Sendable {
    public let kdf: CloudKeys.KDF
    public let keys: CloudKeys.Keys
    public let wrappedKey: Data

    public init(password: String, contentKey: Data, kdf: CloudKeys.KDF = .new()) throws {
        self.kdf = kdf
        keys = try CloudKeys.Keys(unlock: try CloudKeys.unlockKey(password: password, kdf: kdf))
        wrappedKey = try CloudKeys.wrap(contentKey, with: keys.wrapKey)
    }

    /// `{"kdf", "publicKey", "wrappedKey"}`, as creating an account and changing the password send them.
    var json: [String: Any] {
        [
            "kdf": ["type": kdf.type, "salt": kdf.salt, "m": kdf.m, "t": kdf.t, "p": kdf.p],
            "publicKey": Base64URL.encode(keys.publicKey),
            "wrappedKey": Base64URL.encode(wrappedKey),
        ]
    }
}

/// What making a passkey asks for: the Cloud's
/// PublicKeyCredentialCreationOptions, for the site's own relying party.
public struct PasskeyCreation: Sendable {
    public let challenge: Data
    public let rpId: String
    /// The user handle: the account's ID.
    public let userID: Data
    /// The account's address, which password managers show.
    public let userName: String
    /// The account's passkeys, so the same place isn't added twice.
    public let exclude: [Data]

    static func parse(_ data: Data) throws -> PasskeyCreation {
        struct Start: Decodable {
            struct Options: Decodable {
                struct RP: Decodable { let id: String }
                struct User: Decodable {
                    let id: String
                    let name: String
                }
                let rp: RP
                let user: User
                let challenge: String
                let excludeCredentials: [Descriptor]?
            }
            let publicKey: Options
        }
        guard let s = try? JSONDecoder().decode(Start.self, from: data), let challenge = Base64URL.decode(s.publicKey.challenge),
              !challenge.isEmpty, s.publicKey.rp.id == CloudAPI.rpId, let user = Base64URL.decode(s.publicKey.user.id), !user.isEmpty
        else { throw AppError.message("The server's answer wasn't what this app expects.") }
        return PasskeyCreation(challenge: challenge, rpId: CloudAPI.rpId, userID: user, userName: s.publicKey.user.name,
                               exclude: (s.publicKey.excludeCredentials ?? []).compactMap { Base64URL.decode($0.id) })
    }
}

/// A credential in WebAuthn's JSON options: its ID in base64url.
struct Descriptor: Decodable {
    let id: String
}

extension PasskeyOptions {
    /// The Cloud's PublicKeyCredentialRequestOptions for confirming a change:
    /// a challenge, and the account's passkeys.
    static func parse(_ data: Data) throws -> PasskeyOptions {
        struct Start: Decodable {
            struct Options: Decodable {
                let challenge: String
                let rpId: String
                let allowCredentials: [Descriptor]?
            }
            let publicKey: Options
        }
        guard let s = try? JSONDecoder().decode(Start.self, from: data), let challenge = Base64URL.decode(s.publicKey.challenge),
              !challenge.isEmpty, s.publicKey.rpId == CloudAPI.rpId
        else { throw AppError.message("The server's answer wasn't what this app expects.") }
        return PasskeyOptions(challenge: challenge, rpId: CloudAPI.rpId, allowed: (s.publicKey.allowCredentials ?? []).compactMap { Base64URL.decode($0.id) })
    }
}

/// A passkey just made on this device: what the Cloud gets (WebAuthn's
/// RegistrationResponseJSON, as the web app sends it, with nothing in
/// clientExtensionResults) and its PRF output, which never leaves the device.
public struct NewPasskey: Sendable {
    public let credentialID: Data
    let clientDataJSON: Data
    let attestationObject: Data
    /// "platform" or "cross-platform", if the system said.
    let attachment: String?
    /// 32 bytes, or nil when it gave no PRF output.
    public let prf: Data?

    public init(credentialID: Data, clientDataJSON: Data, attestationObject: Data, attachment: String?, prf: Data?) {
        self.credentialID = credentialID
        self.clientDataJSON = clientDataJSON
        self.attestationObject = attestationObject
        self.attachment = attachment
        self.prf = prf?.count == 32 ? prf : nil
    }

    /// The same passkey, with the PRF output a later answer of its gave.
    public func with(prf: Data?) -> NewPasskey {
        NewPasskey(credentialID: credentialID, clientDataJSON: clientDataJSON, attestationObject: attestationObject, attachment: attachment, prf: prf)
    }

    var json: [String: Any] {
        let id = Base64URL.encode(credentialID)
        var json: [String: Any] = [
            "id": id,
            "rawId": id,
            "type": "public-key",
            "response": [
                "clientDataJSON": Base64URL.encode(clientDataJSON),
                "attestationObject": Base64URL.encode(attestationObject),
                "transports": [String](),
            ] as [String: Any],
            // Never the PRF output: the Cloud refuses an answer that has it.
            "clientExtensionResults": [String: Any](),
        ]
        if let attachment { json["authenticatorAttachment"] = attachment }
        return json
    }

    /// The content key, wrapped with this passkey's PRF key, so the passkey
    /// alone unlocks the clips; nil without PRF.
    func wrappedKey(contentKey: Data) throws -> Data? {
        guard let prf, contentKey.count == E2E.keyBytes else { return nil }
        return try CloudKeys.wrap(contentKey, with: CloudKeys.passkeyWrapKey(prf: prf))
    }
}

/// A promo code, as the Cloud checked it (Mac only: the iPhone app's store
/// allows only its own).
public struct Promo: Equatable, Sendable {
    public let code: String
    /// How much it takes off: 100 is Premium at once.
    public let percent: Int
    /// The price with the code, like "$0"; "" if the Cloud couldn't say.
    public let price: String
}

public extension AppError {
    /// A proof's password wasn't the account's (403).
    static let wrongPassword = AppError.message("That isn’t your password.")
}

// MARK: - The requests

extension Client {
    /// The account's passkeys.
    public func passkeys() async throws -> PasskeyList {
        struct List: Decodable {
            let passkeys: [PasskeyJSON]?
            let now: String?
        }
        let list = try decode(List.self, try await call("GET", "/device/passkeys"))
        return PasskeyList(passkeys: (list.passkeys ?? []).map(\.passkey), now: list.now.flatMap(ServerTime.parse) ?? Date())
    }

    /// What to ask one of the account's passkeys, to confirm a change with it.
    public func passkeyConfirmOptions(for purpose: ProofPurpose) async throws -> PasskeyOptions {
        let body = try JSONEncoder().encode(["purpose": purpose.rawValue])
        return try PasskeyOptions.parse(try await call("POST", "/device/passkey/confirm/start", body: body))
    }

    /// Changes the password: its keys are made here, as when creating the
    /// account, and the content key stays the same, wrapped with the new
    /// wrap key. Every device stays signed in.
    public func changePassword(to password: String, proof: Proof) async throws {
        guard key.count == E2E.keyBytes else { throw AppError.notSetUp }
        let new = try PasswordKeys(password: password, contentKey: key)
        _ = try await send("POST", "/device/account/password", proof: proof, adding: new.json)
    }

    /// Asks to move the account to `email`: a link goes there. Within a month
    /// of the last change, the Cloud says when the next can be.
    public func changeEmail(to email: String, proof: Proof) async throws -> EmailChange {
        try Self.emailChange(try await send("POST", "/device/account/email", proof: proof, adding: ["email": email]))
    }

    /// Sends the waiting change's link again; the old link stops working.
    public func sendEmailChangeAgain() async throws -> EmailChange {
        try Self.emailChange(try await call("POST", "/device/account/email/again", ownWords: [404]))
    }

    /// Cancels the waiting change: its link stops working.
    public func cancelEmailChange() async throws {
        _ = try await call("DELETE", "/device/account/email")
    }

    /// Step 1 of adding a passkey: what to make it with.
    public func passkeyCreationOptions(proof: Proof) async throws -> PasskeyCreation {
        try PasskeyCreation.parse(try await send("POST", "/device/passkeys/start", proof: proof))
    }

    /// Step 2: the new passkey, with the content key wrapped with its PRF key
    /// if it has PRF.
    public func addPasskey(_ new: NewPasskey) async throws {
        var body: [String: Any] = ["credential": new.json]
        if let wrapped = try new.wrappedKey(contentKey: key) { body["wrappedKey"] = Base64URL.encode(wrapped) }
        _ = try await call("POST", "/device/passkeys", body: try JSONSerialization.data(withJSONObject: body))
    }

    public func removePasskey(id: String) async throws {
        let safe = id.addingPercentEncoding(withAllowedCharacters: Self.pathSafe) ?? id
        _ = try await call("DELETE", "/device/passkeys/\(safe)", ownWords: [404])
    }

    /// Deletes the whole Cloud account, with a fresh proof.
    public func deleteAccount(_ proof: Proof) async throws {
        _ = try await send("DELETE", "/device/account", proof: proof)
    }

    /// Checks a promo code, without using it.
    public func checkPromo(_ code: String) async throws -> Promo {
        struct Answer: Decodable {
            let code: String
            let percent: Int
            let price: String?
        }
        let body = try JSONEncoder().encode(["code": code])
        let a = try decode(Answer.self, try await call("POST", "/device/promo", body: body, ownWords: [404]))
        return Promo(code: a.code, percent: a.percent, price: a.price ?? "")
    }

    /// Premium, with a code for the whole price.
    public func goPremium(code: String) async throws {
        let body = try JSONEncoder().encode(["code": code])
        _ = try await call("POST", "/device/premium", body: body, ownWords: [404])
    }

    /// A change that takes a fresh proof. A proof the Cloud refuses gets 403:
    /// a wrong password, or a passkey that isn't the account's or doesn't
    /// verify, said in the Cloud's words. (A 401 is still this device being
    /// signed out.)
    private func send(_ method: String, _ path: String, proof: Proof, adding extra: [String: Any] = [:]) async throws -> Data {
        let body = try JSONSerialization.data(withJSONObject: proof.json.merging(extra) { $1 })
        if proof.byPasskey {
            return try await call(method, path, body: body, ownWords: [403])
        }
        return try await call(method, path, body: body, known: [403: .wrongPassword])
    }

    static func emailChange(_ data: Data) throws -> EmailChange {
        struct Answer: Decodable {
            let emailChange: EmailChangeJSON
        }
        guard let a = try? JSONDecoder().decode(Answer.self, from: data), let change = a.emailChange.change else {
            throw AppError.message("The server's answer wasn't what this app expects.")
        }
        return change
    }

    /// What a passkey's ID may be in a path as it is.
    static let pathSafe = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~")
}

struct PasskeyJSON: Decodable {
    let id: String
    let name: String
    let credentialId: String?
    let unlocks: Bool?
    let created: String?
    let lastUsed: String?

    var passkey: Passkey {
        Passkey(id: id, name: name, credentialId: credentialId ?? "", unlocks: unlocks ?? false,
                created: created.flatMap(ServerTime.parse), lastUsed: lastUsed.flatMap(ServerTime.parse))
    }
}

struct EmailChangeJSON: Decodable {
    let email: String
    let expires: String

    var change: EmailChange? {
        ServerTime.parse(expires).map { EmailChange(email: email, expires: $0) }
    }
}

/// The server's times: RFC 3339, as Go writes them, with up to nine digits
/// of a second, which date formatters don't all take.
enum ServerTime {
    static func parse(_ text: String) -> Date? {
        var whole = text
        var fraction = 0.0
        if let t = whole.firstIndex(of: "T"), let dot = whole[t...].firstIndex(of: ".") {
            let start = whole.index(after: dot)
            let end = whole[start...].firstIndex { !"0123456789".contains($0) } ?? whole.endIndex
            fraction = Double("0.\(whole[start ..< end])") ?? 0
            whole.removeSubrange(dot ..< end)
        }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f.date(from: whole).map { $0.addingTimeInterval(fraction) }
    }
}

// MARK: - Wording

public extension Labels {
    /// A day, like "1 Dec 2026" (in the order the person's region writes it).
    static func day(_ date: Date, locale: Locale = .current, timeZone: TimeZone = .current) -> String {
        formatted(date, template: "dMMMy", locale: locale, timeZone: timeZone)
    }

    /// A day in full, like "9 January 2027".
    static func longDay(_ date: Date, locale: Locale = .current, timeZone: TimeZone = .current) -> String {
        formatted(date, template: "dMMMMy", locale: locale, timeZone: timeZone)
    }

    /// "Added 1 Dec 2026 · Used today", "… · Used 3 days ago", "… · Not used yet".
    static func passkey(_ passkey: Passkey, now: Date, calendar: Calendar = .current, locale: Locale = .current) -> String {
        let used: String
        if let last = passkey.lastUsed {
            let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: last), to: calendar.startOfDay(for: now)).day ?? 0
            switch days {
            case ...0: used = "Used today"
            case 1: used = "Used yesterday"
            case 2 ..< 7: used = "Used \(days) days ago"
            default: used = "Used on \(day(last, locale: locale, timeZone: calendar.timeZone))"
            }
        } else {
            used = "Not used yet"
        }
        guard let created = passkey.created else { return used }
        return "Added \(day(created, locale: locale, timeZone: calendar.timeZone)) · \(used)"
    }

    private static func formatted(_ date: Date, template: String, locale: Locale, timeZone: TimeZone) -> String {
        let f = DateFormatter()
        f.locale = locale
        f.timeZone = timeZone
        f.setLocalizedDateFormatFromTemplate(template)
        return f.string(from: date)
    }
}
