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
            // The server takes names of up to 40 characters.
            XCTAssertLessThanOrEqual(name.count, 40, name)
            XCTAssertEqual(name.trimmingCharacters(in: .whitespaces), name)
            XCTAssertFalse(name.contains("generation") || name.contains("-inch"), name)
        }
    }
}
