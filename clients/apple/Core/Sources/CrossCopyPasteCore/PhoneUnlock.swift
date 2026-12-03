import Foundation
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// A browser asking this device to unlock it (docs/protocol.md, Unlocking a
/// browser with a phone): the request, and the browser's public key, from the
/// QR code.
public struct PhoneUnlock: Equatable, Sendable, Identifiable {
    public let id: String
    let browserPublic: Data

    /// From `ccopy://unlock#<id>.<public key>`; nil if it isn't one.
    public static func parse(_ text: String?) -> PhoneUnlock? {
        let prefix = "ccopy://unlock#"
        guard let text, text.hasPrefix(prefix) else { return nil }
        let parts = text.dropFirst(prefix.count).split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 2,
              Base64URL.decode(String(parts[0]))?.count == 16,
              let key = Base64URL.decode(String(parts[1])), key.count == 65, key.first == 4
        else { return nil }
        return PhoneUnlock(id: String(parts[0]), browserPublic: key)
    }

    /// A number for the person to compare on both screens, "482 913": made from
    /// the browser's public key, so a link to another key shows another number.
    public var number: String {
        let sum = SHA256.hash(data: Data("ccopy v2 unlock code".utf8) + browserPublic)
        let n = sum.prefix(4).reduce(UInt32(0)) { $0 << 8 | UInt32($1) } % 1_000_000
        let digits = String(repeating: "0", count: 6 - String(n).count) + String(n)
        return "\(digits.prefix(3)) \(digits.suffix(3))"
    }

    /// What to send: a public key of this device's, and the content key that
    /// only that browser can open.
    func answer(contentKey: Data) throws -> (publicKey: Data, wrappedKey: Data) {
        let mine = P256.KeyAgreement.PrivateKey()
        let publicKey = mine.publicKey.x963Representation
        do {
            let key = try Self.wrapKey(mine, theirs: browserPublic, browser: browserPublic, phone: publicKey)
            return (publicKey, try CloudKeys.wrap(contentKey, with: key))
        } catch {
            throw AppError.message("That code isn't one this app can use. Show a new one in the browser.")
        }
    }

    /// HKDF of what the key pairs share and of both public keys: what wraps the content key.
    static func wrapKey(_ key: P256.KeyAgreement.PrivateKey, theirs: Data, browser: Data, phone: Data) throws -> Data {
        let shared = try key.sharedSecretFromKeyAgreement(with: P256.KeyAgreement.PublicKey(x963Representation: theirs))
        return CloudKeys.hkdf(shared.withUnsafeBytes { Data($0) } + browser + phone, info: "ccopy v2 unlock")
    }
}
