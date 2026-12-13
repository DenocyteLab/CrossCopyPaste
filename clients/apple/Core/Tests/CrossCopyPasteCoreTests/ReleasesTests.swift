import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif
import XCTest
@testable import CrossCopyPasteCore

/// The update notices' checks (docs/protocol.md, Update notices): which
/// version is newer, and a release's file only when its checksums are signed
/// for that version.
final class ReleasesTests: XCTestCase {
    func testNewer() {
        XCTAssertTrue(Releases.isNewer("0.5.9", than: "0.5.8"))
        XCTAssertTrue(Releases.isNewer("0.10.0", than: "0.9.9"))
        XCTAssertTrue(Releases.isNewer("1.0.0", than: "0.99.99"))
        XCTAssertFalse(Releases.isNewer("0.5.8", than: "0.5.8"))
        XCTAssertFalse(Releases.isNewer("0.5.7", than: "0.5.8"))
        for odd in ["", "0.6", "0.6.0.1", "0.6.x", "v0.6.0", "0.6.-1", "+1.0.0", "0..6"] {
            XCTAssertFalse(Releases.isNewer(odd, than: "0.5.8"), odd)
            XCTAssertFalse(Releases.isNewer("0.5.8", than: odd), odd)
        }
    }

    private let sums = Data("""
    \(String(repeating: "a", count: 64))  CrossCopyPaste-v0.5.9.dmg
    \(String(repeating: "b", count: 64)) *CrossCopyPaste-Setup-v0.5.9.exe
    short  ccopy-linux-amd64

    """.utf8)

    private func sign(_ version: String, _ sums: Data, with key: Curve25519.Signing.PrivateKey) throws -> Data {
        var message = Data("Cross Copy Paste release v\(version)\n".utf8)
        message.append(sums)
        return Data((try key.signature(for: message).base64EncodedString() + "\n").utf8)
    }

    func testChecksumOnlyWhenSigned() throws {
        let key = Curve25519.Signing.PrivateKey()
        let other = Curve25519.Signing.PrivateKey()
        let keys = [other.publicKey.rawRepresentation.base64EncodedString(), key.publicKey.rawRepresentation.base64EncodedString()]
        let signature = try sign("0.5.9", sums, with: key)

        XCTAssertEqual(Releases.checksum(of: "CrossCopyPaste-v0.5.9.dmg", version: "0.5.9", sums: sums, signature: signature, keys: keys),
                       String(repeating: "a", count: 64))
        XCTAssertEqual(Releases.checksum(of: "CrossCopyPaste-Setup-v0.5.9.exe", version: "0.5.9", sums: sums, signature: signature, keys: keys),
                       String(repeating: "b", count: 64))
        // Not listed, or not a whole checksum.
        XCTAssertNil(Releases.checksum(of: "CrossCopyPaste-v0.5.9.apk", version: "0.5.9", sums: sums, signature: signature, keys: keys))
        XCTAssertNil(Releases.checksum(of: "ccopy-linux-amd64", version: "0.5.9", sums: sums, signature: signature, keys: keys))
        // Signed for another version, by another key, or changed since.
        XCTAssertNil(Releases.checksum(of: "CrossCopyPaste-v0.5.9.dmg", version: "0.5.8", sums: sums, signature: signature, keys: keys))
        XCTAssertNil(Releases.checksum(of: "CrossCopyPaste-v0.5.9.dmg", version: "0.5.9", sums: sums, signature: signature,
                                       keys: [other.publicKey.rawRepresentation.base64EncodedString()]))
        var changed = sums
        changed[0] = UInt8(ascii: "c")
        XCTAssertNil(Releases.checksum(of: "CrossCopyPaste-v0.5.9.dmg", version: "0.5.9", sums: changed, signature: signature, keys: keys))
        XCTAssertNil(Releases.checksum(of: "CrossCopyPaste-v0.5.9.dmg", version: "0.5.9", sums: sums, signature: Data("not base64".utf8), keys: keys))
        // The real keys are well-formed.
        for key in Releases.keys {
            XCTAssertNotNil(try? Curve25519.Signing.PublicKey(rawRepresentation: Data(base64Encoded: key) ?? Data()), key)
        }
    }

    func testFileChecksum() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try Data("abc".utf8).write(to: file)
        defer { try? FileManager.default.removeItem(at: file) }
        XCTAssertEqual(try Releases.sha256(of: file), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")
    }

    func testNewestAppsFromTheStatus() async {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StatusServer.self]
        let client = Client(server: URL(string: "https://clips.example.com")!, token: "t", app: "macos/0.5.8",
                            session: URLSession(configuration: config))
        let apps = await client.newestApps()
        XCTAssertEqual(apps?["macos"], "0.5.9")
        XCTAssertNil(apps?["ios"])
        XCTAssertNil(StatusServer.authorization, "the status was asked with the device's token")
        // No answer: nil, not "nothing newer".
        let away = Client(server: URL(string: "https://away.example.com")!, token: "t", app: "macos/0.5.8",
                          session: URLSession(configuration: config))
        let none = await away.newestApps()
        XCTAssertNil(none)
    }
}

/// Answers GET /api/status with the apps' newest versions.
final class StatusServer: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    /// The Authorization header the status was asked with, if any.
    nonisolated(unsafe) static var authorization: String?

    override func startLoading() {
        if request.url?.host == "away.example.com" {
            client?.urlProtocol(self, didFailWithError: URLError(.cannotConnectToHost))
            return
        }
        Self.authorization = request.value(forHTTPHeaderField: "Authorization")
        let ok = request.url?.path == "/api/status"
        let response = HTTPURLResponse(url: request.url!, statusCode: ok ? 200 : 404, httpVersion: "HTTP/1.1",
                                       headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(#"{"mode": "self-hosted", "version": "0.5.9", "apps": {"macos": "0.5.9", "windows": "0.5.9"}}"#.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
