import ActivityKit
import AppIntents
import Foundation

struct Writing: ActivityAttributes {
    struct ContentState: Codable, Hashable { let count: Int }
    let start: Date
}

struct CaptureIntent: AppIntent {
    static var title: LocalizedStringResource = "记一条树洞"
    static var openAppWhenRun: Bool = true
    @MainActor func perform() async throws -> some IntentResult {
        UserDefaults.standard.set(true, forKey: "captureRequested")
        return .result()
    }
}
