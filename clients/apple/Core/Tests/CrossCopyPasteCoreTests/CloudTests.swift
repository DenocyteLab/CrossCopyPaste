import Foundation
import XCTest
@testable import CrossCopyPasteCore
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// The protocol's Cloud test vectors (docs/protocol.md), as the server, the
/// web app and the other apps check them.
final class CloudTests: XCTestCase {
    func hex(_ s: String) -> Data {
        Data(stride(from: 0, to: s.count, by: 2).map { UInt8(s.dropFirst($0).prefix(2), radix: 16)! })
    }

    func hexOf(_ d: Data) -> String { d.map { String(format: "%02x", $0) }.joined() }

    let unlock = "0b1731ad9c7707b67cc98b17986267c8f67f415ba39e04b4610ce1cc7713f2f0"
    let kdf = CloudKeys.KDF(salt: Data((0x10 ... 0x1f).map { UInt8($0) }), m: 65536, t: 3, p: 4)

    func testArgon2idMatchesRFC9106() {
        let tag = Argon2.id(password: Data(repeating: 1, count: 32), salt: Data(repeating: 2, count: 16), t: 3, m: 32, p: 4,
                            secret: Data(repeating: 3, count: 8), associated: Data(repeating: 4, count: 12))
        XCTAssertEqual(tag.map(hexOf), "0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659")
    }

    func testUnlockKeyIsArgon2idOfTheNFCPassword() throws {
        // "ä" typed as one character, or as "a" and a combining diaeresis.
        for password in ["correct horse battery st\u{e4}ple", "correct horse battery sta\u{308}ple"] {
            XCTAssertEqual(hexOf(try CloudKeys.unlockKey(password: password, kdf: kdf)), unlock, password)
        }
    }

    func testKeysComeFromTheUnlockKey() throws {
        let keys = try CloudKeys.Keys(unlock: hex(unlock))
        XCTAssertEqual(hexOf(keys.seed), "f2f0004abb5ef0a97d85c1438ecc3db4fb301023ab090ba10f0ebd940290dcd7")
        XCTAssertEqual(Base64URL.encode(keys.publicKey), "3UKv9tER1PLiDcjZRRzsQKh0TPPlLaVfWB7_olja9xY")
        XCTAssertEqual(hexOf(keys.wrapKey), "2cc0a8282b7cb7a9dbd0493900e80fcca8a7710b9042f68765348f7443a58cc4")
        // CryptoKit's Ed25519 signatures are randomised, so check that both
        // the vector's and ours verify with the public key.
        let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.publicKey)
        let message = Data("ccopy v2 login:test-challenge".utf8)
        let vector = Base64URL.decode("qk3yyxih2QtS_dNLU_zXgM23V5s1ocpSGCjzkpgautOjI29pqKDr-6wUtyHjLjBmqOCPTk7v9Dhl4JRX8fqFBw")!
        XCTAssertTrue(publicKey.isValidSignature(vector, for: message))
        XCTAssertTrue(publicKey.isValidSignature(try keys.sign("login", challenge: "test-challenge"), for: message))
        XCTAssertFalse(publicKey.isValidSignature(try keys.sign("login", challenge: "another"), for: message))
    }

    func testTheContentKeyUnwrapsAndWrapsAgain() throws {
        let keys = try CloudKeys.Keys(unlock: hex(unlock))
        let wrapped = Base64URL.decode("AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY")!
        let content = try CloudKeys.unwrap(wrapped, with: keys.wrapKey)
        XCTAssertEqual(Base64URL.encode(content), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
        XCTAssertEqual(try CloudKeys.wrap(content, with: keys.wrapKey, nonce: try AES.GCM.Nonce(data: wrapped.prefix(12))), wrapped)
        XCTAssertThrowsError(try CloudKeys.unwrap(wrapped, with: Data(repeating: 0, count: 32)))
        XCTAssertNotEqual(try CloudKeys.wrap(content, with: keys.wrapKey), try CloudKeys.wrap(content, with: keys.wrapKey), "a fresh IV every time")
    }

    let browserPublic = "BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q"
    let phonePublic = "BB8UAUa_sbJR-E9N2-DUzc_Xev2YSpUg41eUAh-DErue7JlaCLH6dwTfPcwLUKlmUmP7dxH5X5-KRJxQluR8iSs"

    func testASignatureIsForOnePurpose() throws {
        let keys = try CloudKeys.Keys(unlock: hex(unlock))
        let publicKey = try Curve25519.Signing.PublicKey(rawRepresentation: keys.publicKey)
        let signature = try keys.sign("delete-account", challenge: "c")
        XCTAssertTrue(publicKey.isValidSignature(signature, for: Data("ccopy v2 delete-account:c".utf8)))
        XCTAssertFalse(publicKey.isValidSignature(signature, for: Data("ccopy v2 login:c".utf8)))
    }

    func testASetupCodesSecretOpensTheContentKey() throws {
        let secret = Data((0x60 ..< 0x80).map { UInt8($0) })
        let wrapped = Base64URL.decode("AAECAwQFBgcICQoLm554W_ilCxLpsgT8u_T6HJ9vw8a1p-3A6Is1qtdm9nxkvI-y-ts5ZZu3FRVtqVNy")!
        XCTAssertEqual(Base64URL.encode(try CloudKeys.setupKey(secret: secret, wrapped: wrapped)), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
        XCTAssertThrowsError(try CloudKeys.setupKey(secret: Data(count: 32), wrapped: wrapped))
        XCTAssertThrowsError(try CloudKeys.setupKey(secret: secret, wrapped: Data()))
    }

    func testUnlockingABrowserMakesTheVectorKeyOnBothSides() throws {
        let browser = try P256.KeyAgreement.PrivateKey(rawRepresentation: Data((1 ... 32).map { UInt8($0) }))
        let phone = try P256.KeyAgreement.PrivateKey(rawRepresentation: Data((33 ... 64).map { UInt8($0) }))
        let b = Base64URL.decode(browserPublic)!, p = Base64URL.decode(phonePublic)!
        XCTAssertEqual(browser.publicKey.x963Representation, b)
        XCTAssertEqual(PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.\(browserPublic)")?.number, "614 742")
        XCTAssertEqual(phone.publicKey.x963Representation, p)
        let want = "5229f6ecde8964967004fbe1f67dae5d56e3b981d684a910ef36888c78805ce3"
        XCTAssertEqual(hexOf(try PhoneUnlock.wrapKey(phone, theirs: b, browser: b, phone: p)), want)
        XCTAssertEqual(hexOf(try PhoneUnlock.wrapKey(browser, theirs: p, browser: b, phone: p)), want)
        let wrapped = Base64URL.decode("AAECAwQFBgcICQoLCIFXn4YxGH3heyrfu4-mdeO8rwYjGgvGQKOii_uU4j1NfL1q8XeSsbuQPDfhMZeu")!
        XCTAssertEqual(Base64URL.encode(try CloudKeys.unwrap(wrapped, with: hex(want))), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
    }

    func testOnlyThatBrowserOpensTheAnswer() throws {
        let content = Data((0 ..< 32).map { UInt8($0) })
        let unlock = try XCTUnwrap(PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.\(browserPublic)"))
        XCTAssertEqual(unlock.id, "AAAAAAAAAAAAAAAAAAAAAA")
        let a = try unlock.answer(contentKey: content)
        let b = Base64URL.decode(browserPublic)!
        func key(_ first: Int) throws -> Data {
            let k = try P256.KeyAgreement.PrivateKey(rawRepresentation: Data((first ..< first + 32).map { UInt8($0) }))
            return try PhoneUnlock.wrapKey(k, theirs: a.publicKey, browser: b, phone: a.publicKey)
        }
        XCTAssertEqual(try CloudKeys.unwrap(a.wrappedKey, with: try key(1)), content)
        XCTAssertThrowsError(try CloudKeys.unwrap(a.wrappedKey, with: try key(2)))

        // A point that isn't on the curve is refused, and so are links that aren't codes.
        var off = b
        off[64] &+= 1
        XCTAssertThrowsError(try PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.\(Base64URL.encode(off))")!.answer(contentKey: content))
        for bad in [nil, "", "ccopy://setup#x", "ccopy://unlock#", "ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA", "ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.\(browserPublic)x"] {
            XCTAssertNil(PhoneUnlock.parse(bad))
        }
    }

    /// The QR code's link opens the app itself; its page's button is ccopy://.
    func testUnlockLinks() {
        let id = "AAAAAAAAAAAAAAAAAAAAAA"
        for link in ["https://crosscopypaste.com/approve#", "ccopy://unlock#"] {
            XCTAssertEqual(PhoneUnlock.parse("\(link)\(id).\(browserPublic)")?.id, id, link)
        }
        for link in ["https://clips.example.com/approve#", "https://crosscopypaste.com/join#", "https://www.crosscopypaste.com/approve#", "http://crosscopypaste.com/approve#", "ccopy://setup#"] {
            XCTAssertNil(PhoneUnlock.parse("\(link)\(id).\(browserPublic)"), link)
        }
    }

    /// The passkeys asked for are always the site's own, whatever the server says.
    func testPasskeysAreTheSitesOwn() async throws {
        var rpId = "crosscopypaste.com"
        let server = MockServer { r in
            XCTAssertEqual(r.path, "/api/passkey/login/start")
            return (200, #"{"publicKey":{"challenge":"AAEC","rpId":"\#(rpId)"}}"#)
        }
        let api = CloudAPI(app: "ios/test", server: server.url, session: server.session)
        let options = try await api.passkeyOptions()
        XCTAssertEqual(options.rpId, "crosscopypaste.com")
        XCTAssertEqual(options.challenge, Data([0, 1, 2]))
        for other in ["evil.example", "www.crosscopypaste.com", ""] {
            rpId = other
            do {
                _ = try await api.passkeyOptions()
                XCTFail("asked for \(other)'s passkeys")
            } catch {
                XCTAssertEqual(error as? AppError, .message("The server's answer wasn't what this app expects."))
            }
        }
    }

    func testTheSelfHostedSecretGivesItsKeysToo() throws {
        let keys = try CloudKeys.Keys(unlock: hex("000102030405060708090a0b0c0d0e"))
        XCTAssertEqual(Base64URL.encode(keys.publicKey), "cfgtw4MdXYDh4yXq11_wsHT1djeonaB7x0tHXef80Rg")
        let content = try CloudKeys.unwrap(Base64URL.decode("AAECAwQFBgcICQoL4x1L8IdFce-Vt-YInNICE46gw3KzvCY_2Nn_4K49wqyUi66idaiicix9Wsv4qai0")!, with: keys.wrapKey)
        XCTAssertEqual(Base64URL.encode(content), "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")
    }

    func testUnsafeKDFParametersAreRefused() throws {
        let salt = Data((0x10 ... 0x1f).map { UInt8($0) })
        XCTAssertNoThrow(try kdf.checked())
        for bad in [
            CloudKeys.KDF(salt: salt, m: 32768, t: 3, p: 4), CloudKeys.KDF(salt: salt, m: 65536, t: 2, p: 4),
            CloudKeys.KDF(salt: salt, m: 65536, t: 3, p: 1), CloudKeys.KDF(salt: salt, m: 262_145, t: 3, p: 4), CloudKeys.KDF(salt: salt, m: 65536, t: 3, p: 17),
            CloudKeys.KDF(salt: salt, m: 65536, t: 5, p: 4), CloudKeys.KDF(salt: Data([1, 2, 3]), m: 65536, t: 3, p: 4),
        ] {
            XCTAssertThrowsError(try bad.checked(), "\(bad)")
        }
        var secret = kdf
        secret.type = "secret"
        XCTAssertThrowsError(try secret.checked())
        let new = CloudKeys.KDF.new()
        XCTAssertEqual(try new.checked().salt.count, 16)
        XCTAssertEqual([new.m, new.t, new.p], [65536, 3, 4])
    }

    func testPasswordRulesMatchTheWeb() {
        XCTAssertTrue(PasswordRules("Correct horse 7").ok)
        XCTAssertFalse(PasswordRules("Short 7a").length)
        XCTAssertFalse(PasswordRules("correct horse 7").upper)
        XCTAssertFalse(PasswordRules("CORRECT HORSE 7").lower)
        XCTAssertFalse(PasswordRules("Correct horse battery").digit)
        XCTAssertEqual(PasswordRules("correct horse").met, 2)
        XCTAssertTrue(PasswordRules(String(repeating: "👋", count: 10)).length)
    }

    func testClipSizesInWords() {
        XCTAssertEqual(Words.clip(16 << 10), "about 2,500 words")
        XCTAssertEqual(Words.clip(1 << 20), "about 150,000 words")
        XCTAssertEqual(Words.pages(1 << 20), "a whole novel")
        XCTAssertEqual(Words.pages(16 << 10), "around 5 pages")
    }

    func testAFullPlanSaysWhichDevicesFillIt() {
        let body = Data(#"{"error":"x","plan":"free","limit":3,"devices":[{"id":"a","name":"Pixel 9","app":"android/0.3.0","lastSeen":"2026-12-01T12:00:00Z","created":"2026-11-01T12:00:00Z","pending":false},{"id":"b","name":"Laptop","created":"2026-11-01T12:00:00Z","pending":false}]}"#.utf8)
        guard case .planFull(let plan, let limit, let devices)? = CloudAPI.planFull(body) else { return XCTFail("not a full plan") }
        XCTAssertEqual(plan, "free")
        XCTAssertEqual(limit, 3)
        XCTAssertEqual(devices.map(\.name), ["Pixel 9", "Laptop"])
        XCTAssertNotNil(devices[0].lastSeen)
        XCTAssertNil(devices[1].lastSeen)
        XCTAssertNil(CloudAPI.planFull(Data(#"{"error":"x"}"#.utf8)))
    }

    let content = "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA"
    let prf = "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f"
    let passkeyWrapped = "AAECAwQFBgcICQoLgTBHnuIyMAqqObX804zHxd9UYrmhBySz7wDKUHwKDkNROifiglfECAubR92mZRIg"
    let passwordWrapped = "AAECAwQFBgcICQoL8iRzEmdGPo5suvqNZhih34FlzHEVYsKO2webUvSpkOJbg_Af-9EiuvDWAgyGtEDY"

    func testAPasskeysPRFOpensTheContentKey() throws {
        XCTAssertEqual(CloudKeys.prfInput, Data("ccopy v2 passkey".utf8))
        let wrapKey = CloudKeys.passkeyWrapKey(prf: hex(prf))
        XCTAssertEqual(hexOf(wrapKey), "b07aace778cb44012bb2a93c94b3f9cbb1bf732bde227af19841e03e8a029ad4")
        XCTAssertEqual(Base64URL.encode(try CloudKeys.unwrap(Base64URL.decode(passkeyWrapped)!, with: wrapKey)), content)
    }

    func answer(prf: Data?) -> PasskeyAnswer {
        PasskeyAnswer(credentialID: Data([1, 2, 3]), clientDataJSON: Data("{}".utf8), authenticatorData: Data([4]), signature: Data([5]),
                      userHandle: Data([6]), prf: prf)
    }

    /// A passkey's answer, as a device: never the password's wrapped key or the KDF.
    func signedIn(_ extra: String) -> Data {
        Data(#"{"id":"d1","name":"iPhone","token":"tok","email":"ana@example.com"\#(extra)}"#.utf8)
    }

    func testThePasskeysAnswerKeepsItsPRFHere() throws {
        let json = answer(prf: hex(prf)).json
        XCTAssertEqual(json["id"] as? String, "AQID")
        XCTAssertEqual(json["rawId"] as? String, "AQID")
        XCTAssertEqual(json["type"] as? String, "public-key")
        XCTAssertNil(json["clientExtensionResults"], "the PRF output never leaves the device")
        let response = try XCTUnwrap(json["response"] as? [String: String])
        XCTAssertEqual(response, ["clientDataJSON": "e30", "authenticatorData": "BA", "signature": "BQ", "userHandle": "Bg"])
        XCTAssertNil(answer(prf: Data(count: 16)).prf, "a PRF output is 32 bytes")
    }

    func testAPasskeyWithPRFUnlocksByItself() throws {
        let body = signedIn(#","passkeyWrappedKey":"\#(passkeyWrapped)""#)
        guard case .done(let session, let email) = try CloudAPI.passkeySession(body, answer: answer(prf: hex(prf)), unwrap: { _ in XCTFail(); return Data() })
        else { return XCTFail("not unlocked") }
        XCTAssertEqual(Base64URL.encode(session.contentKey), content)
        XCTAssertEqual([session.token, session.name, email], ["tok", "iPhone", "ana@example.com"])
    }

    func testAPasskeyWithoutPRFUsesTheKeyThisDeviceKept() throws {
        let mine = CloudKeys.newContentKey()
        let kept = try CloudKeys.wrap(Base64URL.decode(content)!, with: mine)
        let body = signedIn(#","browserWrappedKey":"\#(Base64URL.encode(kept))""#)
        guard case .done(let session, _) = try CloudAPI.passkeySession(body, answer: answer(prf: nil), unwrap: { try CloudKeys.unwrap($0, with: mine) })
        else { return XCTFail("not unlocked") }
        XCTAssertEqual(Base64URL.encode(session.contentKey), content)
    }

    func testAPasskeyWithoutPRFAsksForThePasswordOnce() async throws {
        // A PRF output that doesn't open its wrapped key counts as none, too.
        let body = signedIn(#","passkeyWrappedKey":"\#(passkeyWrapped)""#)
        guard case .unlock(let pending) = try CloudAPI.passkeySession(body, answer: answer(prf: Data(count: 32)), unwrap: { $0 })
        else { return XCTFail("unlocked without the password") }
        XCTAssertEqual([pending.email, pending.token, pending.credentialId], ["ana@example.com", "tok", "AQID"])
        // The password is needed with the account's address, to prove it.
        XCTAssertThrowsError(try CloudAPI.passkeySession(Data(#"{"token":"tok"}"#.utf8), answer: answer(prf: nil), unwrap: { $0 }))

        // The Cloud: a challenge and the KDF for the address, then the
        // password's wrapped key for a signature for "get-key" with the
        // device's token (docs/protocol.md, Passkeys).
        let signer = try Curve25519.Signing.PublicKey(rawRepresentation: CloudKeys.Keys(unlock: hex(unlock)).publicKey)
        var challenges = 0
        let server = MockServer { r in
            switch r.path {
            case "/api/login/start":
                challenges += 1
                XCTAssertEqual(r.json["email"] as? String, "ana@example.com")
                return (200, #"{"challenge":"c\#(challenges)","kdf":{"type":"argon2id","salt":"EBESExQVFhcYGRobHB0eHw","m":65536,"t":3,"p":4}}"#)
            case "/device/key":
                XCTAssertEqual(r.method, "POST")
                XCTAssertEqual(r.authorization, "Bearer tok")
                guard let challenge = r.json["challenge"] as? String, let signature = (r.json["signature"] as? String).flatMap(Base64URL.decode),
                      signer.isValidSignature(signature, for: Data("ccopy v2 get-key:\(challenge)".utf8))
                else { return (401, #"{"error":"wrong password"}"#) }
                return (200, #"{"wrappedKey":"\#(self.passwordWrapped)"}"#)
            default:
                return (404, "{}")
            }
        }
        let api = CloudAPI(app: "ios/test", server: server.url, session: server.session)
        do {
            _ = try await api.unlock(pending, password: "not it")
            XCTFail("a wrong password unlocked")
        } catch {
            XCTAssertEqual(error as? AppError, .message("That isn’t your password."))
        }
        let session = try await api.unlock(pending, password: "correct horse battery st\u{e4}ple")
        XCTAssertEqual(Base64URL.encode(session.contentKey), content)
        XCTAssertEqual([session.token, session.name], ["tok", "iPhone"])
        XCTAssertEqual(server.requests.map(\.path), ["/api/login/start", "/device/key", "/api/login/start", "/device/key"])
        XCTAssertNil(server.requests[0].authorization, "starting is the same as for signing in")
    }

    func testUnlockingWaitsAfterTooManyTries() async throws {
        let server = MockServer { r in
            r.path == "/device/key" ? (429, #"{"error":"too many tries: wait 2 seconds"}"#)
                : (200, #"{"challenge":"c","kdf":{"type":"argon2id","salt":"EBESExQVFhcYGRobHB0eHw","m":65536,"t":3,"p":4}}"#)
        }
        guard case .unlock(let pending) = try CloudAPI.passkeySession(signedIn(""), answer: answer(prf: nil), unwrap: { $0 })
        else { return XCTFail("unlocked without the password") }
        do {
            _ = try await CloudAPI(app: "ios/test", server: server.url, session: server.session).unlock(pending, password: "anything")
            XCTFail("unlocked after too many tries")
        } catch {
            XCTAssertEqual(error as? AppError, .message("Too many tries. Wait a moment, then try again."))
        }
    }

    /// An emailed code is tied to the attempt that asked for it: a new code
    /// sends the attempt there is, and joins it, so an earlier email's code
    /// still works; finishing sends the attempt the server last gave.
    func testANewCodeJoinsTheAttemptThereIs() async throws {
        // As the Cloud does: each email has its own code, and an attempt
        // takes any of its last 3.
        var codes: [String: [String]] = [:]
        var emails = 0
        let server = MockServer { r in
            switch r.path {
            case "/api/signup":
                emails += 1
                var attempt = r.json["attempt"] as? String ?? ""
                if codes[attempt] == nil { attempt = "attempt-\(codes.count + 1)" }
                codes[attempt, default: []].append("12345\(emails)")
                return (200, #"{"attempt":"\#(attempt)"}"#)
            case "/api/signup/finish":
                guard let attempt = r.json["attempt"] as? String, let code = r.json["code"] as? String,
                      codes[attempt]?.suffix(3).contains(code) == true
                else { return (400, #"{"error":"wrong or expired code"}"#) }
                // The key it wrapped, back as signing in gives it.
                let wrapped = r.json["wrappedKey"] as? String ?? ""
                return (201, #"{"id":"d1","name":"iPhone","token":"tok","wrappedKey":"\#(wrapped)"}"#)
            default:
                return (404, "{}")
            }
        }
        let api = CloudAPI(app: "ios/test", server: server.url, session: server.session)
        let first = try await api.startSignUp(email: "ana@example.com")
        XCTAssertNil(server.requests[0].json["attempt"], "the first asks without one")
        let again = try await api.startSignUp(email: "ana@example.com", attempt: first)
        XCTAssertEqual(again, first, "a new code joins it")
        XCTAssertEqual(server.requests[1].json["attempt"] as? String, first)
        // One the server no longer knows: it gives another, which is the one to keep.
        let other = try await api.startSignUp(email: "ana@example.com", attempt: "forgotten")
        XCTAssertNotEqual(other, first)
        do {
            _ = try await api.finishSignUp(email: "ana@example.com", attempt: other, code: "123451", password: "Correct horse 7", deviceName: "iPhone")
            XCTFail("another attempt's code was taken")
        } catch {
            XCTAssertEqual(error as? CloudError, .badCode("That code isn't right, or it expired. Check the email, or ask for a new one."))
        }
        // The first email's code, after a second was asked for.
        let session = try await api.finishSignUp(email: "ana@example.com", attempt: first, code: "123451", password: "Correct horse 7", deviceName: "iPhone")
        XCTAssertEqual(session.token, "tok")
        XCTAssertEqual(session.contentKey.count, 32)
        XCTAssertEqual(server.requests.last?.json["email"] as? String, "ana@example.com")

        // An answer without one is a server this app doesn't know.
        let old = MockServer { _ in (202, "") }
        do {
            _ = try await CloudAPI(app: "ios/test", server: old.url, session: old.session).startSignUp(email: "ana@example.com")
            XCTFail("signed up without an attempt")
        } catch {
            XCTAssertEqual(error as? AppError, .message("The server's answer wasn't what this app expects."))
        }
    }

    func testLimitsWithoutADeviceLimitStillDecode() throws {
        let l = try JSONDecoder().decode(Limits.self, from: Data(#"{"clipBytes":1048576}"#.utf8))
        XCTAssertEqual(l, Limits(clipBytes: 1 << 20, devices: 0))
        let account = AccountInfo(email: "ana@example.com", plan: "free", limits: Limits(clipBytes: 16 << 10, devices: 3), deviceCount: 2, premium: nil)
        XCTAssertEqual(account.planLine, "Free plan · 2 of 3 devices")
    }
}
