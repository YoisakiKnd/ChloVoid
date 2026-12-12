# ChloVoid 开发计划

ChloVoid 是个人自用的本地优先 Markdown 笔记与树洞系统，覆盖项目归档、博客草稿和快速记录。

## 数据与协议

- `vault/projects/` 保存多级项目文档。
- `vault/blog/` 保存包含 `title`、`date`、`tags`、`draft` YAML Frontmatter 的博客草稿。
- `vault/memos/YYYY-MM-DD.md` 按服务端时区保存当日树洞。每条以 `<!-- memo: UUIDv7 | HH:mm:ss -->` 起始，以空行和 Markdown 水平线结束。UUIDv7 用于幂等与时间线排序。
- `vault/assets/YYYY-MM/` 保存 UUID 命名的附件。
- 服务端以文件为准。SQLite 提供全文索引和同步游标。接口使用单用户 Bearer Token。
- 树洞按 UUID 追加和去重。笔记用 `base_sha256` 进行乐观并发控制。写入版本冲突时生成 `*.conflict-*.md` 供手动合并。

## 开发顺序

1. `server-go/` 用 Go、Echo、modernc SQLite FTS5 和 fsnotify 提供 REST API、同步协议与静态资源。验收涵盖树洞、笔记、附件、全文搜索、冲突副本、外部编辑，以及无 CGO 的 Linux ARM64 构建。
2. `web-ui/` 用 SvelteKit SPA 和 Tailwind 提供响应式时间线、悬浮输入、目录树、Markdown 编辑器和 Frontmatter 表单，由 Go 单二进制托管。
3. `core-rust/` 用 bundled SQLite、reqwest 和 UniFFI 实现缓存、持久离线队列和增量同步。使用断网到恢复联网的集成测试验收。
4. `ios-swift/` 用 xcframework 和 SwiftUI 提供三个原生 Tab、快捷记录、离线浏览、前台/后台同步和分享扩展。使用真机飞行模式验收。
5. `desktop-rust/` 直接依赖共享核心，用原生 Rust UI 提供文件树、源码与预览、Frontmatter 和全局快捷捕获。验收独立运行、定时同步及多端互通。

## 后续功能与验收

| 阶段 | 实现范围 | 验收方法 |
| --- | --- | --- |
| 4.1–4.2 | 草稿、离线图片、私密空间、语音、快捷指令、小组件与实时活动 | Actions 构建主应用和扩展，真机检查权限、锁屏、分享和飞行模式 |
| 5 | Iced 桌面应用、快捷记录、原生预览、挂载、Git 对比 | `make test-desktop desktop`，启动并连接 Go |
| 6 | Markdown 历史、回收站、合并、文件移动和可选 Git 备份 | Go 临时仓库及 Chromium 并发保存测试 |
| 7 | 回顾与心情日历、树洞转笔记、引用、双向链接、写作工具 | 网页端选取多条记录，转为笔记后预览、保存、恢复 |
| 8 | 文章和附件发布、可选 AI 助手 | 临时目录与模拟模型验收，实际推送由用户的部署配置控制 |

配置与已知限制见 [README](README.md)。
