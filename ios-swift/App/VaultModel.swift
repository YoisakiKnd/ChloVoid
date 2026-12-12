import ChloVoidCore
import Foundation
import Network
import Observation

@MainActor
@Observable
final class VaultModel {
    private(set) var configuration: ConnectionSettings?
    private(set) var core: Core?
    private(set) var memos: [Memo] = []
    private(set) var notes: [NoteSummary] = []
    private(set) var issues: [SyncIssue] = []
    private(set) var status: SyncStatus?
    private(set) var online = true
    private(set) var serverReachable = true
    private(set) var syncing = false
    var error: String?

    private let memoLimit: UInt32 = 40
    private var memoPages = 1
    private var oldestPage: String?
    private struct Snapshot: Sendable {
        let memos: [Memo]
        let notes: [NoteSummary]
        let issues: [SyncIssue]
        let status: SyncStatus
        let nextCursor: String?
    }
    @ObservationIgnored private var monitor: NWPathMonitor?

    func start() async {
        #if DEBUG && targetEnvironment(simulator)
        if let mode = ProcessInfo.processInfo.environment["CHLOVOID_CI_SYNC"] {
            await SimulatorCheck.run(mode: mode)
            return
        }
        #endif
        guard monitor == nil else { return }
        let monitor = NWPathMonitor()
        self.monitor = monitor
        monitor.pathUpdateHandler = { [weak self] path in
            let reachable = path.status == .satisfied
            Task { @MainActor [weak self] in
                guard let self else { return }
                let recovered = reachable && !self.online
                self.online = reachable
                if recovered { await self.sync() }
            }
        }
        monitor.start(queue: DispatchQueue(label: "com.chlovoid.network"))
        do {
            if let saved = try ConnectionSettings.load() {
                core = try saved.openCore()
                configuration = saved
                await reload()
                await sync()
            }
        } catch { self.error = error.localizedDescription }
    }

    func configure(address: String, token: String) async throws {
        let settings = try ConnectionSettings(address: address, token: token)
        let newCore = try settings.openCore()
        try settings.save()
        configuration = settings
        core = newCore
        syncing = false
        status = nil
        error = nil
        memos = []
        notes = []
        issues = []
        memoPages = 1
        oldestPage = nil
        await reload()
        Task { await sync() }
    }

    func reload() async {
        guard let core else { return }
        let limit = memoLimit
        let pages = memoPages
        do {
            let next = try await Task.detached(priority: .userInitiated) {
                var all: [Memo] = []
                var before: String?
                for _ in 0..<pages {
                    let page = try core.memos(before: before, tag: nil, limit: limit)
                    all.append(contentsOf: page)
                    before = page.count == Int(limit) ? page.last?.id : nil
                    if before == nil { break }
                }
                return try Snapshot(
                    memos: all, notes: core.notes(), issues: core.issues(),
                    status: core.status(), nextCursor: before
                )
            }.value
            guard self.core === core, memoPages == pages else { return }
            memos = next.memos
            oldestPage = next.nextCursor
            notes = next.notes
            issues = next.issues
            status = next.status
        } catch { self.error = error.localizedDescription }
    }

    var canLoadMoreMemos: Bool { oldestPage != nil }

    func loadMoreMemos() async {
        guard oldestPage != nil else { return }
        oldestPage = nil
        memoPages += 1
        await reload()
    }

    func sync() async {
        guard let core, online, !syncing else { return }
        syncing = true
        defer { if self.core === core { syncing = false } }
        do {
            _ = try await Task.detached(priority: .utility) { try core.syncNow() }.value
            guard self.core === core else { return }
            error = nil
            serverReachable = true
        } catch let failure as CoreError {
            guard self.core === core else { return }
            if case .Offline = failure {
                serverReachable = false
            } else {
                self.error = failure.localizedDescription
            }
        } catch {
            guard self.core === core else { return }
            self.error = error.localizedDescription
        }
        await reload()
    }

    func capture(_ body: String) async throws {
        guard let core else { throw ConfigurationError.notConfigured }
        _ = try core.appendMemo(body: body)
        await reload()
        Task { await sync() }
    }

    func save(_ note: Note) async throws -> Note {
        guard let core else { throw ConfigurationError.notConfigured }
        let saved = try core.saveNote(path: note.path, content: note.content, baseSha256: note.sha256)
        await reload()
        Task { await sync() }
        return saved
    }

    func delete(_ note: Note) async throws {
        guard let core else { throw ConfigurationError.notConfigured }
        try core.deleteNote(path: note.path, baseSha256: note.sha256)
        await reload()
        Task { await sync() }
    }

    func dismiss(_ issue: SyncIssue) {
        do {
            try core?.dismissIssue(operationId: issue.operationId)
            Task { await reload() }
        } catch { self.error = error.localizedDescription }
    }
}

#if DEBUG && targetEnvironment(simulator)
// Runs in a fresh simulator container. Never access user settings or the shared vault.
private enum SimulatorCheck {
    static func run(mode: String) async {
        await Task.detached {
            let folder = URL.documentsDirectory
            let marker = folder.appending(path: mode == "offline" ? "offline.result" : "online.result")
            let result: String
            do {
                let core = try Core.open(
                    databasePath: folder.appending(path: "isolated-ci.sqlite").path,
                    serverUrl: "http://127.0.0.1:18437", token: "simulator-fixture"
                )
                let file = "projects/simulator.md"
                if mode == "offline" {
                    let photo = try core.stagePhoto(jpeg: Data([255, 216, 255, 217]))
                    _ = try core.appendMemo(body: "simulator-offline ![image](../\(photo))")
                    _ = try core.saveNote(path: file, content: "durable", baseSha256: "")
                    do {
                        _ = try core.syncNow()
                        throw CocoaError(.fileWriteUnknown)
                    } catch CoreError.Offline { }
                    guard try core.status().pending == 2 else { throw CocoaError(.fileReadCorruptFile) }
                } else {
                    guard try core.status().pending == 2,
                          try core.note(path: file)?.content == "durable",
                          try core.syncNow().pending == 0,
                          try core.syncNow().pending == 0,
                          try core.memos(before: nil, tag: nil, limit: 10).count == 1
                    else { throw CocoaError(.fileReadCorruptFile) }
                }
                result = "passed"
            } catch {
                result = "failed \(error)"
            }
            try? result.write(to: marker, atomically: true, encoding: .utf8)
        }.value
    }
}
#endif
