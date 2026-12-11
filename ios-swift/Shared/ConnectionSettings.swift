import ChloVoidCore
import CryptoKit
import Foundation
import Security

struct ConnectionSettings: Codable, Equatable, Sendable {
    let address: String
    let token: String

    static let appGroup = "group.com.chlovoid.shared"
    static let backgroundID = "com.chlovoid.app.refresh"
    private static let service = "com.chlovoid.connection"

    init(address: String, token: String) throws {
        guard var url = URLComponents(string: address.trimmingCharacters(in: .whitespacesAndNewlines)),
              let scheme = url.scheme?.lowercased(),
              ["https", "http"].contains(scheme),
              let host = url.host?.lowercased(), !host.isEmpty,
              url.user == nil, url.password == nil, url.query == nil, url.fragment == nil,
              url.path.isEmpty || url.path == "/" else {
            throw ConfigurationError.invalidURL
        }
        url.scheme = scheme
        url.host = host
        if (scheme == "https" && url.port == 443) || (scheme == "http" && url.port == 80) {
            url.port = nil
        }
        url.path = ""
        guard let origin = url.string else { throw ConfigurationError.invalidURL }
        let clean = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty, clean.utf8.allSatisfy({ (33...126).contains($0) }) else {
            throw ConfigurationError.invalidToken
        }
        self.address = origin
        self.token = clean
    }

    func openCore(requireGroup: Bool = false) throws -> Core {
        let manager = FileManager.default
        let root: URL
        if let shared = manager.containerURL(forSecurityApplicationGroupIdentifier: Self.appGroup) {
            root = shared
        } else if requireGroup {
            throw ConfigurationError.missingGroup
        } else {
            root = try manager.url(
                for: .applicationSupportDirectory, in: .userDomainMask,
                appropriateFor: nil, create: true
            )
        }
        let cache = root.appendingPathComponent("ChloVoid", isDirectory: true)
        try manager.createDirectory(at: cache, withIntermediateDirectories: true)
        let digest = SHA256.hash(data: Data(address.utf8)).map { String(format: "%02x", Int($0)) }.joined()
        return try Core.open(
            databasePath: cache.appendingPathComponent(digest + ".sqlite").path,
            serverUrl: address,
            token: token
        )
    }

    static func load() throws -> Self? {
        var query = keychainQuery()
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var value: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &value)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = value as? Data else {
            throw ConfigurationError.keychain(status)
        }
        return try JSONDecoder().decode(Self.self, from: data)
    }

    func save() throws {
        let query = Self.keychainQuery()
        let data = try JSONEncoder().encode(self)
        let updates = [kSecValueData as String: data]
        let update = SecItemUpdate(query as CFDictionary, updates as CFDictionary)
        if update == errSecSuccess { return }
        guard update == errSecItemNotFound else { throw ConfigurationError.keychain(update) }
        var item = query
        item[kSecValueData as String] = data
        item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        let status = SecItemAdd(item as CFDictionary, nil)
        guard status == errSecSuccess else { throw ConfigurationError.keychain(status) }
    }

    private static func keychainQuery() -> [String: Any] {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: "connection"
        ]
        if FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup) != nil {
            query[kSecAttrAccessGroup as String] = appGroup
        }
        return query
    }
}

enum ConfigurationError: LocalizedError {
    case invalidURL, invalidToken, missingGroup, notConfigured, keychain(OSStatus)

    var errorDescription: String? {
        switch self {
        case .invalidURL: "请输入服务器地址，例如 https://notes.example.com。"
        case .invalidToken: "请输入有效的访问令牌。"
        case .missingGroup: "分享扩展无法访问共享数据库。请检查 App Groups 签名配置。"
        case .notConfigured: "请先在 ChloVoid 应用内设置服务器。"
        case .keychain(let status): "钥匙串访问失败（\(status)）。"
        }
    }
}
