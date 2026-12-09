import Foundation
import XCTest
@testable import CrossCopyPasteCore
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// The apps' Account page (docs/protocol.md, Accounts: "From an app"): what
/// GET /device and the passkey list say, and what each change sends.
final class AccountTests: XCTestCase {
    let content = Data((0 ..< 32).map { UInt8($0) })
    /// The protocol's test vectors: this password, with this KDF, makes the
    /// unlock key `unlock` (CloudTests).
    let password = "correct horse battery st\u{e4}ple"
    let kdfJSON = #"{"type":"argon2id","salt":"EBESExQVFhcYGRobHB0eHw","m":65536,"t":3,"p":4}"#
    let unlock = "0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0"

    func hex(_ s: String) -> Data {
        Data(stride(from: 0, to: s.count, by: 2).map { UInt8(s.dropFirst($0).prefix(2), radix: 16)! })
    }

    func client(_ server: MockServer) -> Client {
        Client(server: server.url, token: "tok", key: content, app: "macos/test", session: server.session)
    }

    func failure(_ work: () async throws -> Void) async -> AppError? {
        do {
            try await work()
            return nil
        } catch {
            return error as? AppError
        }
    }

    var utc: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC")!
        return c
    }

    let british = Locale(identifier: "en_GB")

    func testServerTimesTakeGosNanoseconds() throws {
        let noon = 1_796_126_400.0 // 2026-12-01T12:00:00Z
        XCTAssertEqual(try XCTUnwrap(ServerTime.parse("2026-12-01T12:00:00Z")).timeIntervalSince1970, noon)
        XCTAssertEqual(try XCTUnwrap(ServerTime.parse("2026-12-01T12:00:00.123456789Z")).timeIntervalSince1970, noon + 0.123456789, accuracy: 1e-5)
        XCTAssertEqual(try XCTUnwrap(ServerTime.parse("2026-12-01T13:00:00.5+01:00")).timeIntervalSince1970, noon + 0.5, accuracy: 1e-5)
        XCTAssertNil(ServerTime.parse("yesterday"))
        XCTAssertNil(ServerTime.parse(""))
    }

    func testTheDeviceSaysWhatTheAccountPageShows() async throws {
        let server = MockServer { r in
            XCTAssertEqual(r.path, "/device")
            return (200, #"""
            {"id":"d1","name":"Mac","plan":"free","limits":{"clipBytes":16384,"devices":3},"email":"ana@example.com","deviceCount":2,
             "premium":{"clipBytes":1048576,"devices":24},"price":"$4.99","passkeys":true,"reports":true,
             "passwordChanged":"2026-12-01T12:00:00.5Z","emailChange":{"email":"ana.new@example.com","expires":"2026-12-10T12:00:00Z"},
             "emailChangeAfter":"2027-01-09T12:00:00Z"}
            """#)
        }
        let me = try await client(server).device()
        let account = try XCTUnwrap(me.account)
        XCTAssertEqual(account.planLine, "Free plan · 2 of 3 devices")
        XCTAssertEqual(account.price, "$4.99")
        XCTAssertEqual(account.passkeys, true)
        XCTAssertEqual(try XCTUnwrap(account.passwordChanged).timeIntervalSince1970, 1_796_126_400.5, accuracy: 1e-5)
        XCTAssertEqual(account.emailChange, EmailChange(email: "ana.new@example.com", expires: Date(timeIntervalSince1970: 1_796_904_000)))
        XCTAssertTrue(account.emailLocked(now: Date(timeIntervalSince1970: 1_796_817_600)))
        XCTAssertFalse(account.emailLocked(now: Date(timeIntervalSince1970: 1_799_496_001)))
        XCTAssertEqual(Labels.day(try XCTUnwrap(account.passwordChanged), locale: british, timeZone: utc.timeZone), "1 Dec 2026")
        XCTAssertEqual(Labels.longDay(try XCTUnwrap(account.emailChangeAfter), locale: british, timeZone: utc.timeZone), "9 January 2027")

        // Kept in the Keychain and read again; an earlier version's has none of it.
        XCTAssertEqual(try JSONDecoder().decode(AccountInfo.self, from: JSONEncoder().encode(account)), account)
        let earlier = try JSONDecoder().decode(AccountInfo.self, from: Data(#"{"email":"ana@example.com","plan":"free","limits":{"clipBytes":16384,"devices":3},"deviceCount":2}"#.utf8))
        XCTAssertNil(earlier.passwordChanged)
        XCTAssertNil(earlier.emailChange)
        XCTAssertFalse(earlier.emailLocked())
    }

    func testThePasskeyList() async throws {
        let server = MockServer { r in
            XCTAssertEqual([r.method, r.path], ["GET", "/device/passkeys"])
            return (200, #"""
            {"passkeys":[{"id":"p1","name":"Google Password Manager","credentialId":"AQID","unlocks":true,"created":"2026-12-01T10:00:00Z","lastUsed":"2026-12-09T08:00:00.123Z"},
                         {"id":"p2","name":"Bitwarden","credentialId":"BAUG","unlocks":false,"created":"2026-12-09T09:00:00Z"}],
             "rpId":"crosscopypaste.com","userId":"YWNjdC0x","now":"2026-12-09T12:00:00Z"}
            """#)
        }
        let list = try await client(server).passkeys()
        XCTAssertEqual(list.passkeys.map(\.name), ["Google Password Manager", "Bitwarden"])
        XCTAssertEqual(list.passkeys.map(\.unlocks), [true, false])
        XCTAssertEqual(list.passkeys.map(\.credentialId), ["AQID", "BAUG"])
        XCTAssertNil(list.passkeys[1].lastUsed)
        XCTAssertEqual(list.now, Date(timeIntervalSince1970: 1_796_817_600))

        let used = list.passkeys[0]
        func line(_ p: Passkey, daysLater: Double = 0) -> String {
            Labels.passkey(p, now: list.now.addingTimeInterval(daysLater * 86400), calendar: utc, locale: british)
        }
        XCTAssertEqual(line(used), "Added 1 Dec 2026 · Used today")
        XCTAssertEqual(line(used, daysLater: 1), "Added 1 Dec 2026 · Used yesterday")
        XCTAssertEqual(line(used, daysLater: 3), "Added 1 Dec 2026 · Used 3 days ago")
        XCTAssertEqual(line(used, daysLater: 10), "Added 1 Dec 2026 · Used on 9 Dec 2026")
        XCTAssertEqual(line(list.passkeys[1]), "Added 9 Dec 2026 · Not used yet")
    }

    func testANewPasswordsKeysAreMadeAsSigningUpMakesThem() throws {
        let kdf = try JSONDecoder().decode(CloudKeys.KDF.self, from: Data(kdfJSON.utf8))
        let new = try PasswordKeys(password: password, contentKey: content, kdf: kdf)
        XCTAssertEqual(Base64URL.encode(new.keys.publicKey), "3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY")
        XCTAssertEqual(try CloudKeys.unwrap(new.wrappedKey, with: new.keys.wrapKey), content)
        XCTAssertEqual(new.json["publicKey"] as? String, "3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY")
        let sent = try JSONDecoder().decode(CloudKeys.KDF.self, from: JSONSerialization.data(withJSONObject: try XCTUnwrap(new.json["kdf"] as? [String: Any])))
        XCTAssertEqual(sent, kdf)
    }

    /// Changing the password signs for "change-password" with the current
    /// password, and sends a new salt, the new sign-in key and the same
    /// content key wrapped with the new wrap key.
    func testChangingThePasswordKeepsTheContentKey() async throws {
        let current = try Curve25519.Signing.PublicKey(rawRepresentation: CloudKeys.Keys(unlock: hex(unlock)).publicKey)
        let kdfJSON = self.kdfJSON
        let server = MockServer { r in
            switch r.path {
            case "/api/login/start":
                XCTAssertEqual(r.json["email"] as? String, "ana@example.com")
                return (200, #"{"challenge":"c1","kdf":\#(kdfJSON)}"#)
            case "/device/account/password":
                XCTAssertEqual(r.authorization, "Bearer tok")
                guard r.json["challenge"] as? String == "c1", let signature = (r.json["signature"] as? String).flatMap(Base64URL.decode),
                      current.isValidSignature(signature, for: Data("ccopy v2 change-password:c1".utf8))
                else { return (403, #"{"error":"wrong password"}"#) }
                return (204, "")
            default:
                return (404, "{}")
            }
        }
        let api = CloudAPI(app: "macos/test", server: server.url, session: server.session)
        let proof = try await api.proof(email: "ana@example.com", password: password, for: .changePassword)
        try await client(server).changePassword(to: "New password 7", proof: proof)

        let sent = try XCTUnwrap(server.requests.last)
        XCTAssertEqual([sent.method, sent.path], ["POST", "/device/account/password"])
        let kdf = try JSONDecoder().decode(CloudKeys.KDF.self, from: JSONSerialization.data(withJSONObject: try XCTUnwrap(sent.json["kdf"] as? [String: Any])))
        XCTAssertNotEqual(kdf.salt, "EBESExQVFhcYGRobHB0eHw", "a new salt")
        XCTAssertEqual([kdf.m, kdf.t, kdf.p], [65536, 3, 4])
        let keys = try CloudKeys.Keys(unlock: CloudKeys.unlockKey(password: "New password 7", kdf: kdf))
        XCTAssertEqual(sent.json["publicKey"] as? String, Base64URL.encode(keys.publicKey))
        let wrapped = try XCTUnwrap((sent.json["wrappedKey"] as? String).flatMap(Base64URL.decode))
        XCTAssertEqual(try CloudKeys.unwrap(wrapped, with: keys.wrapKey), content, "the same content key: every device carries on")

        // Signed with a wrong password: the Cloud says so with 403.
        let wrong = await failure { try await self.client(server).changePassword(to: "New password 7", proof: .signature(challenge: "c1", signature: Data([1]))) }
        XCTAssertEqual(wrong, .wrongPassword)
    }

    /// The password's keys, kept while the new address is typed, sign a
    /// fresh challenge when it's sent.
    func testAProofCanBeSignedLater() async throws {
        var challenges = 0
        let kdfJSON = self.kdfJSON
        let server = MockServer { _ in
            challenges += 1
            return (200, #"{"challenge":"c\#(challenges)","kdf":\#(kdfJSON)}"#)
        }
        let api = CloudAPI(app: "macos/test", server: server.url, session: server.session)
        let keys = try await api.signingKeys(email: "ana@example.com", password: password)
        guard case .signature(let challenge, let signature) = try await api.proof(email: "ana@example.com", keys: keys, for: .changeEmail)
        else { return XCTFail("not a signature") }
        XCTAssertEqual(challenge, "c2")
        let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: CloudKeys.Keys(unlock: hex(unlock)).publicKey)
        XCTAssertTrue(publicKey.isValidSignature(signature, for: Data("ccopy v2 change-email:c2".utf8)))
        XCTAssertFalse(publicKey.isValidSignature(signature, for: Data("ccopy v2 delete-account:c2".utf8)))
    }

    func testChangingTheEmail() async throws {
        let waiting = #"{"emailChange":{"email":"ana.new@example.com","expires":"2026-12-10T12:00:00Z"}}"#
        let server = MockServer { r in
            switch (r.method, r.path) {
            case ("POST", "/device/account/email"):
                if r.json["challenge"] as? String == "wrong" { return (403, #"{"error":"wrong password"}"#) }
                switch r.json["email"] as? String ?? "" {
                case "ana.new@exmaple.com": return (400, #"{"error":"that address can’t receive email: check it for a typo"}"#)
                case "again@example.com":
                    return (409, #"{"error":"you can change your email once a month: next on 9 January 2027","after":"2027-01-09T12:00:00Z"}"#)
                default: return (202, waiting)
                }
            case ("POST", "/device/account/email/again"): return (202, waiting)
            case ("DELETE", "/device/account/email"): return (204, "")
            default: return (404, "{}")
            }
        }
        let c = client(server)
        let proof = Proof.signature(challenge: "c", signature: Data([1]))
        let change = try await c.changeEmail(to: "ana.new@example.com", proof: proof)
        XCTAssertEqual(change, EmailChange(email: "ana.new@example.com", expires: Date(timeIntervalSince1970: 1_796_904_000)))
        let sent = try XCTUnwrap(server.requests.last)
        XCTAssertEqual(sent.json["email"] as? String, "ana.new@example.com")
        XCTAssertEqual(sent.json["challenge"] as? String, "c")
        XCTAssertEqual(sent.json["signature"] as? String, "AQ")

        let typo = await failure { _ = try await c.changeEmail(to: "ana.new@exmaple.com", proof: proof) }
        XCTAssertEqual(typo, .message("That address can’t receive email: check it for a typo."))
        let month = await failure { _ = try await c.changeEmail(to: "again@example.com", proof: proof) }
        XCTAssertEqual(month, .message("You can change your email once a month: next on 9 January 2027."))
        let wrong = await failure { _ = try await c.changeEmail(to: "ana.new@example.com", proof: .signature(challenge: "wrong", signature: Data([1]))) }
        XCTAssertEqual(wrong, .wrongPassword)

        let again = try await c.sendEmailChangeAgain()
        XCTAssertEqual(again, change)
        try await c.cancelEmailChange()
        XCTAssertEqual(server.requests.suffix(2).map(\.path), ["/device/account/email/again", "/device/account/email"])
    }

    func answer(_ id: [UInt8]) -> PasskeyAnswer {
        PasskeyAnswer(credentialID: Data(id), clientDataJSON: Data("{}".utf8), authenticatorData: Data([4]), signature: Data([5]),
                      userHandle: Data([6]), prf: Data(repeating: 7, count: 32))
    }

    /// A passkey stands in for the password, and only the account's own are
    /// asked. One the Cloud refuses gets 403, said in its words (a wrong
    /// password's stays "That isn’t your password."); a 401 is always this
    /// device being signed out.
    func testDeletingTheAccountWithAPasskey() async throws {
        var rpId = "crosscopypaste.com"
        let server = MockServer { r in
            switch r.path {
            case "/device/passkey/confirm/start":
                XCTAssertEqual(r.json["purpose"] as? String, "delete-account")
                return (200, #"{"publicKey":{"challenge":"AAEC","rpId":"\#(rpId)","timeout":120000,"userVerification":"required","allowCredentials":[{"type":"public-key","id":"AQID"},{"type":"public-key","id":"BAUG","transports":["internal"]}]}}"#)
            case "/device/account":
                XCTAssertEqual(r.method, "DELETE")
                if r.json["challenge"] as? String == "wrong" { return (403, #"{"error":"wrong password"}"#) }
                if r.json["challenge"] != nil { return (401, #"{"error":"this device isn't set up, or was revoked: add it again in the web UI"}"#) }
                switch (r.json["passkey"] as? [String: Any])?["id"] as? String ?? "" {
                case "AQID": return (204, "")
                case "BAUG": return (401, #"{"error":"this device isn't set up, or was revoked: add it again in the web UI"}"#)
                default: return (403, #"{"error":"that passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password"}"#)
                }
            default:
                return (404, "{}")
            }
        }
        let c = client(server)
        let options = try await c.passkeyConfirmOptions(for: .deleteAccount)
        XCTAssertEqual(options.challenge, Data([0, 1, 2]))
        XCTAssertEqual(options.rpId, "crosscopypaste.com")
        XCTAssertEqual(options.allowed, [Data([1, 2, 3]), Data([4, 5, 6])])

        try await c.deleteAccount(.passkey(answer([1, 2, 3])))
        let sent = try XCTUnwrap(server.requests.last)
        let passkey = try XCTUnwrap(sent.json["passkey"] as? [String: Any])
        XCTAssertEqual(passkey["id"] as? String, "AQID")
        XCTAssertEqual(passkey["type"] as? String, "public-key")
        XCTAssertNil(passkey["clientExtensionResults"], "the PRF output never leaves the device")
        XCTAssertNil(sent.json["challenge"])

        let refused = await failure { try await c.deleteAccount(.passkey(self.answer([7, 8, 9]))) }
        XCTAssertEqual(refused, .message("That passkey isn’t on any account: it may have been removed, or its account deleted. Sign in with your password."))
        let wrong = await failure { try await c.deleteAccount(.signature(challenge: "wrong", signature: Data([1]))) }
        XCTAssertEqual(wrong, .wrongPassword)
        let signedOut = await failure { try await c.deleteAccount(.passkey(self.answer([4, 5, 6]))) }
        XCTAssertEqual(signedOut, .revoked)
        let removed = await failure { try await c.deleteAccount(.signature(challenge: "c", signature: Data([1]))) }
        XCTAssertEqual(removed, .revoked)

        rpId = "evil.example"
        let other = await failure { _ = try await c.passkeyConfirmOptions(for: .deleteAccount) }
        XCTAssertEqual(other, .message("The server's answer wasn't what this app expects."), "only the site's own passkeys")
    }

    /// The new passkey goes as WebAuthn's RegistrationResponseJSON, with
    /// nothing in clientExtensionResults; with PRF, the content key goes too,
    /// wrapped with the passkey's PRF key.
    func testAddingAPasskeyWrapsTheContentKeyWithItsPRF() async throws {
        var rpId = "crosscopypaste.com"
        let server = MockServer { r in
            switch r.path {
            case "/device/passkeys/start":
                guard r.json["challenge"] as? String == "c" else { return (403, #"{"error":"wrong password"}"#) }
                return (200, #"""
                {"publicKey":{"rp":{"id":"\#(rpId)","name":"Cross Copy Paste"},"user":{"id":"YWNjdC0x","name":"ana@example.com","displayName":"ana@example.com"},
                 "challenge":"AAEC","pubKeyCredParams":[{"type":"public-key","alg":-8}],"timeout":120000,
                 "excludeCredentials":[{"type":"public-key","id":"AQID"}],"authenticatorSelection":{"residentKey":"required","userVerification":"required"},"attestation":"none"}}
                """#)
            case "/device/passkeys":
                return (201, #"{"passkey":{"id":"p3","name":"iCloud Keychain","credentialId":"CQk","unlocks":true,"created":"2026-12-09T12:00:00Z"}}"#)
            default:
                return (404, "{}")
            }
        }
        let c = client(server)
        let options = try await c.passkeyCreationOptions(proof: .signature(challenge: "c", signature: Data([1])))
        XCTAssertEqual(options.challenge, Data([0, 1, 2]))
        XCTAssertEqual(options.rpId, "crosscopypaste.com")
        XCTAssertEqual(options.userID, Data("acct-1".utf8))
        XCTAssertEqual(options.userName, "ana@example.com")
        XCTAssertEqual(options.exclude, [Data([1, 2, 3])])

        let prf = Data(repeating: 7, count: 32)
        let made = NewPasskey(credentialID: Data([9, 9]), clientDataJSON: Data("{}".utf8), attestationObject: Data([0xA0]), attachment: "platform", prf: nil)
        try await c.addPasskey(made.with(prf: prf))
        let sent = try XCTUnwrap(server.requests.last)
        XCTAssertEqual(Set(sent.json.keys), ["credential", "wrappedKey"])
        let credential = try XCTUnwrap(sent.json["credential"] as? [String: Any])
        XCTAssertEqual(credential["id"] as? String, "CQk")
        XCTAssertEqual(credential["rawId"] as? String, "CQk")
        XCTAssertEqual(credential["type"] as? String, "public-key")
        XCTAssertEqual(credential["authenticatorAttachment"] as? String, "platform")
        XCTAssertEqual((credential["clientExtensionResults"] as? [String: Any])?.isEmpty, true, "the PRF output never leaves the device")
        let response = try XCTUnwrap(credential["response"] as? [String: Any])
        XCTAssertEqual(response["clientDataJSON"] as? String, "e30")
        XCTAssertEqual(response["attestationObject"] as? String, "oA")
        XCTAssertEqual((response["transports"] as? [Any])?.count, 0)
        let wrapped = try XCTUnwrap((sent.json["wrappedKey"] as? String).flatMap(Base64URL.decode))
        XCTAssertEqual(try CloudKeys.unwrap(wrapped, with: CloudKeys.passkeyWrapKey(prf: prf)), content)

        // Without PRF it signs in, and the password unlocks: no key goes.
        try await c.addPasskey(made)
        XCTAssertEqual(Set(try XCTUnwrap(server.requests.last).json.keys), ["credential"])
        XCTAssertNil(made.with(prf: Data(count: 16)).prf, "a PRF output is 32 bytes")

        let wrong = await failure { _ = try await c.passkeyCreationOptions(proof: .signature(challenge: "x", signature: Data([1]))) }
        XCTAssertEqual(wrong, .wrongPassword)
        rpId = "evil.example"
        let other = await failure { _ = try await c.passkeyCreationOptions(proof: .signature(challenge: "c", signature: Data([1]))) }
        XCTAssertEqual(other, .message("The server's answer wasn't what this app expects."), "only for the site itself")
    }

    func testRemovingAPasskey() async throws {
        let server = MockServer { r in
            r.method == "DELETE" && r.path == "/device/passkeys/p1" ? (204, "") : (404, #"{"error":"no such passkey"}"#)
        }
        try await client(server).removePasskey(id: "p1")
        let gone = await failure { try await self.client(server).removePasskey(id: "p2") }
        XCTAssertEqual(gone, .message("No such passkey."))
    }

    /// The Mac's Go Premium: a code is checked, and one for the whole price gives Premium.
    func testPromoCodes() async throws {
        let server = MockServer { r in
            let code = r.json["code"] as? String ?? ""
            switch (r.path, code) {
            case ("/device/promo", "ccopy-7k4m-q2xp-9dht"): return (200, #"{"code":"CCOPY-7K4M-Q2XP-9DHT","percent":100,"price":"$0"}"#)
            case ("/device/promo", "HALF"): return (200, #"{"code":"CCOPY-HALF-HALF-HALF","percent":50,"price":"$2.49"}"#)
            case ("/device/premium", "CCOPY-7K4M-Q2XP-9DHT"): return (200, #"{"plan":"premium","limits":{"clipBytes":1048576,"devices":24}}"#)
            case ("/device/premium", "CCOPY-HALF-HALF-HALF"): return (402, #"{"error":"that code doesn't cover the whole price, and paying isn't open yet"}"#)
            case ("/device/old", _): return (404, "404 page not found")
            default: return (404, #"{"error":"that code isn't right, or it was used or has expired"}"#)
            }
        }
        let c = client(server)
        let full = try await c.checkPromo("ccopy-7k4m-q2xp-9dht")
        XCTAssertEqual(full, Promo(code: "CCOPY-7K4M-Q2XP-9DHT", percent: 100, price: "$0"))
        let half = try await c.checkPromo("HALF")
        XCTAssertEqual(half, Promo(code: "CCOPY-HALF-HALF-HALF", percent: 50, price: "$2.49"))
        let bad = await failure { _ = try await c.checkPromo("CCOPY-AAAA-AAAA-AAAA") }
        XCTAssertEqual(bad, .message("That code isn't right, or it was used or has expired."))
        try await c.goPremium(code: "CCOPY-7K4M-Q2XP-9DHT")
        let part = await failure { try await c.goPremium(code: "CCOPY-HALF-HALF-HALF") }
        XCTAssertEqual(part, .message("That code doesn't cover the whole price, and paying isn't open yet."))
        // A Cloud without the route says so in no words of its own.
        let old = await failure { _ = try await c.call("POST", "/device/old", ownWords: [404]) }
        XCTAssertEqual(old, .message("The server doesn't know this request. Update this app and the server."))
    }

    /// The same four rules as the web, and never a symbol.
    func testTheNewPasswordsRules() {
        XCTAssertEqual(PasswordRules("").list.map(\.label), ["At least 10 characters", "An uppercase letter", "A lowercase letter", "A number"])
        XCTAssertTrue(PasswordRules("Correcthorse7").ok, "no symbol needed")
        XCTAssertFalse(PasswordRules("Correct horse").ok)
    }

    func testProofs() throws {
        XCTAssertEqual(Proof.signature(challenge: "c", signature: Data([1])).json as? [String: String], ["challenge": "c", "signature": "AQ"])
        let passkey = try XCTUnwrap(Proof.passkey(answer([1, 2, 3])).json["passkey"] as? [String: Any])
        XCTAssertEqual(passkey["id"] as? String, "AQID")
        XCTAssertEqual(ProofPurpose.allCases.map(\.rawValue), ["change-password", "change-email", "add-passkey", "delete-account"])
    }
}
