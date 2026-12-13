import Foundation
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// End-to-end encryption of clips (docs/protocol.md): AES-256-GCM with the
/// content key, a fresh 12-byte IV per clip and "ccopy v2 clip" as additional
/// data. Inside are a line of JSON saying who sent it and when, and the text.
/// The server only ever sees the result.
public enum E2E {
    static let aad = Data("ccopy v2 clip".utf8)
    static let tagBytes = 16
    public static let keyBytes = 32
    /// How much that line may take, with the line break after it.
    private static let maxHeader = 256

    /// What a clip says about itself, encrypted with it, so that the server
    /// can't change it.
    public struct Header: Codable, Equatable, Sendable {
        /// When it was sent, by the sender's clock (ms since 1970).
        public var at: Int64
        public var from: String
        /// Like "windows/0.3.0"; "" for the web UI.
        public var app: String
    }

    /// A clip, decrypted.
    public struct Opened: Equatable, Sendable {
        public let header: Header
        public let text: String
    }

    /// A clip as sent to the server; `chars` is only for the device list.
    public struct Sealed: Equatable, Sendable {
        public let iv: String
        public let data: String
        public let chars: Int
    }

    public static func seal(_ text: String, key: Data, header: Header) throws -> Sealed {
        var header = header
        header.from = cleanName(header.from)
        let nonce = AES.GCM.Nonce()
        let plain = try JSONEncoder().encode(header) + Data("\n\(text)".utf8)
        let box = try AES.GCM.seal(plain, using: SymmetricKey(data: key), nonce: nonce, authenticating: aad)
        let iv = nonce.withUnsafeBytes { Data($0) }
        return Sealed(iv: Base64URL.encode(iv), data: Base64URL.encode(box.ciphertext + box.tag), chars: chars(text))
    }

    /// Decrypts a clip; `AppError.decrypt` if it wasn't sealed with `key`, and
    /// `AppError.unreadable` if it was, but isn't laid out as a clip. One
    /// from further from `now` than `maxAge` is refused: the server may have kept it.
    public static func open(iv: String, data: String, key: Data, now: Date, maxAge: TimeInterval) throws -> Opened {
        guard let ivBytes = Base64URL.decode(iv), let sealed = Base64URL.decode(data), ivBytes.count == 12, sealed.count >= tagBytes else {
            throw AppError.decrypt
        }
        let plain: Data
        do {
            let box = try AES.GCM.SealedBox(
                nonce: AES.GCM.Nonce(data: ivBytes),
                ciphertext: sealed.prefix(sealed.count - tagBytes),
                tag: sealed.suffix(tagBytes)
            )
            plain = Data(try AES.GCM.open(box, using: SymmetricKey(data: key), authenticating: aad))
        } catch {
            throw AppError.decrypt
        }
        guard let end = plain.prefix(maxHeader).firstIndex(of: 0x0A),
              let text = String(data: plain[(end + 1)...], encoding: .utf8),
              var header = try? JSONDecoder().decode(Header.self, from: plain[..<end])
        else { throw AppError.unreadable }
        header.from = cleanName(header.from)
        if header.app.wholeMatch(of: #/[a-z0-9.\/_+\-]{0,32}/#) == nil { header.app = "" }
        let opened = Opened(header: header, text: text)
        guard abs(now.timeIntervalSince1970 * 1000 - Double(opened.header.at)) <= maxAge * 1000 else {
            throw AppError.message("This clip was too old, so it wasn’t used. If you just sent it, check the date and time on both devices.")
        }
        return opened
    }

    /// A name without characters that don't show, cut to DeviceName.maxLength.
    static func cleanName(_ name: String) -> String {
        var shown = String.UnicodeScalarView()
        shown.append(contentsOf: name.unicodeScalars.lazy.filter {
            $0.properties.generalCategory != .control && $0.properties.generalCategory != .format
        })
        return DeviceName.cut(String(shown))
    }

    /// Characters as people count them (Unicode code points), as the other apps do.
    public static func chars(_ text: String) -> Int {
        text.unicodeScalars.count
    }
}

/// Unpadded base64url, as the server and every client write binary values.
public enum Base64URL {
    public static func encode(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// Reads base64url with or without padding; nil if it isn't.
    public static func decode(_ text: String) -> Data? {
        var s = text
        while s.hasSuffix("=") { s.removeLast() }
        let allowed = Set("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_")
        guard s.allSatisfy({ allowed.contains($0) }) else { return nil }
        s = s.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        s += String(repeating: "=", count: (4 - s.count % 4) % 4)
        return Data(base64Encoded: s)
    }
}
