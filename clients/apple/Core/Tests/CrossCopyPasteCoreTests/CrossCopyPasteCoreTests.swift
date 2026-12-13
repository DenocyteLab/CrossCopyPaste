#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(Security)
import Security
#endif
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
            XCTAssertThrowsError(try open(bad), bad) {
                XCTAssertEqual($0 as? AppError, .unreadable, "opened, so not a different key")
            }
        }
        let got = try open(#"{"at":1,"from":"a\u202eb\u0007"# + String(repeating: "c", count: 60) + #"","app":"Bad App"}"# + "\nline 1\nline 2")
        XCTAssertEqual(got, E2E.Opened(header: E2E.Header(at: 1, from: "ab" + String(repeating: "c", count: DeviceName.maxLength - 2), app: ""), text: "line 1\nline 2"))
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
        for u in ["https://crosscopypaste.com", "https://192.168.1.10:8443", "https://tower.local:8443", "https://nas", "https://[fd00::10]:8443", "https://xn--caf-dma.example",
                  "https://mycrosscopypaste.com", "https://xcrosscopypaste.com", "https://crosscopypaste.com.example", "https://crosscopypaste.co"] {
            XCTAssertTrue(SetupCode.isServerURL(u), u)
        }
        for u in ["https://crosscopypaste.com@evil.example", "https://crosscopypaste.com\\@evil.example", "https://CrossCopyPaste.com", "https://crosscopypaste.com.", "https://crosscopypaste.com:443", "https://h:0443", "https://h:99999", "https://h:", "https://a b", "https://-h", "https://h_x", "https://h/", "https://h?x", "https://%68", "https://", "HTTPS://h", "https://h..x", "https://h\n", "https://caf\u{e9}.example",
                  // The Cloud's name on another port, or under it, is the Cloud: only at its own address.
                  "https://crosscopypaste.com:8443", "https://www.crosscopypaste.com", "https://www.crosscopypaste.com:8443", "https://clips.crosscopypaste.com:8443", "https://a.b.crosscopypaste.com"] {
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
            with("e", -1), with("n", "a\u{202e}b"),
            encode(good.merging(["u": "https://crosscopypaste.com", "c": good["k"]!]) { $1 }),
            // Not the Cloud's own address, but its name: refused, not taken for a server of your own.
            with("u", "https://www.crosscopypaste.com"), with("u", "https://crosscopypaste.com:8443"),
        ] {
            XCTAssertNil(SetupCode.parse(bad), bad ?? "nil")
        }
        // A long name (from a server that allows one) is cut, not refused.
        XCTAssertEqual(SetupCode.parse(with("n", String(repeating: "x", count: 41)))?.name, String(repeating: "x", count: 24))
    }
}

/// Claiming a setup code (docs/protocol.md, Devices): with a value only this
/// app makes, the same each time, so claiming again after a lost answer
/// works, and nobody who copied the code can.
final class ClaimTests: XCTestCase {
    func hex(_ s: String) -> Data {
        Data(stride(from: 0, to: s.count, by: 2).map { UInt8(s.dropFirst($0).prefix(2), radix: 16)! })
    }

    func testTheClaimIsHMACSHA256OfTheSetupToken() {
        // RFC 4231, test case 2.
        XCTAssertEqual(Client.claimValue(key: Data("Jefe".utf8), token: "what do ya want for nothing?"),
                       Base64URL.encode(hex("5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843")))
        let key = Data(repeating: 7, count: 32)
        XCTAssertEqual(Client.claimValue(key: key, token: "tok-ABC_123").count, 43, "32 bytes, base64url without padding")
        XCTAssertNotEqual(Client.claimValue(key: key, token: "tok-ABC_123"), Client.claimValue(key: key, token: "tok-ABC_124"))
        XCTAssertNotEqual(Client.claimValue(key: key, token: "tok-ABC_123"), Client.claimValue(key: Data(repeating: 8, count: 32), token: "tok-ABC_123"))
    }

    func testClaimingAgainSendsTheSameAndAnotherAppIsRefused() async throws {
        // As the server does: the first claim's value is the code's; another gets 409.
        let refused = "this setup code was already used by another app: if that wasn't you, remove that device and change your password or secret"
        var first: String?
        let server = MockServer { r in
            guard r.method == "POST", r.path == "/device/claim", r.authorization == "Bearer setup-token", let claim = r.json["claim"] as? String else {
                return (400, #"{"error":"not a claim"}"#)
            }
            if first == nil { first = claim }
            guard claim == first else { return (409, #"{"error":"\#(refused)"}"#) }
            return (200, #"{"id":"d1","name":"iPhone","token":"own-token","wrappedKey":"AAEC"}"#)
        }
        let setup = Client(server: server.url, token: "setup-token", app: "ios/test", session: server.session)
        let mine = Data(repeating: 7, count: 32)
        let claimed = try await setup.claim(key: mine)
        XCTAssertEqual([claimed.device.id, claimed.device.name, claimed.token], ["d1", "iPhone", "own-token"])
        XCTAssertEqual(claimed.wrappedKey, Data([0, 1, 2]))
        // The answer got lost: claiming again (as after a restart) works.
        _ = try await setup.claim(key: mine)
        XCTAssertEqual(server.requests.map { $0.json["claim"] as? String }, [Client.claimValue(key: mine, token: "setup-token"), Client.claimValue(key: mine, token: "setup-token")])
        XCTAssertEqual(server.requests.map { Array($0.json.keys) }, [["claim"], ["claim"]])
        do {
            _ = try await setup.claim(key: Data(repeating: 8, count: 32))
            XCTFail("another app's claim was taken")
        } catch {
            XCTAssertEqual(error as? AppError, .message("This setup code was already used by another app: if that wasn't you, remove that device and change your password or secret."))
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

/// A server's own certificate: a code names its CA, and the app trusts that CA
/// for that server only.
final class CertificateTests: XCTestCase {
    // Made with openssl as the server makes them (P-256; the CA vouches for
    // web servers only), valid from 2026-01-01: a CA, another CA, and a
    // certificate for clips.example.com from each.
    let ca = Data(base64Encoded: "MIIBcjCCARegAwIBAgIUctRQ6qBaTECforWbTIjh2ONg6/AwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBDQSBjYTAeFw0yNjAxMDEwMDAwMDBaFw0zNjAxMDEwMDAwMDBaMBUxEzARBgNVBAMMClRlc3QgQ0EgY2EwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAASxoerNmcK6mNJeM2N027Ae+69pEjsTmIlmIE49AIKZeyhOk/jd7j5Iy1uAbu2OIB9WInbfD6kGzdw1iLWNCi0jo0UwQzASBgNVHRMBAf8ECDAGAQH/AgEAMA4GA1UdDwEB/wQEAwIBBjAdBgNVHQ4EFgQU5b8M5zq9sDWYd9wVLvdAcY0g3vswCgYIKoZIzj0EAwIDSQAwRgIhANWJcigs8v5SEIXoetBAweDzRpTtjB/6fV8uMmR7eUu3AiEAjxtba/5w6+yW7YVehCcWqPgmtOT/oHep3/q/b32niSI=")!
    let otherCA = Data(base64Encoded: "MIIBdzCCAR2gAwIBAgIUerhHmgXPv0YwiCygkLNIC02LNbgwCgYIKoZIzj0EAwIwGDEWMBQGA1UEAwwNVGVzdCBDQSBvdGhlcjAeFw0yNjAxMDEwMDAwMDBaFw0zNjAxMDEwMDAwMDBaMBgxFjAUBgNVBAMMDVRlc3QgQ0Egb3RoZXIwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQbE2WTtAw3Rm9snRJVTAgqGdRkPthz7HdIGhlyjZ04ruIJRxuFlWZ7ScDY6l7ehL20UjOv9l8cuizeyt3AnrAZo0UwQzASBgNVHRMBAf8ECDAGAQH/AgEAMA4GA1UdDwEB/wQEAwIBBjAdBgNVHQ4EFgQU4Pum7NNE9qngPPBgPTlqgFQK5QkwCgYIKoZIzj0EAwIDSAAwRQIgW9PlzEQAw6gvsNuzOKApqSlT5/MP2xBOGiJaPELk/R8CIQCAq1sOC75rCj/dels4uV7J+WAW/ig5TbqacV6Jzw2lag==")!
    let leaf = Data(base64Encoded: "MIIBzzCCAXSgAwIBAgIUP0IgeGmHR0jygTm5oUk/dbxu12AwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBDQSBjYTAeFw0yNjAxMDEwMDAwMDBaFw0yNzAyMDEwMDAwMDBaMBwxGjAYBgNVBAMMEWNsaXBzLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAER+EihwhLqIKZ1IPss5pws0Qc1odFUvBNnvfzbiAf5EiYzndODoBwy4wFW5uDFOfUMs1yBQbxMK3u4N9O36AwCaOBmjCBlzAMBgNVHRMBAf8EAjAAMA4GA1UdDwEB/wQEAwIHgDATBgNVHSUEDDAKBggrBgEFBQcDATAiBgNVHREEGzAZghFjbGlwcy5leGFtcGxlLmNvbYcEwKgBCjAfBgNVHSMEGDAWgBTlvwznOr2wNZh33BUu90BxjSDe+zAdBgNVHQ4EFgQUVtLPzjdkKVi2D7EQvl64nbol7DswCgYIKoZIzj0EAwIDSQAwRgIhALBEfPAcqmHwyrVQYRzONWBgquwb0VW2txUD32H5ZCVFAiEAnaOlSL0+paA4/IO48fFh6LsRiPR19+RoBjJcgpFeC9Q=")!
    let otherLeaf = Data(base64Encoded: "MIIB0TCCAXegAwIBAgIUPd0sT5dK1TJQCRMniQi99p/0djAwCgYIKoZIzj0EAwIwGDEWMBQGA1UEAwwNVGVzdCBDQSBvdGhlcjAeFw0yNjAxMDEwMDAwMDBaFw0yNzAyMDEwMDAwMDBaMBwxGjAYBgNVBAMMEWNsaXBzLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE1tEaJEuZh5Svel4OmyYLLQpRODqJNnMROyeOvagdbHS2NtIvfrItLPebNM70zI8aQQ4r5XKFmlCqUKPPl1NXE6OBmjCBlzAMBgNVHRMBAf8EAjAAMA4GA1UdDwEB/wQEAwIHgDATBgNVHSUEDDAKBggrBgEFBQcDATAiBgNVHREEGzAZghFjbGlwcy5leGFtcGxlLmNvbYcEwKgBCjAfBgNVHSMEGDAWgBTg+6bs00T2qeA88GA9OWqAVArlCTAdBgNVHQ4EFgQUFnzsmhh8YCOBWFbkSunY8rncQiMwCgYIKoZIzj0EAwIDSAAwRQIgRPlu/3CEFAFeijpd2v8Uj6f1g3glmedoPID2ffUdtRoCIQDuHUtlXzq75xpEOY1OSGQTJw2KGtsQTpp+yX62O5umag==")!

    func testPEM() {
        let pem = "-----BEGIN CERTIFICATE-----\nAAEC\nAwQ=\n-----END CERTIFICATE-----\n"
        XCTAssertEqual(Client.der(fromPEM: Data(pem.utf8)), Data([0, 1, 2, 3, 4]))
        XCTAssertNil(Client.der(fromPEM: Data("not a certificate".utf8)))
    }

    /// The CA from GET /ca.crt is trusted only if it's the one the code names.
    func testOnlyTheCANamedInTheCodeIsTaken() throws {
        func code(naming ca: Data) -> SetupCode {
            SetupCode(url: URL(string: "https://192.168.1.10:8443")!, token: "t", secret: Data(count: 32), name: "Mac", expires: .distantFuture,
                      caSHA256: Data(SHA256.hash(data: ca)))
        }
        XCTAssertEqual(try Client.checked(ca, for: code(naming: ca)), ca)
        XCTAssertThrowsError(try Client.checked(otherCA, for: code(naming: ca))) {
            XCTAssertEqual($0 as? AppError, .message("The certificate at 192.168.1.10:8443 isn't your server's: something else may be answering there. Nothing was set up."))
        }
    }

    #if canImport(Security)
    func testReadsCertificatesAsPEMOrDER() {
        let pem = "-----BEGIN CERTIFICATE-----\n\(ca.base64EncodedString(options: .lineLength64Characters))\n-----END CERTIFICATE-----\n"
        XCTAssertEqual(Client.certificate(Data(pem.utf8)), ca)
        XCTAssertEqual(Client.certificate(ca), ca)
        XCTAssertNil(Client.certificate(Data("not a certificate".utf8)))
    }

    /// What the server sends checked against the CA alone: issued by it, for
    /// the address asked.
    func testTheServersCAIsTheOnlyOneTrusted() throws {
        func certificate(_ der: Data) throws -> SecCertificate {
            try XCTUnwrap(SecCertificateCreateWithData(nil, der as CFData))
        }
        func trusts(_ leaf: Data, at host: String, anchor: Data) throws -> Bool {
            var trust: SecTrust?
            let made = SecTrustCreateWithCertificates(try certificate(leaf), SecPolicyCreateSSL(true, host as CFString), &trust)
            XCTAssertEqual(made, errSecSuccess)
            let t = try XCTUnwrap(trust)
            // While the test certificates are valid, whenever this runs.
            let dated = SecTrustSetVerifyDate(t, Date(timeIntervalSince1970: 1_780_000_000) as CFDate)
            XCTAssertEqual(dated, errSecSuccess)
            return ServerTrust.trusts(t, anchor: try certificate(anchor))
        }
        XCTAssertTrue(try trusts(leaf, at: "clips.example.com", anchor: ca))
        XCTAssertFalse(try trusts(leaf, at: "elsewhere.example", anchor: ca), "for another address")
        XCTAssertFalse(try trusts(otherLeaf, at: "clips.example.com", anchor: ca), "from another CA")
        XCTAssertFalse(try trusts(leaf, at: "clips.example.com", anchor: otherCA), "with another CA")
    }

    /// A stored CA that can't be read trusts nothing, rather than anything,
    /// and says so as an untrusted certificate, not as a server that can't be
    /// reached.
    func testACAThatCantBeReadTrustsNothing() async {
        guard case .anchor = ServerTrust.Mode(trusting: ca) else { return XCTFail("the CA wasn't read") }
        guard case .nothing = ServerTrust.Mode(trusting: Data("not a certificate".utf8)) else { return XCTFail("trusted a broken CA") }
        let broken = Client(server: URL(string: "https://192.168.1.10:8443")!, token: "t", app: "ios/test", trusting: Data("not a certificate".utf8))
        do {
            _ = try await broken.device()
            XCTFail("connected with a broken CA")
        } catch {
            XCTAssertEqual(error as? AppError, .untrusted(host: "192.168.1.10:8443"))
        }
    }

    /// Requests go only where they were made: a redirect isn't followed, with
    /// any trust (the Android and Windows apps don't follow them either).
    func testRedirectsAreNotFollowed() {
        XCTAssertTrue(Client.systemSession.delegate is ServerTrust)
        XCTAssertTrue(Client(server: URL(string: "https://clips.example.com")!, token: "t", app: "ios/test").session === Client.systemSession)
        XCTAssertTrue(CloudAPI(app: "ios/test").session === Client.systemSession)
        let url = URL(string: "https://www.crosscopypaste.com/device")!
        let elsewhere = URLRequest(url: URL(string: "https://crosscopypaste.com/device")!)
        let moved = HTTPURLResponse(url: url, statusCode: 308, httpVersion: "HTTP/1.1", headerFields: ["Location": "https://crosscopypaste.com/device"])!
        let task = URLSession.shared.dataTask(with: url)
        for mode in [ServerTrust.Mode.system, .unchecked, .nothing, ServerTrust.Mode(trusting: ca)] {
            var next: URLRequest? = elsewhere
            ServerTrust(mode).urlSession(.shared, task: task, willPerformHTTPRedirection: moved, newRequest: elsewhere) { next = $0 }
            XCTAssertNil(next)
        }
    }
    #endif
}

/// Whether a code moves a device: if it does, the apps ask first.
final class JoiningTests: XCTestCase {
    func code(_ url: URL) -> SetupCode {
        SetupCode(url: url, token: "t", secret: Data(count: 32), name: "iPhone", expires: .distantFuture)
    }

    func testOnlyTheSameServerWithTheSameCertificateStays() {
        let home = URL(string: "https://192.168.1.10:8443")!
        let own = code(home), ca = Data([1]), other = Data([2])
        XCTAssertFalse(own.isCloud)
        XCTAssertTrue(own.keeps(url: home, ca: ca, email: nil, joinedCA: ca, joinedEmail: nil))
        XCTAssertTrue(own.keeps(url: home, ca: nil, email: nil, joinedCA: nil, joinedEmail: nil))
        // The same address with another certificate leaves the setup: somebody
        // else may be answering there.
        XCTAssertFalse(own.keeps(url: home, ca: ca, email: nil, joinedCA: other, joinedEmail: nil))
        XCTAssertFalse(own.keeps(url: home, ca: ca, email: nil, joinedCA: nil, joinedEmail: nil))
        XCTAssertFalse(own.keeps(url: home, ca: nil, email: nil, joinedCA: ca, joinedEmail: nil))
        XCTAssertFalse(own.keeps(url: URL(string: "https://192.168.1.11:8443")!, ca: ca, email: nil, joinedCA: ca, joinedEmail: nil))
        // Another server could claim any account: only the Cloud's counts.
        XCTAssertTrue(own.keeps(url: home, ca: ca, email: "ana@example.com", joinedCA: ca, joinedEmail: "bob@example.com"))
        // The question then says the certificate changed, and only then.
        XCTAssertTrue(own.changesCertificate(url: home, ca: ca, joinedCA: other))
        XCTAssertTrue(own.changesCertificate(url: home, ca: ca, joinedCA: nil))
        XCTAssertTrue(own.changesCertificate(url: home, ca: nil, joinedCA: ca))
        XCTAssertFalse(own.changesCertificate(url: home, ca: ca, joinedCA: ca))
        XCTAssertFalse(own.changesCertificate(url: URL(string: "https://192.168.1.11:8443")!, ca: ca, joinedCA: other))
    }

    func testOnTheCloudTheAccountCounts() {
        let cloud = code(CloudAPI.url)
        XCTAssertTrue(cloud.isCloud)
        XCTAssertTrue(cloud.keeps(url: CloudAPI.url, ca: nil, email: "ana@example.com", joinedCA: nil, joinedEmail: "ana@example.com"))
        XCTAssertFalse(cloud.keeps(url: CloudAPI.url, ca: nil, email: "ana@example.com", joinedCA: nil, joinedEmail: "bob@example.com"))
        XCTAssertFalse(cloud.keeps(url: URL(string: "https://clips.example.com")!, ca: nil, email: "ana@example.com", joinedCA: nil, joinedEmail: "ana@example.com"))
        XCTAssertFalse(cloud.changesCertificate(url: CloudAPI.url, ca: nil, joinedCA: nil))
    }
}

/// What the server's answers mean to the app (docs/protocol.md).
final class AnswerTests: XCTestCase {
    func failure(_ work: () async throws -> Void) async -> AppError? {
        do {
            try await work()
            return nil
        } catch {
            return error as? AppError
        }
    }

    func testStatuses() async throws {
        let server = MockServer { r in
            switch r.path {
            case "/device": return (401, #"{"error":"unknown token"}"#)
            case "/device/report": return (403, #"{"error":"this account is suspended: write to help@example.com","suspended":true}"#)
            case "/clip": return (413, #"{"error":"the clip is too large (max 16384 bytes)","limit":16384}"#)
            case "/device/account": return (403, #"{"error":"wrong password"}"#)
            default: return (404, #"{"error":"not found"}"#)
            }
        }
        let client = Client(server: server.url, token: "t", key: Data(count: 32), app: "ios/test", session: server.session)
        let unlock = try XCTUnwrap(PhoneUnlock.parse("ccopy://unlock#AAAAAAAAAAAAAAAAAAAAAA.BFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q"))
        let revoked = await failure { _ = try await client.device() }
        XCTAssertEqual(revoked, .revoked)
        let suspended = await failure { try await client.report("offline", system: "iOS 26.1") }
        XCTAssertEqual(suspended, .suspended("This account is suspended: write to help@example.com."))
        let tooLarge = await failure { try await client.send("hi") }
        XCTAssertEqual(tooLarge, .message("This clip is too long for your server, which takes clips of up to about 2,500 words."))
        let wrong = await failure { try await client.deleteAccount(.signature(challenge: "c", signature: Data([1]))) }
        XCTAssertEqual(wrong, .message("That isn’t your password."))
        let old = await failure { try await client.rememberPasskey(credentialId: "c", browser: "b", wrapped: Data()) }
        XCTAssertEqual(old, .message("The server doesn't know this request. Update this app and the server."))
        // An unlock code the server doesn't know expired, or is another account's.
        let gone = await failure { _ = try await client.unlockRequest(unlock) }
        XCTAssertEqual(gone, .message("This code has expired, or it's for another account. Show a new one in the browser."))
        let refused = await failure { try await client.refuse(unlock) }
        XCTAssertEqual(refused, PhoneUnlock.expired)
    }

    /// What's too long is said in words, from the plan's (or server's) size.
    func testTooLongInWords() {
        XCTAssertEqual(Client.tooLarge(16 << 10, cloud: true), .message("This clip is too long for your plan, which takes clips of up to about 2,500 words."))
        XCTAssertEqual(Client.tooLarge(1 << 20, cloud: false), .message("This clip is too long for your server, which takes clips of up to about 150,000 words."))
    }

    /// The plan's size is checked before anything is sealed or sent; over the
    /// size last heard, the app asks whether the plan has grown since.
    func testAClipOverThePlansSizeIsntSent() async throws {
        var plan = 16
        let server = MockServer { r in
            r.path == "/device" ? (200, #"{"id":"d1","name":"iPhone","limits":{"clipBytes":\#(plan)}}"#) : (204, "")
        }
        let client = Client(server: server.url, token: "t", key: Data(count: 32), app: "ios/test", session: server.session)
        let nine = String(repeating: "é", count: 9) // 18 bytes
        let refused = await failure { try await client.send(nine, limit: 16) }
        XCTAssertEqual(refused, Client.tooLarge(16, cloud: false))
        XCTAssertEqual(server.requests.map(\.path), ["/device"], "nothing sent")
        try await client.send(String(repeating: "é", count: 8), limit: 16)
        try await client.send(nine)
        // Premium since: it goes.
        plan = 1 << 20
        try await client.send(nine, limit: 16)
        XCTAssertEqual(server.requests.map(\.path), ["/device", "/clip", "/clip", "/device", "/clip"])
    }

    /// No more than the app takes, whatever a server sends.
    func testAnswersHaveALimit() async throws {
        let server = MockServer { _ in (200, String(repeating: "x", count: 100)) }
        let request = URLRequest(url: server.url.appendingPathComponent("clip"))
        let (data, _) = try await Client.fetch(request, with: server.session, limit: 100)
        XCTAssertEqual(data.count, 100)
        let tooLong = await failure { _ = try await Client.fetch(request, with: server.session, limit: 99) }
        XCTAssertEqual(tooLong, .message("The server's answer wasn't what this app expects."))
    }
}

/// A round trip against a real server when CCOPY_IT_SETUP_CODE (a fresh code for
/// a new device) is set.
final class LiveServerTests: XCTestCase {
    func testRoundTrip() async throws {
        guard let code = SetupCode.parse(ProcessInfo.processInfo.environment["CCOPY_IT_SETUP_CODE"]) else {
            throw XCTSkip("set CCOPY_IT_SETUP_CODE to a fresh setup code to test against a server")
        }
        let setup = Client(server: code.url, token: code.token, app: "ios/test")
        let claimKey = CloudKeys.newContentKey()
        let claimed = try await setup.claim(key: claimKey)
        XCTAssertEqual(claimed.device.name, code.name)
        XCTAssertNotEqual(claimed.token, code.token)
        let key = try CloudKeys.setupKey(secret: code.secret, wrapped: claimed.wrappedKey)
        let client = Client(server: code.url, token: claimed.token, key: key, app: "ios/test", name: "Test iPhone")
        let me = try await client.device()
        XCTAssertEqual(me.name, code.name)
        XCTAssertTrue(["local", "web"].contains(me.via ?? ""), "via: \(me.via ?? "none")")
        do {
            _ = try await setup.claim(key: claimKey)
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
