import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

/// A server for one test, at an address of its own (so tests can't hear each
/// other's requests): answers each request as `answer` says, with a status and
/// JSON, and keeps what was asked.
final class MockServer: @unchecked Sendable {
    struct Request {
        let method: String
        let path: String
        let authorization: String?
        let json: [String: Any]
    }

    let url = URL(string: "https://\(UUID().uuidString.lowercased()).example")!
    private let answer: (Request) -> (Int, String)
    private let lock = NSLock()
    private var asked: [Request] = []

    init(_ answer: @escaping (Request) -> (Int, String)) {
        self.answer = answer
        MockProtocol.add(self)
    }

    /// What was asked, in order.
    var requests: [Request] {
        lock.lock()
        defer { lock.unlock() }
        return asked
    }

    /// A session whose requests all go to the test's servers.
    var session: URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockProtocol.self]
        return URLSession(configuration: config)
    }

    fileprivate func handle(_ request: Request) -> (Int, String) {
        lock.lock()
        asked.append(request)
        lock.unlock()
        return answer(request)
    }
}

/// Hands each request to the MockServer at its host.
final class MockProtocol: URLProtocol {
    private static let lock = NSLock()
    private static var servers: [String: MockServer] = [:]

    static func add(_ server: MockServer) {
        lock.lock()
        defer { lock.unlock() }
        servers[server.url.host ?? ""] = server
    }

    private static func server(_ host: String) -> MockServer? {
        lock.lock()
        defer { lock.unlock() }
        return servers[host]
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else { return }
        // URLSession may hand the body over as a stream instead.
        let body = request.httpBody ?? request.httpBodyStream.map(Self.read) ?? Data()
        let asked = MockServer.Request(method: request.httpMethod ?? "GET", path: url.path,
                                       authorization: request.value(forHTTPHeaderField: "Authorization"),
                                       json: (try? JSONSerialization.jsonObject(with: body)) as? [String: Any] ?? [:])
        let (status, json) = Self.server(url.host ?? "")?.handle(asked) ?? (404, #"{"error":"no such server"}"#)
        let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(json.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}

    private static func read(_ stream: InputStream) -> Data {
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 4096)
        stream.open()
        defer { stream.close() }
        while stream.hasBytesAvailable {
            let n = stream.read(&buffer, maxLength: buffer.count)
            if n <= 0 { break }
            data.append(buffer, count: n)
        }
        return data
    }
}
