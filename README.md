# ChloVoid

个人本地优先 Markdown 笔记与树洞。服务端直接读写 Markdown 文件，使用 SQLite 维护可重建的搜索和同步索引。

## 运行服务端

```sh
make server
export CHLOVOID_TOKEN="$(openssl rand -hex 32)"
./bin/chlovoid-server
```

默认监听 `127.0.0.1:8080`，数据保存在 `vault/`，SQLite 保存在 `.chlovoid/`。可用 `-listen`、`-vault`、`-state` 和 `-timezone` 修改配置。日文件使用服务端时区，默认 `Asia/Shanghai`。通过公网访问时，在 HTTPS 反向代理后运行。

```sh
curl -H "Authorization: Bearer $CHLOVOID_TOKEN" http://127.0.0.1:8080/api/notes/tree
make test-server
make linux-arm64
```

## HTTP 接口

`/api/` 下的请求都需要 `Authorization: Bearer <token>`。请求和响应使用 JSON，上传和下载端点传输附件。

| 方法与路径 | 请求 | 响应 |
| --- | --- | --- |
| `POST /api/memos` | `{id, created_at, body}`。ID 为小写 UUIDv7，时间戳为 RFC3339 | 已保存的树洞。重复 ID 返回原记录 |
| `GET /api/memos` | 可选 `cursor`、`tag`、`limit` | `{items, next_cursor}`，按 UUIDv7 倒序 |
| `GET /api/notes/tree` | | `{items}`，目录节点有 `children`，文件节点有 `sha256`、`updated_at` |
| `GET /api/notes/*path` | 逐段对相对路径进行 URL 编码 | `{path, content, sha256, updated_at}` |
| `PUT /api/notes/*path` | `{content, base_sha256}`。新文件的基准哈希为空字符串 | `{status, note}`。哈希冲突时返回 409 和 `conflict_path` |
| `DELETE /api/notes/*path` | `{base_sha256}` 或 `If-Match` | `{status}`。哈希冲突时返回 409 和当前笔记 |
| `POST /api/assets` | multipart 的 `file` 字段，最多 20 MiB | `{path}`，为树洞文件可直接引用的相对路径。多级项目文档需按目录深度使用相对路径 |
| `GET /api/assets/*path` | 上传结果中 `assets/` 之后的路径 | 文件内容 |
| `GET /api/search` | `q` 或 `tag`，可选 `limit`。单个 `q=#标签` 按标签查找 | `{items}`，条目含 `kind`、`key`、`snippet` |
| `POST /api/sync` | `{cursor, operations}` | `{cursor, has_more, reset, results, changes}` |

### 同步

初次同步发送空 `cursor`。客户端以 UUIDv7 标识每项操作，并持久保存待重试的请求：

- `{id, kind:"append_memo", memo:{id,created_at,body}}`
- `{id, kind:"put_note", path,content,base_sha256}`
- `{id, kind:"delete_note", path,base_sha256}`

每批最多 50 项操作，整个请求最多 16 MiB。以原 ID 和原请求重试时，服务端返回已保存的操作结果。冲突结果包含 `conflict_path`（写入）或当前笔记（删除），无效操作返回 `invalid` 和 `message`。客户端将变更 `{kind,key,value}` 和新游标一起保存，`value:null` 表示删除。`has_more` 为真时以返回的游标继续拉取。`reset` 为真表示索引世代发生变化，客户端清空旧的服务端缓存并保留本地待同步操作。

## 网页端

打开服务端根地址并输入同一个 `CHLOVOID_TOKEN`。桌面和移动浏览器共用该地址。网页包含树洞时间线与标签、浮动输入框、项目和博客目录树、Markdown 源码与预览、博客 Frontmatter 表单及全文搜索。

修改网页源码后，在仓库根目录执行以下命令重新嵌入产物。

```sh
npm --prefix web-ui ci
npm --prefix web-ui run check
make bundle
```

要单独调试前端，可在 Go 服务运行时执行 `npm --prefix web-ui run dev`。Vite 会将 `/api` 请求转发到本机的 Go 服务。

## Rust 离线核心

`core-rust/` 使用 bundled SQLite 保存服务端缓存和持久 Outbox。写入先落本地，再由 `sync_now()` 批量提交并拉取变更。对笔记保存时传入打开时的 `sha256`，创建时传空字符串。每个服务端地址使用自己的数据库文件，令牌由调用方保管。冲突和无效写入可通过 `issues()` 查看，包含可恢复的本地草稿。

```sh
make test-core
```

集成测试自动启动 Go 二进制，覆盖断开连接、离线写入与重启、恢复联网、增量同步、冲突副本和删除传播。

## iOS

iOS 26 使用系统 Liquid Glass 标签栏、工具栏和底部快捷输入栏。应用支持 iOS 17 及以上版本，旧系统显示标准 SwiftUI 控件。

### GitHub Actions

`iOS` 工作流在 iOS 或 Rust 核心源码变更时运行，也可在 Actions 页面手动触发。它使用 GitHub 托管的 macOS 26 运行器和 Xcode 26，构建并启动模拟器应用，验证分享扩展已随包构建。

`ChloVoid-iOS` 产物包含未签名的真机 IPA、ARM64 模拟器应用、带 XCFramework 和 Swift 绑定的本地包，以及 iOS 26 启动截图。真机 IPA 需要用自己的 Apple 开发团队重签应用和分享扩展才能安装。

### 本地构建

使用 macOS、完整 Xcode 26 和 iOS 17 或更新的真机。先将开发者目录指向装有 iPhoneOS 和 iPhoneSimulator SDK 的 Xcode。

```sh
rustup target add aarch64-apple-ios aarch64-apple-ios-sim x86_64-apple-ios
./core-rust/build-ios.sh
open ios-swift/ChloVoid.xcodeproj
```

脚本在 `ios-swift/Frameworks/` 生成包含 `ChloVoidCore.xcframework` 和 UniFFI Swift 源码的本地 Swift Package。只有命令行工具时，可执行 `./core-rust/build-ios.sh --bindings-only` 生成并检查 macOS 宿主上的 Swift 绑定。

为 `ChloVoid` 和 `ChloVoidShare` 选择同一个签名团队，并为两个目标配置 `group.com.chlovoid.shared` App Group。需要使用自有标识符时，同步修改 `ios-swift/Config/` 里的两个 Bundle ID、应用的后台任务标识符和 App Group，以及 `ConnectionSettings.swift` 中对应的后台任务和 App Group 常量。分享扩展可将纯文本和 URL 写入主应用使用的离线队列。App Group 同时用于共享本地缓存和钥匙串条目。[Apple App Groups 文档](https://developer.apple.com/documentation/BundleResources/Entitlements/com.apple.security.application-groups)

安装后配置服务器地址和令牌，完成一次同步。开启飞行模式，重启 App，确认历史笔记可打开，发树洞后能看到待同步数量。恢复联网并切回 App 后，在网页端确认记录已出现。局域网部署需把服务端的 `-listen` 改为设备可达的地址。
