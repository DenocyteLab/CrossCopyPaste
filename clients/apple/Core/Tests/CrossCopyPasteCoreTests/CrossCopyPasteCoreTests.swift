import Foundation
import XCTest
@testable import CrossCopyPasteCore

/// The protocol's test vectors (docs/protocol.md), as the server, web UI and
/// Android app check them too.
final class E2ETests: XCTestCase {
    let key = Base64URL.decode("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")!

    func testDecryptsTheVectorClip() throws {
        XCTAssertEqual(try E2E.open(iv: "AAECAwQFBgcICQoL", data: "WeCzm3KL6ov-kAiKK2slOmgyniQACCDvJXfkxio2yWov9A", key: key), "Hello, 世界 👋")
    }

    func testSealsClipsThatOpenAgain() throws {
        let a = try E2E.seal("Hello, 世界 👋", key: key)
        let b = try E2E.seal("Hello, 世界 👋", key: key)
        XCTAssertNotEqual(a.iv, b.iv, "a fresh IV every time")
        XCTAssertEqual(Base64URL.decode(a.iv)?.count, 12)
        XCTAssertEqual(a.chars, 11)
        XCTAssertEqual(try E2E.open(iv: a.iv, data: a.data, key: key), "Hello, 世界 👋")
    }

    func testRefusesOtherKeysAndTampering() throws {
        let sealed = try E2E.seal("not for you", key: key)
        XCTAssertThrowsError(try E2E.open(iv: sealed.iv, data: sealed.data, key: Data(repeating: 7, count: 32))) {
            XCTAssertEqual($0 as? AppError, .decrypt)
        }
        var data = Base64URL.decode(sealed.data)!
        data[0] ^= 1
        XCTAssertThrowsError(try E2E.open(iv: sealed.iv, data: Base64URL.encode(data), key: key))
        XCTAssertThrowsError(try E2E.open(iv: "!!", data: sealed.data, key: key))
    }

    func testBase64URL() {
        XCTAssertEqual(Base64URL.encode(Data([0, 1, 2])), "AAEC")
        XCTAssertEqual(Base64URL.decode("AAE"), Data([0, 1]))
        XCTAssertEqual(Base64URL.decode("AAE="), Data([0, 1]))
        XCTAssertNil(Base64URL.decode("AA+E"))
    }

    func testCharacters() {
        XCTAssertEqual(E2E.chars(""), 0)
        XCTAssertEqual(E2E.chars("👋🏽"), 2)
        XCTAssertEqual(E2E.chars("héllo"), 5)
    }
}

final class SetupCodeTests: XCTestCase {
    func encode(_ o: [String: Any]) -> String {
        "ccopy1-" + Base64URL.encode(try! JSONSerialization.data(withJSONObject: o))
    }

    var good: [String: Any] {
        ["v": 1, "u": "https://clips.example.com", "t": "tok-ABC_123", "k": "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "n": "Ana’s phone 📱", "e": 1_800_000_000]
    }

    func testReadsCodesAndLinks() throws {
        let code = encode(good)
        for text in [code, "  \(code)\n", "ccopy://setup#\(code)", "https://clips.example.com/join#\(code)"] {
            let c = try XCTUnwrap(SetupCode.parse(text), text)
            XCTAssertEqual(c.url.absoluteString, "https://clips.example.com")
            XCTAssertEqual(c.host, "clips.example.com")
            XCTAssertEqual(c.token, "tok-ABC_123")
            XCTAssertEqual(c.name, "Ana’s phone 📱")
            XCTAssertEqual(c.expires, Date(timeIntervalSince1970: 1_800_000_000))
            XCTAssertEqual(c.key.count, 32)
        }
    }

    /// Only an address exactly as a browser writes it: the same list in every app.
    func testServerAddresses() {
        for u in ["https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example"] {
            XCTAssertTrue(SetupCode.isServerURL(u), u)
        }
        for u in ["https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u{e9}.example"] {
            XCTAssertFalse(SetupCode.isServerURL(u), u)
        }
    }

    /// Numbers from a link or a server can't stop the app.
    func testNumbersOutOfRange() {
        XCTAssertNil(SetupCode.parse(encode(good.merging(["e": 1e30]) { $1 })))
        XCTAssertFalse(Words.clip(Int64.max).isEmpty)
        XCTAssertFalse(Words.clip(Int64.min).isEmpty)
        XCTAssertFalse(Labels.left(.infinity).isEmpty)
        XCTAssertFalse(Labels.left(1e30).isEmpty)
        _ = Labels.ago(Date(timeIntervalSince1970: -1e30)) // whatever it says
    }

    func testCarriesTheServersOwnCertificate() throws {
        XCTAssertNil(try XCTUnwrap(SetupCode.parse(encode(good))).caSHA256)
        var own = good
        own["c"] = good["k"]
        XCTAssertEqual(SetupCode.parse(encode(own))?.caSHA256?.count, 32)
    }

    func testRejectsEverythingElse() {
        func with(_ key: String, _ value: Any?) -> String {
            var o = good
            o[key] = value
            return encode(o)
        }
        for bad: String? in [
            nil, "", "hello", "ccopy1-", "ccopy1-not json!",
            "ccopy2-" + encode(good).dropFirst(5),
            with("v", 2), with("u", "http://insecure.example"), with("u", "https://h/path"),
            with("k", "c2hvcnQ"), with("e", "soon"), with("t", ""), with("n", nil), with("c", "c2hvcnQ"),
            with("e", -1), with("n", String(repeating: "x", count: 41)), with("n", "a\u{202e}b"),
            encode(good.merging(["u": "https://crosscopypaste.com", "c": good["k"]!]) { $1 }),
        ] {
            XCTAssertNil(SetupCode.parse(bad), bad ?? "nil")
        }
    }
}

final class LabelsTests: XCTestCase {
    func testWording() {
        XCTAssertEqual(Labels.chars(1), "1 character")
        XCTAssertEqual(Labels.chars(1204), "1,204 characters")
        XCTAssertEqual(Labels.app("windows/0.2.0"), "Windows app")
        XCTAssertEqual(Labels.app("ios"), "iPhone app")
        XCTAssertEqual(Labels.app("macos/0.2.0"), "Mac app")
        XCTAssertNil(Labels.app(nil))
        XCTAssertEqual(Labels.left(45), "45 s")
        XCTAssertEqual(Labels.left(8 * 60), "8 min")
        XCTAssertEqual(Labels.left(80 * 60), "1 h 20 min")
    }

    func testAgo() {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        let now = calendar.date(from: DateComponents(year: 2026, month: 11, day: 30, hour: 14, minute: 32))!
        XCTAssertEqual(Labels.ago(now.addingTimeInterval(-20), now: now, calendar: calendar), "Just now")
        XCTAssertEqual(Labels.ago(now.addingTimeInterval(-120), now: now, calendar: calendar), "2 min ago")
        XCTAssertEqual(Labels.ago(now.addingTimeInterval(-3 * 3600), now: now, calendar: calendar), "3 h ago")
        XCTAssertEqual(Labels.ago(now.addingTimeInterval(-20 * 3600), now: now, calendar: calendar), "Yesterday")
        XCTAssertEqual(Labels.ago(now.addingTimeInterval(-3 * 86400), now: now, calendar: calendar), "3 days ago")
    }
}

/// A round trip against a real server when CCOPY_IT_SETUP_CODE (a fresh code for
/// a new device) is set.
final class CertificateTests: XCTestCase {
    func testFingerprintsAndPEM() {
        // SHA-256 of nothing, as the server would print it.
        XCTAssertEqual(Client.fingerprint(Data()), "E3:B0:C4:42:98:FC:1C:14:9A:FB:F4:C8:99:6F:B9:24:27:AE:41:E4:64:9B:93:4C:A4:95:99:1B:78:52:B8:55")
        let pem = "-----BEGIN CERTIFICATE-----\nAAEC\nAwQ=\n-----END CERTIFICATE-----\n"
        XCTAssertEqual(Client.der(fromPEM: Data(pem.utf8)), Data([0, 1, 2, 3, 4]))
        XCTAssertNil(Client.der(fromPEM: Data("not a certificate".utf8)))
    }
}

final class LiveServerTests: XCTestCase {
    func testRoundTrip() async throws {
        guard let code = SetupCode.parse(ProcessInfo.processInfo.environment["CCOPY_IT_SETUP_CODE"]) else {
            throw XCTSkip("set CCOPY_IT_SETUP_CODE to a fresh setup code to test against a server")
        }
        let setup = Client(server: code.url, token: code.token, key: code.key, app: "ios/test")
        let claimed = try await setup.claim()
        XCTAssertEqual(claimed.device.name, code.name)
        XCTAssertNotEqual(claimed.token, code.token)
        let client = setup.with(token: claimed.token)
        let me = try await client.device()
        XCTAssertEqual(me.name, code.name)
        XCTAssertTrue(["local", "web"].contains(me.via ?? ""), "via: \(me.via ?? "none")")
        do {
            _ = try await setup.claim()
            XCTFail("a setup code worked twice")
        } catch {
            XCTAssertEqual(error as? AppError, .revoked)
        }
        let renamed = try await client.rename(to: "  Test   iPhone ")
        XCTAssertEqual(renamed.name, "Test iPhone")
        let text = "from the iPhone\nünïcödé 🎉\n"
        let sealed = try await client.send(text)
        XCTAssertEqual(sealed.chars, E2E.chars(text))
        let got = try await client.receive()
        XCTAssertEqual(got?.text, text)
        XCTAssertEqual(got?.from, "Test iPhone")
        XCTAssertEqual(got?.fromApp, "ios/test")
        do {
            _ = try await Client(server: code.url, token: "not-a-token", key: code.key, app: "ios/test").device()
            XCTFail("a wrong token worked")
        } catch {
            XCTAssertEqual(error as? AppError, .revoked)
        }
    }
}
