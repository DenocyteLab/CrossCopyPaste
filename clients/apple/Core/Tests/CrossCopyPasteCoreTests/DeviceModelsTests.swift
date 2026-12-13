import XCTest
@testable import CrossCopyPasteCore

/// A new iPhone or iPad is named by its model (DeviceModels): the list's codes
/// and names are well-formed, and short enough for a device's name.
final class DeviceModelsTests: XCTestCase {
    func testNames() {
        XCTAssertEqual(DeviceModels.name("iPhone18,2"), "iPhone 17 Pro Max")
        XCTAssertEqual(DeviceModels.name("iPhone18,4"), "iPhone Air")
        XCTAssertEqual(DeviceModels.name("iPhone11,8"), "iPhone XR")
        XCTAssertEqual(DeviceModels.name("iPad17,3"), #"iPad Pro 13" (M5)"#)
        // Without the generation, and inches as ".
        XCTAssertEqual(DeviceModels.name("iPhone14,6"), "iPhone SE")
        XCTAssertEqual(DeviceModels.name("iPad14,5"), #"iPad Pro 12.9""#)
        XCTAssertNil(DeviceModels.name("iPhone99,1"))
        XCTAssertNil(DeviceModels.name(""))
    }

    func testTheList() {
        XCTAssertGreaterThan(DeviceModels.names.count, 100)
        for (code, name) in DeviceModels.names {
            let kind = code.hasPrefix("iPhone") ? "iPhone" : "iPad"
            XCTAssertNotNil(code.range(of: #"^(iPhone|iPad)\d+,\d+$"#, options: .regularExpression), code)
            XCTAssertTrue(name.hasPrefix(kind), "\(code): \(name)")
            // Short enough not to be cut (DeviceName).
            XCTAssertLessThanOrEqual(name.unicodeScalars.count, DeviceName.maxLength, name)
            XCTAssertEqual(name.trimmingCharacters(in: .whitespaces), name)
            XCTAssertFalse(name.contains("generation") || name.contains("-inch"), name)
        }
    }
}

/// Device names longer than 24 characters are cut, never split inside a
/// character's code points beyond the limit, and without a space at the end.
final class DeviceNameTests: XCTestCase {
    func testCut() {
        XCTAssertEqual(DeviceName.cut("Pixel 9"), "Pixel 9")
        XCTAssertEqual(DeviceName.cut(String(repeating: "x", count: 24)), String(repeating: "x", count: 24))
        XCTAssertEqual(DeviceName.cut("build-runner-eu-central-1-production-04"), "build-runner-eu-central-")
        XCTAssertEqual(DeviceName.cut(String(repeating: "x", count: 23) + " tail"), String(repeating: "x", count: 23))
        XCTAssertEqual(DeviceName.cut(String(repeating: "é", count: 30)).unicodeScalars.count, 24)
    }
}
