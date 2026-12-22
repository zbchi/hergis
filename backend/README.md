# Hergis Go 后端

自 2026-12-01 起，正式启动入口使用本地任务调度、DeepSeek 等兼容模型接口和本地公共知识库，不依赖华为 AgentArts、云端工作流或回调隧道。

```text
浏览器 → Go 案件 API → 本地任务分派
                       ├─ 风险研判 → 文本模型 + 本案历史 + 公共资料
                       ├─ 紧急止损 → 后端规则
                       ├─ 证据整理 → 本案私有材料
                       ├─ 知识查询 → 本地检索 + 文本模型（可选）
                       └─ 调查报告 → 本案记录 + 版本保存
```

## 启动

需要 Go 1.25 或更新版本。在 backend 目录复制配置（已有 .env 时直接编辑）：

```bash
cp -n .env.example .env
```

文本调查填写：

```dotenv
SHIELDAGENT_TEXT_MODEL_URL=https://api.deepseek.com/chat/completions
SHIELDAGENT_TEXT_MODEL_KEY=你的DeepSeek密钥
SHIELDAGENT_TEXT_MODEL_NAME=deepseek-flash
```

URL 必须包含完整的 /chat/completions 路径；接入其他兼容服务时，分别修改地址、密钥和模型名。文本任务要求模型支持 system/user 消息和 JSON 对象输出。DeepSeek 调用关闭 thinking，以适配结构化任务的 35 秒超时。

```bash
GOTOOLCHAIN=go1.25.0 go run ./cmd/server
```

默认端口 8080；本机 .env 使用 8082，以避开已有服务。本地 localhost:5173 预览自动连接该端口；云部署使用 Nginx 同域转发，见 [Ubuntu演示部署](../deploy/README.md)。

```bash
curl http://localhost:8082/healthz
```

典型返回：

```json
{"status":"ok","agent_runtime":"local","model_configured":false,"knowledge_documents":7,"audio_configured":false,"evidence_analysis_configured":false}
```

model_configured 仅表示地址、密钥、模型名齐全，不代表上游鉴权与额度已经验证。没有文本密钥时仍可管理案件、检索公共资料、整理证据、获得规则止损建议和生成记录型报告；开放式风险研判返回 MODEL_NOT_CONFIGURED。

## 知识库

SHIELDAGENT_KNOWLEDGE_DIR 默认指向 ../knowledge_base/agentarts。这个历史目录名不代表平台依赖。启动时读取 Markdown，跳过 README，建立本地关键词索引，按标题和正文匹配检索前三份资料。新增或修改资料后重启后端。

这是一套关键词检索基线，不使用向量数据库、Embedding 或 Rerank。资料片段作为一般参考提供给文本模型；用户材料始终留在私有案件存储。可点击来源只接受 internal/httpapi/official_sources.json 中核对过的来源编号，不能直接信任模型生成的链接。没有文本密钥时，知识查询返回检索到的资料摘录。

## 图片、文档与语音

- 图片优先交给视觉模型解析截图中的文字和反诈要素，失败后再回退本机 Tesseract（需 chi_sim 和 eng）。视觉模型通过 SHIELDAGENT_VISION_MODEL_URL、KEY、NAME 配置；三者都留空且文本地址为 api.deepseek.com 时，自动复用文本模型凭据（deepseek-flash 原生支持图片输入）。文本模型不会自动收到图片请求，除非它就是 DeepSeek 视觉模型。
- PDF、DOCX、DOC 先提取文字；配置文本模型后可整理材料。PDF 需 Poppler 的 pdftotext；扫描 PDF 转图需 pdftoppm 和视觉模型；旧 DOC 需 antiword。解析失败仍保留原文件。
- 录音识别使用 SHIELDAGENT_AUDIO_MODEL_URL、KEY、NAME。默认服务为 Groq Whisper，也可换成支持相同 multipart 协议的服务。语音密钥为空且文本模型为 DeepSeek 时，自动使用 DeepSeek /v1/tools/asr 和文本密钥；该接口只收 16 位 PCM WAV 或 Ogg Opus，单次最长 120 秒、最大 8 MB，因此前端会先把浏览器可解码的音频转成 16 kHz 单声道 WAV，并按 110 秒分段上传。旧 GROQ_API_KEY、GROQ_API_URL 仅作为语音配置的兼容回退。
- 材料原文可能发送给对应模型服务；请使用脱敏材料。

## 案件、权限与存储

正式入口需要账号登录，首次访问在登录页创建用户名和密码即可，无需配置邮件或 Redis。密码使用独立随机盐和 PBKDF2-HMAC-SHA256（600000轮）派生，账号和会话摘要保存在私有的 data/accounts.json，文件权限0600。会话使用7天有效的 HttpOnly、SameSite=Lax Cookie；退出会撤销服务端会话，重启后会话仍有效。密码和会话原始值不写入数据文件，前端不在 localStorage 保存登录令牌。

同一账号在不同浏览器登录可访问同一组案件。首次注册可凭该浏览器原有匿名Cookie保留其旧案件归属，且同一个匿名身份只能被一个账号绑定。其他浏览器或旧localhost的Cookie不会自动迁入当前账号；原案件文件继续保留。历史测试构造函数保留匿名模式，生产main入口始终启用账号认证。

所有案件、聊天及语音接口需要会话；写请求另需 X-CSRF-Token（由登录、注册、/api/auth/me 返回），前端统一携带。密码认证有IP和用户名限流。登录支持英文字母、数字、下划线组成的3–32位用户名，注册密码至少8个字符、最多128字节。本地前后端都使用 localhost，SHIELDAGENT_SECURE_COOKIES=false；正式 HTTPS 部署设为 true。

默认使用 data/cases.json 保存元数据，原文件放 data/uploads。设置 SHIELDAGENT_MYSQL_DSN 后改用 MySQL，启动时建立 shield_cases、shield_messages、shield_assessments、shield_evidence、shield_reports 表；上传原文件仍在私有目录中。不自动导入旧 JSON；当前只支持一个后端实例写入同一数据库。

## 接口

- POST /api/auth/register、/api/auth/login：JSON username、password，返回 user 与 csrf_token，并签发会话Cookie。
- GET /api/auth/me；POST /api/auth/logout（需会话与CSRF）。
- GET /healthz；POST /api/chat（无案件的单轮兼容接口，session_id 不建立持久对话）。
- POST、GET /api/cases；GET、PATCH /api/cases/{id}。
- GET、POST /api/cases/{id}/messages；POST /api/cases/{id}/messages/stream。
- POST、GET /api/cases/{id}/evidence；GET /api/cases/{id}/evidence/{evidence_id} 及 /file。
- GET /api/cases/{id}/timeline、/reports、/reports/{report_id}。
- PATCH /api/cases/{id}/actions，保存或撤销本案建议行动的完成勾选。
- POST /api/transcriptions。

案件接口验证归属。消息流接口在结果校验、助手消息及评估保存完成后发送一条 delta 和一条 done，不把未验证的模型 JSON、推理或伪造的逐字输出发送给前端。开始前的错误使用 JSON 和实际 HTTP 状态。

风险咨询先结合最近10条带角色的本案对话判断信息是否清楚，并补入上一轮问题，便于理解“没有”“还没”等简短回答；历史助手文本仅用于问答衔接，不能当作事实。启用 `SHIELDAGENT_MEMORY_URL` 后，还会从本地 PowerContext SQLite 记忆库补入较早的关键用户原话，带原消息编号和时间，最新更正优先；配置、容量和部署见 [案件长期记忆](../docs/CASE_MEMORY.md)。信息不足时逐轮补问一个关键问题，澄清轮不写入风险等级、风险信号或行动方案；信息足够后说明目前判断、建议做什么及暂时不要做什么，不要求问齐固定字段。追问随正文保存，不单独展示问卷；紧急风险先止损，科普问题直接回答，确认或致谢不强制追问。输出校验可参考近期及召回的用户陈述，本轮更正优先。

案件详情额外返回 events（用户陈述节点及原消息引用）、action_items（最近风险建议及完成状态）。新评估保存 source_message_id，供前端追溯本轮原话；历史评估不补造关联。用户勾选仅写入案件 action_progress，不修改风险评估。JSON 与 MySQL payload 均兼容这些新增字段，无需修改表结构。

默认案件名称在保存首条用户消息时替换为消息的简短摘录（最多28字后加省略号，隐藏连续6位及以上数字），不增加模型调用。旧默认名称在列表和详情读取时根据首条消息显示，不改写旧记录或更新时间；空案件继续使用默认名。手动重命名会保存title_edited标记，后续聊天不覆盖名称。

模型错误：503 MODEL_NOT_CONFIGURED、502 MODEL_AUTH_FAILED、503 MODEL_RATE_LIMITED、504 MODEL_TIMEOUT、502 MODEL_ERROR / MODEL_INVALID_RESPONSE。用户消息在调用模型前保存，失败不会丢失原话或材料。

可选 /api/tools/* 接口仍保留服务端密钥和短期案件凭据验证；本地任务调用不经过这些 HTTP 接口。正式入口不注册旧 /api/agent-tasks/* 回调，也不读取 AGENTARTS_*、SHIELDAGENT_MULTI_AGENT_MODE、SHIELDAGENT_BRIDGE_ADDR。历史 AgentArts 适配器和测试保留作回归参考，不作为当前启动路径。

## 验证

```bash
GOTOOLCHAIN=go1.25.0 go test ./...
```

模型服务由 httptest 模拟，测试不需要真实密钥。覆盖直接模型协议、本案历史隔离、SSE 保存语义、公共知识检索、紧急分派、跨轮证据、报告版本、错误处理和独立视觉凭据。真实供应商的额度、延迟和输出质量仍需配置后验证。
