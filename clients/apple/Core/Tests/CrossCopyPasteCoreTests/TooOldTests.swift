import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import XCTest
@testable import CrossCopyPasteCore

/// A server that finds the app too old answers 426 (docs/protocol.md, Apps
/// too old for the server); the app says to update, and to which version.
final class TooOldTests: XCTestCase {
    private let server = URL(string: "https://clips.example.com")!

    private func session() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [TooOldServer.self]
        return URLSession(configuration: config)
    }

    func testDevicesAreToldToUpdate() async throws {
        let client = Client(server: server, token: "t", app: "ios/0.1.0", session: session())
        do {
            _ = try await client.device()
            XCTFail("a too-old app carried on")
        } catch {
            XCTAssertEqual(error as? AppError, .tooOld(min: "9.9.9"))
        }
        XCTAssertEqual(AppError.tooOld(min: "9.9.9").title, "Update Cross Copy Paste")
        XCTAssertEqual(AppError.tooOld(min: "9.9.9").detail,
                       "This version is too old for the server, which needs 9.9.9 or newer. Update it to keep sending and receiving.")
        XCTAssertEqual(AppError.tooOld(min: nil).detail, "This version is too old for the server. Update it to keep sending and receiving.")
    }

    func testSigningInIsToo() async throws {
        let cloud = CloudAPI(app: "ios/0.1.0", server: server, session: session())
        do {
            _ = try await cloud.startSignUp(email: "a@example.com")
            XCTFail("a too-old app carried on")
        } catch {
            XCTAssertEqual(error as? AppError, .tooOld(min: "9.9.9"))
        }
    }
}

/// Answers everything as a server whose oldest accepted app is 9.9.9.
final class TooOldServer: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let response = HTTPURLResponse(url: request.url!, statusCode: 426, httpVersion: "HTTP/1.1",
                                       headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(#"{"error": "too old", "update": true, "min": "9.9.9"}"#.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
