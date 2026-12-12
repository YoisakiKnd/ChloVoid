import SwiftUI
import UniformTypeIdentifiers
import UIKit

final class ShareViewController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        let controller = UIHostingController(
            rootView: ShareForm(
                load: { [weak self] in
                    guard let self else { return "" }
                    return await self.sharedText()
                },
                finish: { [weak self] completed in
                    guard let context = self?.extensionContext else { return }
                    if completed {
                        context.completeRequest(returningItems: nil)
                    } else {
                        context.cancelRequest(withError: CocoaError(.userCancelled))
                    }
                }
            )
        )
        addChild(controller)
        view.addSubview(controller.view)
        controller.view.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            controller.view.topAnchor.constraint(equalTo: view.topAnchor),
            controller.view.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            controller.view.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            controller.view.bottomAnchor.constraint(equalTo: view.bottomAnchor)
        ])
        controller.didMove(toParent: self)
    }

    private func sharedText() async -> String {
        let items = extensionContext?.inputItems.compactMap { $0 as? NSExtensionItem } ?? []
        var sections: [String] = []
        for item in items {
            if let text = item.attributedContentText?.string, !text.isEmpty, !sections.contains(text) {
                sections.append(text)
            }
            for provider in item.attachments ?? [] {
                if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
                    let bytes: Data? = await withCheckedContinuation { continuation in
                        provider.loadDataRepresentation(forTypeIdentifier: UTType.image.identifier) { data, _ in continuation.resume(returning: data) }
                    }
                    if let bytes, let jpeg = UIImage(data: bytes)?.jpegData(compressionQuality: 0.8),
                       let config = try? ConnectionSettings.load(), let path = try? config.openCore(requireGroup: true).stagePhoto(jpeg: jpeg) {
                        sections.append("![图片](../\(path))")
                    } else { return "" }
                    continue
                }
                for type in [UTType.url, .plainText] where provider.hasItemConformingToTypeIdentifier(type.identifier) {
                    if let value = await Self.loadText(from: provider, type: type) {
                        if !sections.contains(value) { sections.append(value) }
                        break
                    }
                }
            }
        }
        return sections.joined(separator: "\n\n")
    }

    private static func loadText(from provider: NSItemProvider, type: UTType) async -> String? {
        await withCheckedContinuation { continuation in
            provider.loadItem(forTypeIdentifier: type.identifier, options: nil) { value, _ in
                switch value {
                case let url as URL: continuation.resume(returning: url.absoluteString)
                case let text as String: continuation.resume(returning: text)
                case let data as Data: continuation.resume(returning: String(data: data, encoding: .utf8))
                default: continuation.resume(returning: nil)
                }
            }
        }
    }
}

private struct ShareForm: View {
    let load: @MainActor () async -> String
    let finish: @MainActor (Bool) -> Void
    @State private var draft = ""
    @State private var saving = false
    @State private var loading = true
    @State private var error: String?

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading) {
                TextEditor(text: $draft).accessibilityLabel("要分享的内容")
                    .disabled(loading || saving)
                if let error { Text(error).foregroundStyle(.red).font(.footnote) }
            }
            .padding()
            .navigationTitle("分享到树洞")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { finish(false) }.disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") { Task { await save() } }
                        .disabled(saving || loading || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .task {
                draft = await load()
                if draft.isEmpty { error = "读取失败，请检查图片、服务器设置及共享权限。" }
                loading = false
            }
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }
        let text = draft
        do {
            try await Task.detached {
                guard let settings = try ConnectionSettings.load() else {
                    throw ConfigurationError.notConfigured
                }
                _ = try settings.openCore(requireGroup: true).appendMemo(body: text)
            }.value
            finish(true)
        } catch { self.error = error.localizedDescription }
    }
}
