import Foundation
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// End-to-end encryption of clips (docs/protocol.md): AES-256-GCM with the
/// content key from the setup code, a fresh 12-byte IV per clip and
/// "ccopy v1 clip" as additional data. The server only ever sees the result.
public enum E2E {
    static let aad = Data("ccopy v1 clip".utf8)
    static let tagBytes = 16
    public static let keyBytes = 32

    /// A clip as sent to the server; `chars` is only for the device list.
    public struct Sealed: Equatable, Sendable {
        public let iv: String
        public let data: String
        public let chars: Int
    }

    public static func seal(_ text: String, key: Data) throws -> Sealed {
        let nonce = AES.GCM.Nonce()
        let box = try AES.GCM.seal(Data(text.utf8), using: SymmetricKey(data: key), nonce: nonce, authenticating: aad)
        let iv = nonce.withUnsafeBytes { Data($0) }
        return Sealed(iv: Base64URL.encode(iv), data: Base64URL.encode(box.ciphertext + box.tag), chars: chars(text))
    }

    /// Decrypts a clip; `AppError.decrypt` if it wasn't sealed with `key`.
    public static func open(iv: String, data: String, key: Data) throws -> String {
        guard let ivBytes = Base64URL.decode(iv), let sealed = Base64URL.decode(data), ivBytes.count == 12, sealed.count >= tagBytes else {
            throw AppError.decrypt
        }
        do {
            let box = try AES.GCM.SealedBox(
                nonce: AES.GCM.Nonce(data: ivBytes),
                ciphertext: sealed.prefix(sealed.count - tagBytes),
                tag: sealed.suffix(tagBytes)
            )
            let plain = try AES.GCM.open(box, using: SymmetricKey(data: key), authenticating: aad)
            guard let text = String(data: plain, encoding: .utf8) else { throw AppError.decrypt }
            return text
        } catch {
            throw AppError.decrypt
        }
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
