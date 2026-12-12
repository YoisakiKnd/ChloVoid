import ActivityKit
import ChloVoidCore
import SwiftUI

struct VaultTabs: View {
    @Bindable var vault: VaultModel
    @Environment(\.colorScheme) private var colorScheme
    @State private var settings = false
    @State private var composing = false
    @State private var memoDraft = ""
    @State private var captureError: String?
    @State private var saving = false
    @AppStorage("captureRequested") var requested = false
    @AppStorage("accent") var customAccent = "薄荷"
    @AppStorage("locked") var locked = false
    @AppStorage("spotlight") var spotlight = false
    private var draftURL: URL { Draft.url(vault.configuration?.address ?? "", "memo") }

    var body: some View {
        Group {
            if vault.configuration == nil {
                connectionPrompt
            } else if #available(iOS 26, *) {
                tabs
                    .tabBarMinimizeBehavior(.onScrollDown)
                    .tabViewBottomAccessory { captureAccessory }
            } else {
                tabs
                    .safeAreaInset(edge: .top, spacing: 0) {
                        connectionStatus
                            .padding(.horizontal, 17)
                            .padding(.vertical, 7)
                            .background(.bar)
                    }
                    .overlay(alignment: .bottomTrailing) {
                        Button(action: openComposer) {
                            Image(systemName: "plus").font(.title2.weight(.semibold))
                                .frame(width: 54, height: 54)
                                .background(.tint, in: RoundedRectangle(cornerRadius: 18))
                                .foregroundStyle(.white)
                        }
                        .accessibilityLabel("快捷记录")
                        .padding(.trailing, 19)
                        .padding(.bottom, 65)
                    }
            }
        }
        .tint(accent)
        .task(id: vault.notes.map(\.path) + [String(locked), String(spotlight)]) { await updateSpotlight(vault.notes) }
        .onAppear { memoDraft = Draft.load(draftURL)?.body ?? "" }
        .onChange(of: requested, initial: true) { _, value in
            if value && vault.configuration != nil { requested = false; openComposer() }
        }
        .onChange(of: memoDraft) { _, value in
            guard vault.configuration != nil else { return }
            do { try Draft(name: "", base: "", body: value).store(draftURL) }
            catch { captureError = error.localizedDescription }
        }
        .sheet(isPresented: $settings) { ConnectionForm(vault: vault) }
        .sheet(isPresented: $composing) { composer }
        .alert("操作提示", isPresented: Binding(
            get: { vault.error != nil },
            set: { if !$0 { vault.error = nil } }
        )) {
            Button("好", role: .cancel) { vault.error = nil }
        } message: {
            Text(vault.error ?? "")
        }
    }

    private var accent: Color {
        if customAccent == "玫瑰" { return .pink }
        if customAccent == "靛蓝" { return .indigo }
        if customAccent == "橙色" { return .orange }
        return colorScheme == .dark ? .mint : Color(red: 0.15, green: 0.35, blue: 0.25)
    }

    private var tabs: some View {
        TabView {
            NavigationStack { Timeline(vault: vault) }
                .tabItem { Label("树洞", systemImage: "bubble.left") }
            NavigationStack { NoteBrowser(vault: vault) }
                .tabItem { Label("笔记", systemImage: "book") }
            NavigationStack { SearchAndSettings(vault: vault, settings: $settings) }
                .tabItem { Label("搜索与设置", systemImage: "magnifyingglass") }
        }
    }

    private var connectionPrompt: some View {
        VStack(spacing: 24) {
            let mark = Image(systemName: "tray")
                .font(.system(size: 35, weight: .medium))
                .foregroundStyle(.tint)
                .frame(width: 80, height: 80)
                .accessibilityHidden(true)
            if #available(iOS 26, *) {
                mark.glassEffect(.regular.tint(accent.opacity(0.16)), in: .rect(cornerRadius: 26))
            } else {
                mark
            }
            Text("ChloVoid").font(.largeTitle.bold())
            if #available(iOS 26, *) {
                connectButton.buttonStyle(.glassProminent).buttonBorderShape(.capsule)
            } else {
                connectButton.buttonStyle(.borderedProminent)
            }
        }
        .padding(24)
    }

    private var connectButton: some View {
        Button("连接服务器", systemImage: "arrow.right") { settings = true }
            .controlSize(.large)
    }

    private var captureAccessory: some View {
        HStack(spacing: 12) {
            connectionStatus
            Spacer(minLength: 0)
            Button(action: openComposer) {
                Label("记一条", systemImage: "plus.circle.fill")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(accent)
                    .padding(.leading, 8)
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("quickCapture")
        }
        .padding(.horizontal, 17)
    }

    private var connectionStatus: some View {
        let reachable = vault.online && vault.serverReachable
        let pending = vault.status?.pending ?? 0
        let description = reachable ? (vault.syncing ? "同步中" : "本地缓存") : "离线"
        return ViewThatFits(in: .horizontal) {
            HStack(spacing: 7) {
                Label(description, systemImage: reachable ? "arrow.triangle.2.circlepath" : "wifi.slash")
                if pending > 0 {
                    Text("\(pending) 项待同步").monospacedDigit()
                }
            }
            Label(
                pending > 0 ? "\(pending) 项待同步" : description,
                systemImage: reachable ? "arrow.triangle.2.circlepath" : "wifi.slash"
            )
            .labelStyle(.iconOnly)
        }
        .lineLimit(1)
        .font(.caption)
        .foregroundStyle(.secondary)
    }

    private func openComposer() {
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        captureError = nil
        composing = true
    }

    private var tools: some View {
        HStack {
            PhotoButton(vault: vault, source: $memoDraft).labelStyle(.iconOnly)
            Dictate(text: $memoDraft)
            Spacer()
            Menu("心情", systemImage: "face.smiling") {
                ForEach(["🙂", "🥰", "😐", "😢", "😠"], id: \.self) { mood in
                    Button(mood) { memoDraft += " #心情\(mood)" }
                }
            }.labelStyle(.iconOnly)
            Button("标签", systemImage: "number") { memoDraft += " #" }.labelStyle(.iconOnly)
        }
    }

    private var composer: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 12) {
                TextEditor(text: $memoDraft)
                    .disabled(saving)
                    .accessibilityLabel("树洞正文")
                    .scrollContentBackground(.hidden)
                    .padding(10)
                    .background(Color(uiColor: .secondarySystemGroupedBackground),
                                in: RoundedRectangle(cornerRadius: 16))
                if #available(iOS 26, *) {
                    GlassEffectContainer { tools.buttonStyle(.glass) }
                } else { tools }
                if let captureError {
                    Text(captureError).font(.footnote).foregroundStyle(.red)
                }
            }
            .padding()
            .navigationTitle("记一条")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { composing = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("记录") {
                        saving = true
                        Task {
                            defer { saving = false }
                            do {
                                try await vault.capture(memoDraft)
                                UINotificationFeedbackGenerator().notificationOccurred(.success)
                                memoDraft = ""
                                composing = false
                            } catch { captureError = error.localizedDescription }
                        }
                    }
                    .disabled(saving || memoDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(saving)
    }
}

private struct Timeline: View {
    let vault: VaultModel

    var body: some View {
        List {
            ForEach(vault.memos, id: \.id) { memo in
                VStack(alignment: .leading, spacing: 7) {
                    Text(displayDate(memo.createdAt)).font(.caption).foregroundStyle(.secondary)
                    Text(markdown(memo.body))
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .textSelection(.enabled)
                    Photos(vault: vault, bodyText: memo.body)
                }
                .contextMenu {
                    Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = memo.body }
                    ShareLink(item: memo.body)
                } preview: { Text(memo.body).padding() }
                .padding(.vertical, 7)
            }
            if vault.canLoadMoreMemos {
                Button("加载更多") { Task { await vault.loadMoreMemos() } }
            }
        }
        .overlay {
            if vault.memos.isEmpty {
                ContentUnavailableView("还没有树洞记录", systemImage: "bubble.left")
            }
        }
        .navigationTitle("树洞")
        .refreshable { await vault.sync() }
    }
}

private struct NoteBrowser: View {
    let vault: VaultModel
    @State private var creating = false

    var body: some View {
        List {
            ForEach(["projects", "blog"], id: \.self) { area in
                Section(area == "projects" ? "项目" : "博客草稿") {
                    ForEach(vault.notes.filter { $0.path.hasPrefix(area + "/") }, id: \.path) { note in
                        NavigationLink(value: note.path) {
                            Label(note.path.split(separator: "/", maxSplits: 1).last.map(String.init) ?? note.path,
                                  systemImage: "doc.text")
                        }
                    }
                }
            }
        }
        .navigationTitle("笔记")
        .navigationDestination(for: String.self) { path in
            NoteEditor(vault: vault, path: path)
        }
        .toolbar {
            Button("新建笔记", systemImage: "square.and.pencil") { creating = true }
        }
        .sheet(isPresented: $creating) {
            NavigationStack { NoteEditor(vault: vault, path: nil) }
        }
        .refreshable { await vault.sync() }
    }
}

struct NoteEditor: View {
    let vault: VaultModel
    let path: String?
    @Environment(\.dismiss) private var dismiss
    @State private var name = "projects/"
    @State private var source = ""
    @State private var base = ""
    @State private var preview = false
    @State private var busy = false
    @State private var error: String?
    @State private var deleting = false
    @State private var ready = false
    @State private var original: String?
    @State private var restored = false
    @State private var activity: Activity<Writing>?
    private var draftURL: URL { Draft.url(vault.configuration?.address ?? "", path ?? "new") }
    private func persist() {
        guard ready && !busy else { return }
        if source == original && path != nil {
            try? FileManager.default.removeItem(at: draftURL)
            return
        }
        do { try Draft(name: name, base: base, body: source).store(draftURL) }
        catch { self.error = error.localizedDescription }
    }

    private func endWriting() {
        if let activity { Task { await activity.end(nil, dismissalPolicy: .immediate) } }
        activity = nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if path == nil {
                TextField("Markdown 文件路径", text: $name)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .textFieldStyle(.roundedBorder)
            }
            if restored {
                HStack {
                    Text("已恢复本机草稿").font(.footnote)
                    Spacer()
                    Button("放弃草稿", role: .destructive) {
                        do {
                            let saved = try path.flatMap { try vault.core?.note(path: $0) }
                            source = saved?.content ?? ""
                            base = saved?.sha256 ?? ""
                            original = source
                            restored = false
                            try? FileManager.default.removeItem(at: draftURL)
                        } catch { self.error = error.localizedDescription }
                    }
                }
            }
            Picker("显示模式", selection: $preview) {
                Text("源码").tag(false)
                Text("预览").tag(true)
            }
            .pickerStyle(.segmented)
            if preview {
                ScrollView {
                    Photos(vault: vault, bodyText: source)
                    Text(markdown(source))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else {
                TextEditor(text: $source).accessibilityLabel("Markdown 源码")
            }
            HStack {
                PhotoButton(vault: vault, source: $source, depth: max(1, name.filter { $0 == "/" }.count))
                Spacer()
                Text("\(source.count) 字")
                Button(activity == nil ? "开始计时" : "结束计时") {
                    if activity != nil { endWriting(); return }
                    do {
                        activity = try Activity.request(attributes: Writing(start: Date()), content: .init(state: .init(count: source.count), staleDate: nil))
                    } catch { self.error = error.localizedDescription }
                }
            }.font(.footnote)
            if let error { Text(error).font(.footnote).foregroundStyle(.red) }
        }
        .padding()
        .disabled(busy || !ready)
        .navigationTitle(path?.split(separator: "/").last.map(String.init) ?? "新建笔记")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if path == nil {
                ToolbarItem(placement: .cancellationAction) { Button("关闭") { dismiss() } }
            }
            if path != nil && !base.isEmpty {
                ToolbarItem(placement: .secondaryAction) {
                    Button("删除", systemImage: "trash", role: .destructive) { deleting = true }
                        .disabled(busy)
                }
            }
            ToolbarItem(placement: .confirmationAction) {
                Button("保存") { Task { await save() } }.disabled(busy || !ready)
            }
        }
        .confirmationDialog("删除这篇笔记？", isPresented: $deleting, titleVisibility: .visible) {
            Button("删除", role: .destructive) {
                Task {
                    do {
                        try await vault.delete(
                            Note(path: name, sha256: base, updatedAt: "", content: source)
                        )
                        try? FileManager.default.removeItem(at: draftURL)
                        dismiss()
                    } catch { self.error = error.localizedDescription }
                }
            }
        }
        .onChange(of: name) { _, _ in persist() }
        .onChange(of: source) { _, _ in persist() }
        .task(id: source) {
            guard let activity else { return }
            try? await Task.sleep(for: .seconds(1))
            if !Task.isCancelled { await activity.update(.init(state: .init(count: source.count), staleDate: nil)) }
        }
        .onDisappear { endWriting() }
        .task(id: path) {
            if let d = Draft.load(draftURL) {
                restored = true
                name = d.name; source = d.body; base = d.base
                ready = true
                return
            }
            guard let path else { ready = true; return }
            do {
                guard let note = try vault.core?.note(path: path) else { return }
                name = note.path
                original = note.content
                source = note.content
                base = note.sha256
                ready = true
            } catch { self.error = error.localizedDescription }
        }
    }

    private func save() async {
        busy = true
        defer { busy = false }
        error = nil
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let file = trimmed.hasSuffix(".md") ? trimmed : trimmed + ".md"
        do {
            let note = try await vault.save(Note(path: file, sha256: base, updatedAt: "", content: source))
            restored = false
            original = note.content
            name = note.path
            base = note.sha256
            try? FileManager.default.removeItem(at: draftURL)
            UINotificationFeedbackGenerator().notificationOccurred(.success)
            if path == nil { dismiss() }
        } catch { self.error = error.localizedDescription }
    }
}

private struct SearchAndSettings: View {
    let vault: VaultModel
    @Binding var settings: Bool
    @State private var query = ""
    @State private var matches: [SearchHit] = []

    var body: some View {
        List {
            Preferences(vault: vault)
            Section("同步") {
                Button("服务器设置", systemImage: "gearshape") { settings = true }
                Button("立即同步", systemImage: "arrow.triangle.2.circlepath") {
                    Task { await vault.sync() }
                }
                .disabled(vault.syncing || !vault.online)
                if let time = vault.status?.lastSyncedAt {
                    LabeledContent("最近同步", value: displayDate(time))
                }
            }
            if !query.isEmpty {
                Section("缓存搜索") {
                    if matches.isEmpty { Text("未找到内容").foregroundStyle(.secondary) }
                    ForEach(matches, id: \.key) { result in
                        if result.kind == "note" {
                            NavigationLink(value: result.key) { resultLabel(result) }
                        } else { resultLabel(result) }
                    }
                }
            }
            if !vault.issues.isEmpty {
                Section("同步问题") {
                    ForEach(vault.issues, id: \.operationId) { issue in
                        DisclosureGroup(issue.path ?? "树洞") {
                            if let copy = issue.conflictPath {
                                NavigationLink("查看冲突副本", value: copy)
                            }
                            if let message = issue.message { Text(message).font(.footnote) }
                            if let draft = issue.localContent {
                                Text(draft).font(.footnote).textSelection(.enabled)
                            }
                            Button("清除记录") { vault.dismiss(issue) }
                        }
                    }
                }
            }
        }
        .searchable(text: $query, prompt: "搜索本地笔记和树洞")
        .task(id: query) {
            guard let core = vault.core else { return }
            let terms = query
            do {
                let found = try await Task.detached { try core.search(query: terms, limit: 40) }.value
                if !Task.isCancelled { matches = found }
            } catch { if !Task.isCancelled { vault.error = error.localizedDescription } }
        }
        .navigationTitle("搜索与设置")
        .navigationDestination(for: String.self) { path in NoteEditor(vault: vault, path: path) }
    }

    private func resultLabel(_ result: SearchHit) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(result.kind == "note" ? result.key : "树洞")
            Text(result.snippet).font(.footnote).foregroundStyle(.secondary).lineLimit(3)
        }
    }
}

private struct ConnectionForm: View {
    let vault: VaultModel
    @Environment(\.dismiss) private var dismiss
    @State private var address = ""
    @State private var token = ""
    @State private var working = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                TextField("服务器地址", text: $address, prompt: Text("https://notes.example.com"))
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                SecureField("访问令牌", text: $token)
                if let error { Text(error).foregroundStyle(.red).font(.footnote) }
            }
            .navigationTitle("服务器")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("关闭") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        working = true
                        Task {
                            defer { working = false }
                            do {
                                try await vault.configure(address: address, token: token)
                                dismiss()
                            } catch { self.error = error.localizedDescription }
                        }
                    }
                    .disabled(working || address.isEmpty || token.isEmpty)
                }
            }
            .onAppear {
                address = vault.configuration?.address ?? ""
                token = vault.configuration?.token ?? ""
            }
        }
    }
}

private func markdown(_ source: String) -> AttributedString {
    (try? AttributedString(
        markdown: source, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)
    )) ?? AttributedString(source)
}

private func displayDate(_ value: String) -> String {
    let parser = ISO8601DateFormatter()
    parser.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    if let date = parser.date(from: value) { return date.formatted(date: .abbreviated, time: .shortened) }
    parser.formatOptions = [.withInternetDateTime]
    return parser.date(from: value)?.formatted(date: .abbreviated, time: .shortened) ?? value
}
