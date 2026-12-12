# ChloVoid 单用户部署

## Linux 系统服务

解压与主机架构相符的压缩包，在解压目录核对发布渠道提供的散列后运行以下命令。使用 systemd、OpenSSL、Python 3.10+（带 SQLite）及 GNU coreutils。

~~~sh
sha256sum -c SHA256SUMS
sudo ./install.sh
/usr/local/bin/chlovoid-server -check
sudo journalctl -u chlovoid -n 30
~~~

安装脚本创建独立用户，绑定 127.0.0.1:8080。部署前确认此端口空闲。首次生成的令牌位于 /etc/chlovoid/token，升级时保留。按需通过受限的 /etc/chlovoid/environment 配置可选功能。服务默认只能写入 /var/lib/chlovoid 和私有临时目录。如需发布到博客仓库，使用 systemd drop-in 为专用目录添加 ReadWritePaths。请通过 HTTPS 反向代理或私人隧道访问。不要把明文 HTTP 端口直接暴露到公网。

## 独立运行

设置 CHLOVOID_TOKEN_FILE 指向只允许服务用户读取的令牌文件，或使用 CHLOVOID_TOKEN。前者优先。运行 chlovoid-server -vault /path/to/vault -state /path/to/state。两个目录需分开并持久保存，使用本地文件系统，避免多个实例共用。退出时等待进程停止。默认时区 Asia/Shanghai，修改后重建索引并让客户端重新拉取。

GET /healthz 检查进程，GET /readyz 检查 SQLite 和必需目录，正常均返回 204。API 需 Bearer 令牌。出现 429 请按 Retry-After 重试，507 时先处理磁盘空间。检查剩余空间、备份时间、日志和 5xx。默认 Go 软内存预算 64 MiB，服务上限 128 MiB。大笔记、大附件或大量并发时应按实际峰值调高上限。

## 升级、备份和恢复

保存外部编辑后暂停写入，先停止服务并做离线备份。首次升级旧库需要重建派生索引，客户端保留待发送操作并重新拉取。系统安装脚本升级已安装版本时会保存二进制与服务文件的 .previous 副本，并在有索引时自动创建快照。不要只备份 SQLite。快照包含普通笔记、附件、历史和同步回执，不含令牌、Git 元数据及设备私密空间。快照未加密，请保存到受控的异机存储，定期做恢复演练。

~~~sh
sudo systemctl stop chlovoid
sudo python3 backup.py save /var/lib/chlovoid/vault /var/lib/chlovoid/state /root/chlovoid-snapshot.zip
sudo systemctl start chlovoid
sudo python3 backup.py restore /root/chlovoid-snapshot.zip /var/lib/chlovoid-recovered
~~~

仅恢复自己创建且来源可信的备份，目标必须不存在。工具会核验文件哈希、SQLite 完整性并更换同步世代。确认恢复结果后停服，将原 vault 与 state 成对移到新的保留目录，再将恢复出的两个目录移回 /var/lib/chlovoid/，设置所有者为 chlovoid:chlovoid。若回退版本，同时恢复上一个二进制、服务文件和匹配的升级前数据，运行 systemctl daemon-reload 再启动。恢复到较早快照前请保留当前库和各设备未同步内容，避免丢失快照之后的修改。上线前验证原令牌、就绪接口、附件和多端增量同步。

## 保留策略

回收站保存 30 天。普通历史默认长期保留，可设 CHLOVOID_HISTORY_RETENTION=2160h，最短 24h，每篇保留至少一个历史快照。同步回执压缩保留，避免旧操作重新执行。已上传照片缓存预算为每个 Rust 本地库 128 MiB，草稿和未上传的图片不自动清除。定期检查快照、Git 历史和数据库增长。
