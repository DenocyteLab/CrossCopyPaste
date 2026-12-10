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
        let t0 = Date(timeIntervalSince1970: 1_800_000_000)
        XCTAssertFalse(r.reached(true, now: t0), "never away")
        XCTAssertFalse(r.reached(false, now: t0))
        XCTAssertFalse(r.reached(false, now: t0.addingTimeInterval(31)))
        XCTAssertTrue(r.reached(true, now: t0.addingTimeInterval(35)), "back after an outage: report it")
        XCTAssertFalse(r.reached(true, now: t0.addingTimeInterval(36)), "only once")
    }

    func testABlipIsNotAnOutage() {
        let r = fresh()
        let t0 = Date(timeIntervalSince1970: 1_800_000_000)
        // One failed request, however long before it's back.
        XCTAssertFalse(r.reached(false, now: t0))
        XCTAssertFalse(r.reached(true, now: t0.addingTimeInterval(300)), "one attempt")
        // A new spell starts from scratch: two failed requests are an outage.
        XCTAssertFalse(r.reached(false, now: t0.addingTimeInterval(400)))
        XCTAssertFalse(r.reached(false, now: t0.addingTimeInterval(402)))
        XCTAssertTrue(r.reached(true, now: t0.addingTimeInterval(403)), "two in a row")
    }

    func testTheSystemIsNamed() {
        XCTAssertFalse(ProblemReports.system.isEmpty)
    }
}
