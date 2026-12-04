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

    func testLimitsWithoutADeviceLimitStillDecode() throws {
        let l = try JSONDecoder().decode(Limits.self, from: Data(#"{"clipBytes":1048576}"#.utf8))
        XCTAssertEqual(l, Limits(clipBytes: 1 << 20, devices: 0))
        let account = AccountInfo(email: "ana@example.com", plan: "free", limits: Limits(clipBytes: 16 << 10, devices: 3), deviceCount: 2, premium: nil)
        XCTAssertEqual(account.planLine, "Free plan · 2 of 3 devices")
    }
}
