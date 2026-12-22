# Hergis Ubuntu 演示部署

目标环境：Ubuntu 22.04 / 24.04，Linux x86_64，2核4GB，systemd，80端口。使用 CPU 和云端模型接口，无需 GPU 或在服务器安装 Go。

```text
浏览器 → Nginx :80 → /api 与 /healthz → Go 127.0.0.1:8082
                    静态网页          /opt/hergis/current/frontend
                    模型配置          /etc/hergis/.env
                    案件与上传文件    /var/lib/hergis
```

## 准备部署包

在开发机的项目根目录执行：

```bash
task_dir=$(mktemp -d /tmp/hergis-deploy.XXXXXX)
bash deploy/package.sh "$task_dir"
```

脚本编译无 CGO 的 Linux/amd64 后端，并复制前端、知识库、当前 backend/.env 和 backend/data 快照。输出目录和归档权限限制为当前用户。模型密钥不输出到终端；归档包含真实配置与案件，不可放入网站根目录或公开分享。

当前打包路径适用于默认 JSON 存储和 backend/data。已有 MySQL 配置时会停止，数据库需另行备份和迁移。源服务仍会继续运行，最终切换前应停止写入并重新打包，以免遗漏打包之后的新记录。

## 上传与首次安装

先确认 SSH 地址、用户名和端口。10.10.1.219 属于私有地址，开发机必须能通过同一内网、VPN 或跳板机访问；如果不能，需要云控制台显示的公网地址。连接配置就绪后执行：

```bash
scp -P 22 /实际路径/hergis-linux-amd64.XXXXXX.tar.gz ubuntu@服务器地址:/tmp/
ssh -p 22 ubuntu@服务器地址
```

在服务器上将实际归档文件名代入；解压目录采用私有权限：

```bash
umask 077
task_dir=$(mktemp -d /tmp/hergis-install.XXXXXX)
tar -xzf /tmp/实际部署包.tar.gz -C "$task_dir"
cd "$task_dir/hergis"
sudo bash deploy/install.sh http://实际访问IP或域名
```

传入的地址必须和浏览器实际访问地址一致，不带结尾斜杠。IP演示使用 HTTP，SHIELDAGENT_SECURE_COOKIES=false；配置域名和 HTTPS 后应同步调整 Nginx、/etc/hergis/server.env 的允许来源，并把 Secure Cookie 设为 true。

安装脚本需要 sudo：安装 Nginx、Tesseract 中英文 OCR、Poppler、antiword、curl 和 CA；建立 hergis 系统用户；安装 systemd 服务并开机自启。后端只监听本机，云安全组演示需要放行80端口，SSH管理端口按你自己的登录配置保留。脚本不自动修改安全组或防火墙，也不关闭已有服务。

如果已有 Hergis 配置、数据或服务，脚本会停止，不覆盖现有安装。若某次安装中途失败，保留现场排查，不要直接重复安装或删除数据。现有 Nginx 其他站点也会保留。

## 验证与运维

可选的 PowerContext 本地 SQLite 长期记忆使用独立服务，安装与启用见 [案件长期记忆](../docs/CASE_MEMORY.md)。现有案件会在下次普通咨询时补建记忆，无需迁移原始消息。

```bash
curl http://实际访问IP/healthz
sudo systemctl status hergis.service nginx
sudo journalctl -u hergis.service -n 50 --no-pager
```

浏览器打开实际访问地址，新建案件，发送“我已经打开屏幕共享”，测试规则止损，再切到案件链路和报告视图。此流程不调用文本模型。真实模型验证需检查所选服务的网络、鉴权和额度。

配置模型：编辑 /etc/hergis/.env，之后重启 hergis.service。不要把文件内容粘贴到日志或前端。文件被原样迁移，API供应商不会自动更换。HTTP演示地址不支持浏览器麦克风录制；上传已录好的音频不受浏览器安全上下文限制，但仍需要语音模型配置。

## 升级与回滚

已有部署不要重复执行 `install.sh`；它检测到现有配置、数据或服务会直接停止。升级使用 release 目录原子切换，配置和数据不随发布包覆盖。

在开发机或服务器上构建静态二进制：

```bash
cd backend
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o hergis-server ./cmd/server
```

在服务器上创建新 release：

```bash
umask 077
previous=$(readlink -f /opt/hergis/current)
release_dir=$(mktemp -d /opt/hergis/releases/release.XXXXXX)
install -d -m 0755 "$release_dir/backend"
install -m 0755 /tmp/hergis-server "$release_dir/backend/hergis-server"
cp -a /实际源码/frontend /实际源码/knowledge_base "$release_dir/"
chmod 0755 "$release_dir"
find "$release_dir/frontend" "$release_dir/knowledge_base" -type d -exec chmod 0755 {} +
find "$release_dir/frontend" "$release_dir/knowledge_base" -type f -exec chmod 0644 {} +

next_link="/opt/hergis/current-$(basename "$release_dir")"
ln -s "$release_dir" "$next_link"
mv -Tf "$next_link" /opt/hergis/current
systemctl restart hergis.service
curl --noproxy '*' -fsS --retry 8 --retry-connrefused --retry-delay 1 http://127.0.0.1:8082/healthz
```

健康检查失败时切回上一版本：

```bash
ln -s "$previous" "$next_link"
mv -Tf "$next_link" /opt/hergis/current
systemctl restart hergis.service
```

升级后确认：

```bash
curl http://实际访问IP/healthz
systemctl is-active hergis.service nginx
journalctl -u hergis.service -n 30 --no-pager
```

`/healthz` 中 `model_configured`、`audio_configured`、`evidence_analysis_configured` 应为 `true`，`knowledge_documents` 应为 `7`。

### 备份与密钥轮换

- JSON 模式备份 `/var/lib/hergis/accounts.json`、`cases.json` 和 `uploads/`；MySQL 模式另做数据库备份。
- 轮换模型密钥：编辑 `/etc/hergis/.env`，保持 `chmod 600`，重启 `hergis.service`，再检查 `/healthz`。
- 不要把 `.env`、账号文件、案件文件放进发布包、网页目录或 Git。
- 升级前建议记录 `readlink -f /opt/hergis/current`，保留旧 release 目录，便于回滚。

### 麦克风与 HTTPS

浏览器只在安全上下文（HTTPS 或 localhost）允许 `getUserMedia`。当前 HTTP IP 演示环境可以用“选择音频”上传已录好的文件，但“录音”按钮会提示不支持；正式演示录音需要配置域名和 HTTPS，并把 `/etc/hergis/server.env` 的 `SHIELDAGENT_SECURE_COOKIES` 设为 `true`。

## 案件身份

登录页使用现有绿色配色，首次访问先创建账号。当前仅启用用户名和密码认证，无需邮件或Redis配置。账号与会话文件在 `/var/lib/hergis/accounts.json`；备份时应与案件及uploads一并保存。退出会撤销当前会话；重新登录同一账号可继续访问原调查。

旧数据保留原归属，切换服务器地址不会自动把旧 localhost Cookie 带过去。首次注册时，当前浏览器原有的匿名身份可绑定到新账号一次，保留本浏览器的旧调查；不能认领其他身份的案件。若需访问旧localhost案件，应单独规划原身份迁移。演示可在云端建立新的脱敏测试案件，本机原服务和案件仍保留。

## 文件说明

- install.sh：首次安装与健康检查。
- package.sh：本机构建私有部署归档。
- hergis.service：后端启动与进程隔离，只允许案件目录写入。
- server.env.template：服务器专用路径与允许来源。
- nginx.conf.template：前端同域访问、SSE转发、上传限制，不对外暴露私有目录和可选内部工具。
