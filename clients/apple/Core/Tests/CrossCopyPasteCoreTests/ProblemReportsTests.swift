@testable import CrossCopyPasteCore
import Foundation
import XCTest

final class ProblemReportsTests: XCTestCase {
    private func fresh() -> ProblemReports {
        let name = "reports-test-\(UUID().uuidString)"
        return ProblemReports(defaults: UserDefaults(suiteName: name)!)
    }

    func testAtMostOneOfEachKindEveryTenMinutes() {
        let r = fresh()
        let now = Date()
        XCTAssertTrue(r.due(.decryptFailed, now: now))
        XCTAssertFalse(r.due(.decryptFailed, now: now.addingTimeInterval(60)))
        XCTAssertTrue(r.due(.clipboardFailed, now: now.addingTimeInterval(60)), "another kind")
        XCTAssertTrue(r.due(.decryptFailed, now: now.addingTimeInterval(601)))
    }

    func testNothingWhenTheAccountTurnedThemOff() {
        let r = fresh()
        r.allowed(false)
        XCTAssertFalse(r.due(.decryptFailed))
        r.allowed(true)
        XCTAssertTrue(r.due(.decryptFailed))
    }

    func testOfflineIsReportedOnceItsBack() {
        let r = fresh()
        XCTAssertFalse(r.reached(true), "never away")
        XCTAssertFalse(r.reached(false))
        XCTAssertFalse(r.reached(false))
        XCTAssertTrue(r.reached(true), "back: report it")
        XCTAssertFalse(r.reached(true), "only once")
    }

    func testTheSystemIsNamed() {
        XCTAssertFalse(ProblemReports.system.isEmpty)
    }
}
