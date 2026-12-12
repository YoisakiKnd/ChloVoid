import AVFoundation
import ActivityKit
import AppIntents
import ChloVoidCore
import CoreSpotlight
import CryptoKit
import LocalAuthentication
import PhotosUI
import Speech
import SwiftUI

struct Shortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: CaptureIntent(), phrases: ["在 \(.applicationName) 记一条"], shortTitle: "记一条树洞", systemImageName: "square.and.pencil")
    }
}

struct Draft: Codable {
    let name: String
    let base: String
    let body: String

    static func url(_ address: String, _ key: String) -> URL {
        let hash = SHA256.hash(data: Data((address + "|" + key).utf8))
            .map { String(format: "%02x", $0) }.joined()
        return URL.applicationSupportDirectory.appending(path: hash)
    }

    static func load(_ url: URL) -> Draft? {
        try? JSONDecoder().decode(Draft.self, from: Data(contentsOf: url))
    }

    func store(_ url: URL) throws {
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try JSONEncoder().encode(self).write(to: url, options: [.atomic, .completeFileProtection])
    }
}

struct LockGate: View {
    let vault: VaultModel
    @AppStorage("locked") var enabled = false
    @AppStorage("theme") var theme = "自动"
    @Environment(\.scenePhase) var phase
    @State private var unlocked = false
    @State private var target: String?
    var body: some View {
        Group {
            if enabled && !unlocked {
                Button("解锁 ChloVoid", systemImage: "lock") { Task { await authenticate() } }
                    .task { await authenticate() }
            } else {
                VaultTabs(vault: vault)
                    .id(vault.configuration?.address)
                    .sheet(isPresented: Binding(get: { target != nil }, set: { if !$0 { target = nil } })) {
                        if let target { NavigationStack { NoteEditor(vault: vault, path: target) } }
                    }
            }
        }
        .preferredColorScheme(theme == "自动" ? nil : theme == "深色" ? .dark : .light)
        .privacySensitive()
        .onChange(of: phase) { _, p in if p == .background { unlocked = false } }
        .onOpenURL { url in
            if url.scheme == "chlovoid" && url.host == "capture" { UserDefaults.standard.set(true, forKey: "captureRequested") }
        }
        .onContinueUserActivity(CSSearchableItemActionType) { activity in
            target = activity.userInfo?[CSSearchableItemActivityIdentifier] as? String
        }
    }

    func authenticate() async {
        unlocked = (try? await LAContext().evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "打开 ChloVoid")) == true
    }
}

// Private entries never enter the Markdown vault, draft store, sync or Spotlight.
struct PrivateSpace: View {
    @Environment(\.scenePhase) var phase
    @State private var key: SymmetricKey?
    @State private var entries: [String] = []
    @State private var input = ""
    @State private var failure = ""
    private var file: URL { URL.applicationSupportDirectory.appending(path: "private.sealed") }

    var body: some View {
        List {
            if key == nil {
                Button("验证身份", systemImage: "lock") { Task { await unlock() } }
            } else {
                Section("仅保存在此设备，删除应用可能丢失") {
                    TextField("私密树洞", text: $input, axis: .vertical)
                    Button("加密保存") {
                        guard let key else { return }
                        let next = [Date().formatted() + "\n" + input] + entries
                        do {
                            let box = try AES.GCM.seal(JSONEncoder().encode(next), using: key)
                            guard let data = box.combined else { throw CocoaError(.fileWriteUnknown) }
                            try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
                            try data.write(to: file, options: [.atomic, .completeFileProtection])
                            entries = next
                            input = ""
                        } catch { failure = error.localizedDescription }
                    }.disabled(input.isEmpty)
                }
                ForEach(entries.indices, id: \.self) { Text(entries[$0]) }
            }
            if !failure.isEmpty { Text(failure) }
        }
        .navigationTitle("私密空间")
        .onChange(of: phase) { _, p in if p == .background { key = nil; entries = []; input = "" } }
    }

    private func unlock() async {
        do {
            let context = LAContext()
            guard try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "打开私密树洞") else { return }
            let query: [String: Any] = [kSecClass as String: kSecClassGenericPassword,
                kSecAttrService as String: "com.chlovoid.private", kSecAttrAccount as String: "key"]
            var result: CFTypeRef?
            var read = query
            read[kSecReturnData as String] = true
            read[kSecUseAuthenticationContext as String] = context
            let status = SecItemCopyMatching(read as CFDictionary, &result)
            let secret: SymmetricKey
            if status == errSecItemNotFound && !FileManager.default.fileExists(atPath: file.path) {
                secret = SymmetricKey(size: .bits256)
                var item = query
                item[kSecValueData as String] = secret.withUnsafeBytes { Data($0) }
                guard let control = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly, .userPresence, nil) else { throw ConfigurationError.keychain(errSecParam) }
                item[kSecAttrAccessControl as String] = control
                let added = SecItemAdd(item as CFDictionary, nil)
                guard added == errSecSuccess else { throw ConfigurationError.keychain(added) }
            } else {
                guard status == errSecSuccess, let data = result as? Data else { throw ConfigurationError.keychain(status) }
                secret = SymmetricKey(data: data)
            }
            if FileManager.default.fileExists(atPath: file.path) {
                let plain = try AES.GCM.open(.init(combined: Data(contentsOf: file)), using: secret)
                entries = try JSONDecoder().decode([String].self, from: plain)
            }
            key = secret
            failure = ""
        } catch { failure = error.localizedDescription }
    }
}

struct Preferences: View {
    let vault: VaultModel
    @AppStorage("locked") var locked = false
    @AppStorage("theme") var theme = "自动"
    @AppStorage("accent") var accent = "薄荷"
    @AppStorage("spotlight") var spotlight = false
    var body: some View {
        Section("个性与隐私") {
            NavigationLink("私密空间") { PrivateSpace() }
            Toggle("应用锁 · Face ID 或密码", isOn: $locked)
            Picker("外观", selection: $theme) {
                ForEach(["自动", "浅色", "深色"], id: \.self) { Text($0) }
            }
            Picker("强调色", selection: $accent) {
                ForEach(["薄荷", "靛蓝", "玫瑰", "橙色"], id: \.self) { Text($0) }
            }
            Toggle("允许 Spotlight 索引普通笔记路径", isOn: $spotlight)
                .disabled(locked)
        }
    }
}

func updateSpotlight(_ notes: [NoteSummary]) async {
    let index = CSSearchableIndex.default()
    try? await index.deleteSearchableItems(withDomainIdentifiers: ["notes"])
    guard UserDefaults.standard.bool(forKey: "spotlight"), !UserDefaults.standard.bool(forKey: "locked"), !Task.isCancelled else { return }
    let items = notes.map { note in
        let fields = CSSearchableItemAttributeSet(contentType: .plainText)
        fields.title = note.path
        return CSSearchableItem(uniqueIdentifier: note.path, domainIdentifier: "notes", attributeSet: fields)
    }
    try? await index.indexSearchableItems(items)
}

struct PhotoButton: View {
    let vault: VaultModel
    @Binding var source: String
    var depth = 1
    @State private var photo: PhotosPickerItem?
    @State private var failure = ""
    var body: some View {
        PhotosPicker(selection: $photo, matching: .images) {
            Label("图片", systemImage: "photo")
        }
        .task(id: photo) {
            guard let photo, let core = vault.core else { return }
            defer { self.photo = nil }
            do {
                guard let data = try await photo.loadTransferable(type: Data.self),
                      let jpg = UIImage(data: data)?.jpegData(compressionQuality: 0.8) else { throw CocoaError(.fileReadCorruptFile) }
                let path = try core.stagePhoto(jpeg: jpg)
                source += "\n![图片](\(String(repeating: "../", count: depth))\(path))\n"
            } catch { failure = error.localizedDescription }
        }
        .alert("图片未添加", isPresented: Binding(get: { !failure.isEmpty }, set: { _ in failure = "" })) {
            Button("好") {}
        } message: { Text(failure) }
    }
}

struct Photos: View {
    let vault: VaultModel
    let bodyText: String
    var body: some View {
        let paths = bodyText.matches(of: #/!\[[^\]]*\]\((?:\.\.\/)+(assets\/[0-9-]+\/[a-f0-9-]+\.[a-z]+)\)/#).map { String($0.1) }
        ForEach(paths, id: \.self) { path in
            CachedImage(core: vault.core, path: path, online: vault.online)
        }
    }
}

private struct CachedImage: View {
    let core: Core?
    let path: String
    let online: Bool
    @State private var image: UIImage?
    var body: some View {
        Group {
            if let image { Image(uiImage: image).resizable().scaledToFit().clipShape(.rect(cornerRadius: 12)) }
            else { ProgressView() }
        }.task(id: online) {
            if let core, let data = try? await Task.detached(operation: { try core.readPhoto(path: path) }).value {
                image = UIImage(data: data)
            }
        }
    }
}

struct Dictate: View {
    @Binding var text: String
    @State private var engine = AVAudioEngine()
    @State private var recognition: SFSpeechRecognitionTask?
    @State private var failure = ""
    var body: some View {
        Label(recognition == nil ? "按住说话" : "松开结束", systemImage: "mic")
            .foregroundStyle(.tint)
            .gesture(DragGesture(minimumDistance: 0).onChanged { _ in
                if recognition == nil { start() }
            }.onEnded { _ in stop() })
            .onDisappear { stop() }
            .alert(failure, isPresented: Binding(get: { !failure.isEmpty }, set: { _ in failure = "" })) { Button("好") {} }
    }

    private func start() {
        guard SFSpeechRecognizer.authorizationStatus() == .authorized else {
            SFSpeechRecognizer.requestAuthorization { status in
                DispatchQueue.main.async { failure = status == .authorized ? "请再次按住说话" : "请在设置中允许语音识别" }
            }
            return
        }
        guard AVAudioApplication.shared.recordPermission == .granted else {
            AVAudioApplication.requestRecordPermission { allowed in
                DispatchQueue.main.async { failure = allowed ? "请再次按住说话" : "请在设置中允许麦克风" }
            }
            return
        }
        guard let recognizer = SFSpeechRecognizer(locale: Locale(identifier: "zh-CN")), recognizer.supportsOnDeviceRecognition else {
            failure = "设备不支持本地中文识别"
            return
        }
        do {
            try AVAudioSession.sharedInstance().setCategory(.record, mode: .measurement)
            try AVAudioSession.sharedInstance().setActive(true)
            let request = SFSpeechAudioBufferRecognitionRequest()
            request.requiresOnDeviceRecognition = true
            let node = engine.inputNode
            let format = node.outputFormat(forBus: 0)
            guard format.sampleRate > 0, format.channelCount > 0 else { throw CocoaError(.featureUnsupported) }
            node.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in request.append(buffer) }
            let prefix = text
            recognition = recognizer.recognitionTask(with: request) { result, error in
                DispatchQueue.main.async {
                    if let result { text = prefix + result.bestTranscription.formattedString }
                    if error != nil || result?.isFinal == true { stop() }
                }
            }
            try engine.start()
        } catch { stop(); failure = error.localizedDescription }
    }

    private func stop() {
        guard let task = recognition else { return }
        recognition = nil
        engine.stop()
        engine.inputNode.removeTap(onBus: 0)
        task.finish()
        try? AVAudioSession.sharedInstance().setActive(false)
    }
}
