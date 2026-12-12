# ChloVoid

个人本地优先 Markdown 笔记与树洞。服务端直接读写 Markdown 文件，使用 SQLite 维护可重建的搜索和同步索引。

## 部署与验证

[部署、升级、备份和回滚说明](deploy/OPERATIONS.md) · [发布构建](https://github.com/YoisakiKnd/ChloVoid/actions/workflows/release.yml) · [iOS 构建](https://github.com/YoisakiKnd/ChloVoid/actions/workflows/ios.yml)

- Linux 发布包内含独立服务、校验和、systemd 安装与离线恢复脚本。解压后校验，再执行 `sudo ./install.sh`。本地编译可用 `make package`。
- Docker Compose 使用仓库内已压缩的网页，先配置并妥善保存 `CHLOVOID_TOKEN`，再执行 `docker compose up -d --build`。仅映射到 127.0.0.1:8080。数据保存在命名卷的 /data/vault 和 /data/state 下。精简镜像不带 Git、Python 和 Shell，使用 Git 备份或发布时建议用系统服务。不要使用会删除数据卷的卸载命令。
- 默认只接受一个服务进程写入同一个库。每次写入及时更新相关文件的索引，fsnotify 合并外部文件事件，每 5 分钟核对目录元数据。同步每页最多 64 条，约 4 MiB 的变更预算，单条较大时单独发送。使用游标时请持续处理 has_more 和 reset。
- `make recovery` 测试强制终止、并发冲突、备份恢复和游标重置。`make bench` 在临时目录测空库和 6,000 条合成记录的建库、重启、内存和延迟，依赖 Python 3.10+ 与 ps。首次建库耗时和日常热启动应分别比较。
- Release 工作流对 main 和拉取请求执行测试并生成服务端、桌面端产物。推送 v 开头的版本标签时会生成 GitHub Release 草稿。iOS 产物单独构建，签名与真机验收独立进行。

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

`iOS` 工作流在 iOS 或 Rust 核心源码变更时运行，也可在 Actions 页面手动触发。它使用 GitHub 托管的 macOS 26 运行器和 Xcode 26，构建并启动模拟器应用，验证分享扩展和小组件已随包构建，并在隔离数据库中断网写入树洞、图片和笔记，重启后连接临时 Go 服务验收补传。

`ChloVoid-iOS` 产物包含未签名的真机 IPA、ARM64 模拟器应用、带 XCFramework 和 Swift 绑定的本地包，以及 iOS 26 启动截图。真机 IPA 需要用自己的 Apple 开发团队重签应用、分享扩展和小组件扩展才能安装。

### 本地构建

使用 macOS、完整 Xcode 26 和 iOS 17 或更新的真机。先将开发者目录指向装有 iPhoneOS 和 iPhoneSimulator SDK 的 Xcode。

```sh
rustup target add aarch64-apple-ios aarch64-apple-ios-sim x86_64-apple-ios
./core-rust/build-ios.sh
open ios-swift/ChloVoid.xcodeproj
```

脚本在 `ios-swift/Frameworks/` 生成包含 `ChloVoidCore.xcframework` 和 UniFFI Swift 源码的本地 Swift Package。只有命令行工具时，可执行 `./core-rust/build-ios.sh --bindings-only` 生成并检查 macOS 宿主上的 Swift 绑定。

为 `ChloVoid`、`ChloVoidShare` 和 `ChloVoidWidgets` 选择同一个签名团队，并为主应用和分享扩展配置 `group.com.chlovoid.shared` App Group。需要使用自有标识符时，同步修改 `ios-swift/Config/` 里的三个 Bundle ID、应用的后台任务标识符和 App Group，以及 `ConnectionSettings.swift` 中对应的后台任务和 App Group 常量。分享扩展可将纯文本、单张图片和 URL 写入主应用使用的离线队列。App Group 同时用于共享本地缓存和钥匙串条目。[Apple App Groups 文档](https://developer.apple.com/documentation/BundleResources/Entitlements/com.apple.security.application-groups)

安装后配置服务器地址和令牌，完成一次同步。开启飞行模式，重启 App，确认历史笔记可打开，发树洞后能看到待同步数量。恢复联网并切回 App 后，在网页端确认记录已出现。局域网部署需把服务端的 `-listen` 改为设备可达的地址。

### 移动端使用

- 快捷记录可以从底部输入栏、锁屏小组件、控制中心（iOS 18+）或「记一条树洞」快捷指令进入。可将该快捷指令绑定到操作按钮。开启录音和语音权限后按住说话，依赖设备本地中文识别能力。
- 笔记可启动写作实时活动，锁屏显示字数与计时。搜索与设置中可切换外观、强调色、应用锁和 Spotlight 普通笔记路径索引。开启应用锁时应用会请求移除索引。
- 私密空间单独保存文本，使用 AES-GCM 和设备钥匙串。Face ID 或设备密码用于验证身份。私密记录仅在本机，不同步，不进入 Spotlight、网页、Git 或 AI。卸载应用、移除设备密码或丢失钥匙串密钥可能导致数据无法恢复。普通笔记、草稿和照片不使用私密空间的加密。
- 照片先压缩成 JPEG，保存在 Rust SQLite 缓存并分配最终相对路径。保存后同步时先上传引用的图片，再发送正文。需要配套新版服务端。未提交的图片保留在设备缓存中，不会随普通同步上传。

## 桌面应用

桌面端使用 Rust 和 Iced，直接调用共享核心。沿用服务端的令牌。在另一个终端启动时，需要在该终端中配置同一个 `CHLOVOID_TOKEN`。

```sh
make desktop
CHLOVOID_URL=http://127.0.0.1:8080 ./bin/chlovoid-desktop
```

- `Cmd/Ctrl+K` 搜索文件并打开命令面板，`Cmd/Ctrl+N` 输入新的完整路径，`Cmd/Ctrl+S` 保存，`Cmd/Ctrl+W` 关闭标签，`Cmd/Ctrl+M` 打开树洞窗口。保存写入本机 Outbox，启动、保存和约每 40 秒尝试同步。
- macOS 和 Windows 使用系统托盘与全局快捷键。默认 `Alt+Space`，可用 `CHLOVOID_HOTKEY=Control+Shift+Space` 改键。快捷键冲突时可用应用内按钮。点击托盘图标打开主窗口，主窗口的「退出」按钮结束进程。
- `CHLOVOID_HOME` 指定缓存及草稿目录，默认 `.chlovoid/desktop`。重新打开同一路径会加载草稿。`CHLOVOID_MOUNT` 指向本地目录，挂载文档直接原地编辑，不加入同步队列。Git 对比显示工作区与 `HEAD~1` 的差异。拖入目录并确认导入则复制 Markdown 到同步工作区，跳过同名文件。
- Vim 基础键位支持 `Esc`、`i`、`h/j/k/l`、`w/b` 和 `x`。Markdown 预览使用 Iced 原生控件，大文件按约 48 KiB 分段显示，跨段代码块的样式可能中断，复杂图表和公式请用网页版预览。

## 网页写作与回顾

- 树洞支持心情、收藏、置顶、引用串联、多选转项目笔记或博客。回顾面板按浏览器本地日期汇总全年记录、字数、常用词、标签、活跃时间与心情。点击日历格子查看当天内容，也可选择随机漫游或那年今日。
- 文件树可在同一目录内拖拽文件排序。草稿、模板、收藏、置顶和排序保存在当前浏览器的站点存储中，断开令牌后仍会保留。共享设备上请使用独立浏览器配置，离开前清除站点数据。
- 写作工具提供目录、反向链接、模板、表格插入、Frontmatter 字段、专注模式、字数、阅读时间和导出。使用 `[[文件名]]` 或 `[[projects/完整路径.md]]`。支持 Mermaid 代码块、KaTeX 数学公式、代码高亮和粘贴 PNG/JPEG 自动转 WebP。PDF 使用系统打印，HTML 导出使用基础 Markdown，附件为相对引用。
- 通过 API 覆盖或删除笔记时，服务端将上一个版本另存到 `vault/.history/`。普通历史默认持续保留，可选按时间清理，回收站的快照保留 30 天。恢复时仍检查哈希。同名目标不会被直接覆盖。文件移动也会保留原路径的快照。外部编辑器的直接修改会更新索引，文件历史请配合 Git。冲突时在网页中逐段选择，合并后再次保存，副本留作备查。
- 新接口包括 `PUT /api/assets/*`、`GET /api/history?path=…`、`GET /api/history?trash=1`、`GET /api/links?path=…`、`POST /api/folders` 和 `POST /api/move`。历史列表带上 `id` 参数可取回正文。

## 选配服务

以下功能默认关闭。只在服务端进程环境配置，令牌和密钥请勿提交到仓库。

| 环境变量 | 用途 |
| --- | --- |
| `CHLOVOID_BACKUP_INTERVAL` | 例如 `1h`，最短一分钟。需要在 vault 根目录单独初始化 Git 仓库并配置提交身份。只提交 projects、blog、memos、assets |
| `CHLOVOID_BACKUP_PUSH=1` | 定期把 vault 仓库当前分支推送至 origin。包含普通树洞与历史提交，请先核对私有远端及访问权限 |
| `CHLOVOID_PUBLISH_DIR` | 专用博客内容目录的绝对路径。例如 Hugo 的 content/posts、Hexo 的 source/_posts 或 Astro 的 src/content/blog |
| `CHLOVOID_PUBLISH_GIT=1` | 将发布的 Markdown 与引用的本地附件提交到博客目录所在的 Git 仓库 |
| `CHLOVOID_PUBLISH_PUSH=1` | 同时提交并推送博客仓库当前分支到 origin。对外发布前检查远端、历史和站点构建配置 |
| `CHLOVOID_AI_URL`、`CHLOVOID_AI_MODEL` | 完整的 OpenAI 兼容聊天端点与模型名。支持 HTTPS，或本机 Ollama 的 `http://127.0.0.1:11434/v1/chat/completions` |
| `CHLOVOID_AI_KEY` | 可选的模型服务密钥 |

博客发布使用 `POST /api/publish`，只接受已保存、哈希一致且 `draft: false` 的文章。相对路径在发布目录下按原层级写入，会替换同名文件。部署由博客仓库自己的构建流程处理。

AI 助手使用 `POST /api/assist`。先选择任务，再准备和检查素材，确认后才发送文本。周报与月报分别取近 7 天和 30 天。搜索与相似笔记推荐最多使用文件树前 40 篇各 500 个字符。输出可另存，不会自动改写原文。

## 回归测试

```sh
make test-server test-core test-desktop linux-arm64
npm --prefix web-ui ci
npm --prefix web-ui run check
(cd web-ui && npx playwright install chromium)
make smoke
```

浏览器测试使用临时 vault，包括桌面及手机视口、图片、搜索、公式、图表、草稿、冲突合并、回顾和恢复。模拟并发保存时会有一次预期的 HTTP 409。
