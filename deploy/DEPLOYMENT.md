# Hergis 云端部署记录

部署日期：2026-12-02（北京时间）。

- 服务器：Ubuntu 24.04，Linux x86_64，约4GB内存。
- 公网访问地址：`http://47.96.139.76`。
- 内网地址：`10.10.1.219`。
- 应用：`/opt/hergis/current`，由 `hergis` 系统用户运行。
- 模型配置：`/etc/hergis/.env`，服务器路径覆盖配置：`/etc/hergis/server.env`。
- 案件与上传材料：`/var/lib/hergis`。
- Nginx 站点：`/etc/nginx/sites-available/hergis`。
- 服务：`hergis.service`、`nginx.service`，均已启动并启用开机自启。
- SSH 登录：`root`，端口22；本机部署密钥位于 `/home/zgyx/.ssh/hergis-deploy.scyIS9/id_ed25519`，私钥不进入项目和部署包。

已验证服务器内部健康检查、7份知识库文档、真实文本模型调用，以及经SSH隧道访问的浏览器建案、引用、刷新恢复、应急回复、链路原文查看和报告生成。私有文件、内部工具接口及跨身份案件访问均受限。

ECS安全组放行入方向TCP 80后，已于2026-12-02确认公网首页与 `/healthz` 均返回HTTP 200，模型配置与7份知识库文档正常加载。访问 `http://47.96.139.76` 即可使用；HTTP默认端口为80，无需显式填写。后端8082仅监听服务器本机，由Nginx转发API请求。

迁移时核验了案件JSON快照一致性。本机原服务继续保留；迁移后两端数据各自保存，不会自动同步。原localhost浏览器Cookie不会自动迁移，旧案件文件和原归属仍保留。云端检查所建案件仅含演示数据。

## 登录功能更新（2026-12-02）

已上线绿色风格的登录与注册页：`http://47.96.139.76/login.html`。未登录打开首页会转到登录页；首次点击“创建账号”，使用用户名和密码即可注册，无需邮件或Redis配置。支持退出、刷新恢复会话、同一账号重新登录后继续调查；案件和模型接口均需认证，写请求校验CSRF。

账号及会话摘要保存在 `/var/lib/hergis/accounts.json`，由服务用户写入，备份时与案件及上传文件一起保留。首次注册可绑定当前浏览器原有匿名身份一次，保留这个身份的旧调查；不能认领其他身份或旧localhost浏览器的案件。

登录功能版本：`/opt/hergis/releases/release.72CkIF`。迁移初版保留于 `/opt/hergis/releases/release.nGcwiw`；更新前案件快照与运行包在 `/root/hergis-auth-update.eCZIn8`。更新没有替换 `/etc/hergis` 配置或 `/var/lib/hergis` 数据。发布过程中修正了解压目录权限，当前服务已正常运行。

后端检查及浏览器的注册、密码错误提示、建案、应急回复、退出撤销会话、重新登录恢复案件和刷新恢复已通过。桌面与手机布局已检查；公网登录页返回200，未认证案件请求返回401，模型和7份知识库健康状态正常。

## 追问体验更新（2026-12-02）

追问体验版本：`/opt/hergis/releases/release.pr5nhO`，上一版本：`/opt/hergis/releases/release.72CkIF`。更新前快照与运行包：`/root/hergis-followup-update.YK1mxB`。账号、案件和模型配置继续沿用，前端版本为hergis-7。

风险咨询改为可选追问，每轮最多一句，确实影响当前建议时才问，正文和问题一起保存。去掉独立问卷卡片和右侧重复问题，旧记录仅把第一条追问接在正文末尾。模型使用带角色的近期对话及上轮问题，以衔接简短回答；历史助手文本不作为事实。屏幕共享应急回复不再一边要求停止，一边机械询问是否仍在共享。

后端检查、真实模型两轮对话和浏览器刷新恢复已通过；公网新版资源、健康检查和未登录案件拦截正常。

## 最近调查标题更新（2026-12-02）

当前版本：`/opt/hergis/releases/release.f8MK6b`，上一版本：`/opt/hergis/releases/release.pr5nhO`。更新前快照与运行包：`/root/hergis-title-update.Pb2u6U`。前端版本hergis-8，账号、案件、上传文件和模型配置继续沿用。

默认案件标题随首条用户消息保存为简短摘录，不调用模型；长标题截断且侧栏最多显示两行，连续6位及以上数字隐藏。旧默认名称在读取时使用第一条消息生成显示标题，保留历史更新时间。手动名称和后续聊天互不覆盖；模型分析失败也会刷新已保存的消息标题。

后端检查和浏览器建案、模型失败后的标题刷新、顶部与侧栏同步、刷新恢复和手动名称保护均通过；公网hergis-8资源与健康检查正常。

## 先了解再判断的咨询流程（2026-12-02）

本次版本：`/opt/hergis/releases/release.pVoXRp`，上一版本：`/opt/hergis/releases/release.f8MK6b`。更新前快照与发布包：`/root/hergis-clarify-update.zm2RPY`。app.js资源版本hergis-9，沿用服务器原有配置、账号、案件及上传文件；本机后端也已更新。

咨询先结合上下文判断情况是否清楚。信息不足时每轮了解一个关键点，澄清轮不保存风险等级或整套行动方案；信息足够后解释目前判断、建议做什么及暂时不要做什么，不要求固定问满几轮。紧急场景仍先止损，科普与致谢不强制追问。校验可以使用近期用户陈述，助手的问题不作为事实。

后端全量检查、前端语法检查和真实DeepSeek的逐步澄清、完整描述直接建议、致谢、记录保存与屏幕共享场景均通过。公网健康接口、新资源和未登录案件拦截已核验，临时验证服务已关闭。

运维命令（服务器终端执行）：

```bash
systemctl status hergis.service nginx --no-pager
journalctl -u hergis.service -n 50 --no-pager
curl -fsS -H 'Host: 47.96.139.76' http://127.0.0.1/healthz
# 修改模型配置后执行：
systemctl restart hergis.service
```

首次安装脚本不会覆盖现有部署，不要用它执行升级。不要公开模型配置、私钥或包含配置与案件的迁移归档。

## 案件长期记忆（2026-12-19）

当前运行版本：`/opt/hergis/releases/release.memory.JXcnsv`；更新前版本：`/opt/hergis/releases/release.pxutJr`。服务器源码同步在 `/root/hergis-source-20261202`，本地工作副本为 `/home/zgyx/hergis`。更新前配置、案件和账号文件及源码快照位于 `/root/hergis-memory-update.coPUkY`；旧 release 保留用于回滚。

新增 `hergis-memory.service`，运行 PowerContext 1.6.3，仅监听 `127.0.0.1:18083`。SQLite 位于 `/var/lib/hergis-memory/runtime.db`，目录0700、数据库0600；配置在 `/etc/hergis/powercontext.env`。后端的 `SHIELDAGENT_MEMORY_URL` 已启用；记忆服务无生成模型或 Embedding 配置。

普通咨询补入带原消息来源的早期关键原话，保留最新更正和简短回答的提问语境；旧案件在下次普通咨询时补建。具体提取、召回上限和停用方法见 `docs/CASE_MEMORY.md`。

已通过后端全量测试、竞态检测、真实 SQLite 跨进程恢复，以及合成350轮历史的首轮信息保留用例。真实模型验收以合成40轮历史后回忆金额和城市、加入更正再合成40轮历史后采用新信息，合计每次验收两次真实模型调用。服务器使用隔离数据完成账号登录、咨询、消息保存和记忆写入验证后切换；三个线上服务正常，`/healthz` 的 `memory_configured` 为true。
