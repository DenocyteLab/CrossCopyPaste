#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
import XCTest
@testable import CrossCopyPasteCore

/// The protocol's test vectors (docs/protocol.md), as the server, web UI and
/// Android app check them too.
final class E2ETests: XCTestCase {
    let key = Base64URL.decode("39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA")!

    let text = "Hello, 世界 👋"
    let header = E2E.Header(at: 1_796_000_000_000, from: "Pixel 9", app: "android/0.3.0")
    var sent: Date { Date(timeIntervalSince1970: Double(header.at) / 1000) }

    func testDecryptsTheVectorClip() throws {
        let got = try E2E.open(iv: "AAECAwQFBgcICQoL", data: "aqe-gz-d-1h_MN8vl3vllcmJ1PjTNOgdQDFkareOnaUVov9iBh6NniuP558fHRUc5SjaARiNqtgHA3yE1gc048zLfhZKv66PpYNM3-Me4Po8EkTE8i1sfogVVi6aYw", key: key, now: sent, maxAge: 60)
        XCTAssertEqual(got, E2E.Opened(header: header, text: text))
    }

    func testSealsClipsThatOpenAgain() throws {
        let a = try E2E.seal(text, key: key, header: header)
        let b = try E2E.seal(text, key: key, header: header)
        XCTAssertNotEqual(a.iv, b.iv, "a fresh IV every time")
        XCTAssertEqual(Base64URL.decode(a.iv)?.count, 12)
        XCTAssertEqual(a.chars, 11)
        XCTAssertEqual(try E2E.open(iv: a.iv, data: a.data, key: key, now: sent, maxAge: 60), E2E.Opened(header: header, text: text))
    }

    func testRefusesOtherKeysAndTampering() throws {
        let sealed = try E2E.seal("not for you", key: key, header: header)
        XCTAssertThrowsError(try E2E.open(iv: sealed.iv, data: sealed.data, key: Data(repeating: 7, count: 32), now: sent, maxAge: 60)) {
            XCTAssertEqual($0 as? AppError, .decrypt)
        }
        var data = Base64URL.decode(sealed.data)!
        data[0] ^= 1
        XCTAssertThrowsError(try E2E.open(iv: sealed.iv, data: Base64URL.encode(data), key: key, now: sent, maxAge: 60))
        XCTAssertThrowsError(try E2E.open(iv: "!!", data: sealed.data, key: key, now: sent, maxAge: 60))
    }

    /// The server may have kept a clip: it's only opened for a while.
    func testOldClipsAreRefused() throws {
        let sealed = try E2E.seal(text, key: key, header: header)
        for after in [0.0, 60, -60] {
            XCTAssertEqual(try E2E.open(iv: sealed.iv, data: sealed.data, key: key, now: sent.addingTimeInterval(after), maxAge: 60).text, text)
        }
        for after in [61.0, -61] {
            XCTAssertThrowsError(try E2E.open(iv: sealed.iv, data: sealed.data, key: key, now: sent.addingTimeInterval(after), maxAge: 60)) {
                guard case .message(let m)? = $0 as? AppError else { return XCTFail("\($0)") }
                XCTAssertTrue(m.contains("too old"))
            }
        }
    }

    func testTheHeaderIsChecked() throws {
        func open(_ plain: String) throws -> E2E.Opened {
            let box = try AES.GCM.seal(Data(plain.utf8), using: SymmetricKey(data: key), nonce: AES.GCM.Nonce(data: Data(count: 12)), authenticating: Data("ccopy v2 clip".utf8))
            return try E2E.open(iv: Base64URL.encode(Data(count: 12)), data: Base64URL.encode(box.ciphertext + box.tag), key: key, now: Date(timeIntervalSince1970: 0), maxAge: 60)
        }
        for bad in ["hi", "\nhi", "{}\nhi", #"{"at":"1","from":"x","app":""}"# + "\nhi", #"{"at":1.5,"from":"x","app":""}"# + "\nhi",
                    String(repeating: " ", count: 300) + #"{"at":1,"from":"x","app":""}"# + "\nhi"] {
            XCTAssertThrowsError(try open(bad), bad)
        }
        let got = try open(#"{"at":1,"from":"a\u202eb\u0007"# + String(repeating: "c", count: 60) + #"","app":"Bad App"}"# + "\nline 1\nline 2")
        XCTAssertEqual(got, E2E.Opened(header: E2E.Header(at: 1, from: "ab" + String(repeating: "c", count: 38), app: ""), text: "line 1\nline 2"))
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
        "ccopy2-" + Base64URL.encode(try! JSONSerialization.data(withJSONObject: o))
    }

    var good: [String: Any] {
        ["v": 2, "u": "https://clips.example.com", "t": "tok-ABC_123", "k": "39o4sOB1mM0Z42D3W8rhMJxHc5YI6ZLUw0_mg_OcgVA", "n": "Ana’s phone 📱", "e": 1_800_000_000]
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
            XCTAssertEqual(c.secret.count, 32)
        }
    }

    /// A link to one server with a code for another: somebody put it together.
    func testLinksAreForTheirOwnServer() {
        let code = encode(good)
        for link in ["https://crosscopypaste.com/join#", "https://clips.example.com/other#", "https://clips.example.com.evil.example/join#", "HTTPS://evil.example/join#"] {
            XCTAssertNil(SetupCode.parse(link + code), link)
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
            nil, "", "hello", "ccopy2-", "ccopy2-not json!",
            "ccopy1-" + encode(good).dropFirst(7),
            with("v", 1), with("u", "http://insecure.example"), with("u", "https://h/path"),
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
        XCTAssertEqual(Labels.app("windows/0.3.0"), "Windows app")
        XCTAssertEqual(Labels.app("ios"), "iPhone app")
        XCTAssertEqual(Labels.app("macos/0.3.0"), "Mac app")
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
    func testPEM() {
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
        let setup = Client(server: code.url, token: code.token, app: "ios/test")
        let claimed = try await setup.claim()
        XCTAssertEqual(claimed.device.name, code.name)
        XCTAssertNotEqual(claimed.token, code.token)
        let key = try CloudKeys.setupKey(secret: code.secret, wrapped: claimed.wrappedKey)
        let client = Client(server: code.url, token: claimed.token, key: key, app: "ios/test", name: "Test iPhone")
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
            _ = try await Client(server: code.url, token: "not-a-token", key: key, app: "ios/test").device()
            XCTFail("a wrong token worked")
        } catch {
            XCTAssertEqual(error as? AppError, .revoked)
        }
    }
}
