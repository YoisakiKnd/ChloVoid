import BackgroundTasks
import SwiftUI
import UIKit

@main
struct ChloVoidApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @Environment(\.scenePhase) private var scenePhase
    @State private var vault = VaultModel()

    var body: some Scene {
        WindowGroup {
            VaultTabs(vault: vault)
                .task { await vault.start() }
                .task(id: scenePhase) {
                    guard scenePhase == .active else { return }
                    while !Task.isCancelled {
                        try? await Task.sleep(for: .seconds(45))
                        if !Task.isCancelled { await vault.sync() }
                    }
                }
                .onChange(of: scenePhase) { _, phase in
                    if phase == .active {
                        Task {
                            await vault.reload()
                            await vault.sync()
                        }
                    } else if phase == .background {
                        AppDelegate.scheduleRefresh()
                    }
                }
        }
    }
}

@MainActor
final class AppDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        BGTaskScheduler.shared.register(
            forTaskWithIdentifier: ConnectionSettings.backgroundID, using: .main
        ) { task in
            guard let refresh = task as? BGAppRefreshTask else {
                task.setTaskCompleted(success: false)
                return
            }
            MainActor.assumeIsolated { Self.runRefresh(refresh) }
        }
        return true
    }

    static func scheduleRefresh() {
        let request = BGAppRefreshTaskRequest(identifier: ConnectionSettings.backgroundID)
        request.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        do {
            try BGTaskScheduler.shared.submit(request)
        } catch {
            // The task is opportunistic. Foreground and network recovery also trigger sync.
        }
    }

    private static func runRefresh(_ task: BGAppRefreshTask) {
        scheduleRefresh()
        let completion = RefreshCompletion(task: task)
        let runner = Task {
            let success = await Task.detached(priority: .background) {
                do {
                    guard let configuration = try ConnectionSettings.load() else { return true }
                    let core = try configuration.openCore()
                    _ = try core.syncNow()
                    return true
                } catch { return false }
            }.value
            completion.finish(success)
        }
        task.expirationHandler = {
            Task { @MainActor in
                runner.cancel()
                completion.finish(false)
            }
        }
    }
}

@MainActor
private final class RefreshCompletion {
    private var task: BGAppRefreshTask?

    init(task: BGAppRefreshTask) { self.task = task }

    func finish(_ success: Bool) {
        let finished = task
        task = nil
        finished?.setTaskCompleted(success: success)
    }
}
