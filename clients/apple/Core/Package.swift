// swift-tools-version: 6.0
// The protocol code the app and its extensions share: encryption, setup codes,
// Cross Copy Paste Cloud's keys and the server client. `swift test` runs its tests on a Mac, or on Linux,
// where swift-crypto stands in for CryptoKit (so only Linux fetches it).
import PackageDescription

#if os(Linux)
let dependencies: [Package.Dependency] = [.package(url: "https://github.com/apple/swift-crypto.git", from: "5.2.0")]
let crypto: [Target.Dependency] = [.product(name: "Crypto", package: "swift-crypto")]
#else
let dependencies: [Package.Dependency] = []
let crypto: [Target.Dependency] = []
#endif

let package = Package(
    name: "CrossCopyPasteCore",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [.library(name: "CrossCopyPasteCore", targets: ["CrossCopyPasteCore"])],
    dependencies: dependencies,
    targets: [
        // Argon2id for the Cloud's password, in C so Debug builds stay quick.
        .target(name: "CArgon2"),
        .target(name: "CrossCopyPasteCore", dependencies: crypto + ["CArgon2"]),
        .testTarget(name: "CrossCopyPasteCoreTests", dependencies: ["CrossCopyPasteCore"]),
    ],
    swiftLanguageModes: [.v5]
)
