import Foundation
#if canImport(CryptoKit)
import CryptoKit
#else
import Crypto
#endif

/// The project's releases, for the update notices (docs/protocol.md, Update
/// notices): which version is newer, where a release's files are, and whether
/// a downloaded file is the release's, checked as `ccopy update` checks it
/// (clients/cli/update.go).
public enum Releases {
    /// Where every release's files are. The server names only a version: the
    /// files always come from here.
    public static let base = URL(string: "https://github.com/DenocyteLab/CrossCopyPaste/releases/download")!

    /// The keys releases are signed with (raw Ed25519 public keys, in base64),
    /// whose private halves are kept offline: the second stands in if the
    /// first is ever lost. The same as ccopy's.
    static let keys = [
        "/SOaQDVUDh3VcKMhmATF6w+JFToIblsy0Mca8txfMuk=",
        "AiZKsSnNsrkdINer2PndokDZVP//n1b3+o/qQ5IBqMU=",
    ]

    /// A release file's address.
    public static func url(_ version: String, _ file: String) -> URL {
        base.appendingPathComponent("v\(version)").appendingPathComponent(file)
    }

    /// Whether `version` comes after `current`, both like 0.5.9. Anything
    /// else is never newer.
    public static func isNewer(_ version: String, than current: String) -> Bool {
        guard let a = parts(version), let b = parts(current) else { return false }
        return b.lexicographicallyPrecedes(a)
    }

    private static func parts(_ version: String) -> [Int]? {
        let parts = version.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 3 else { return nil }
        let numbers = parts.compactMap { part in
            !part.isEmpty && part.allSatisfy { $0.isASCII && $0.isNumber } ? Int(part) : nil
        }
        return numbers.count == 3 ? numbers : nil
    }

    /// The SHA-256 (lowercase hex) that the release's SHA256SUMS.txt gives
    /// `file`, when `sums` is signed for `version` by a release key.
    /// `signature` is SHA256SUMS.txt.sig as downloaded. Nil when it isn't
    /// signed, or doesn't list the file.
    public static func checksum(of file: String, version: String, sums: Data, signature: Data) -> String? {
        checksum(of: file, version: version, sums: sums, signature: signature, keys: keys)
    }

    static func checksum(of file: String, version: String, sums: Data, signature: Data, keys: [String]) -> String? {
        guard signed(version: version, sums: sums, signature: signature, keys: keys),
              let text = String(data: sums, encoding: .utf8) else { return nil }
        for line in text.split(whereSeparator: \.isNewline) {
            let fields = line.split(whereSeparator: { $0 == " " || $0 == "\t" })
            guard fields.count == 2, fields[0].count == 64, fields[0].allSatisfy(\.isHexDigit) else { continue }
            var name = fields[1]
            if name.hasPrefix("*") { name = name.dropFirst() }
            if name == file { return fields[0].lowercased() }
        }
        return nil
    }

    /// The signature is of "Cross Copy Paste release v0.5.9", a newline, then
    /// SHA256SUMS.txt: a release's checksums aren't good for another version.
    static func signed(version: String, sums: Data, signature: Data, keys: [String]) -> Bool {
        guard let text = String(data: signature, encoding: .utf8),
              let raw = Data(base64Encoded: text.trimmingCharacters(in: .whitespacesAndNewlines)) else { return false }
        var message = Data("Cross Copy Paste release v\(version)\n".utf8)
        message.append(sums)
        for key in keys {
            guard let bytes = Data(base64Encoded: key),
                  let publicKey = try? Curve25519.Signing.PublicKey(rawRepresentation: bytes) else { continue }
            if publicKey.isValidSignature(raw, for: message) { return true }
        }
        return false
    }

    /// A file's SHA-256, in lowercase hex.
    public static func sha256(of file: URL) throws -> String {
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }
        var hasher = SHA256()
        while let chunk = try handle.read(upToCount: 1 << 20), !chunk.isEmpty {
            hasher.update(data: chunk)
        }
        return hasher.finalize().map { String(format: "%02x", $0) }.joined()
    }
}
