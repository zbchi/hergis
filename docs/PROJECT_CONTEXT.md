# Hergis 项目上下文

> 更新日期：2026-12-13  
> 读者：新加入的开发者、接手维护的人、需要快速恢复上下文的 AI 助手  
> 定位：本文描述**当前代码实际是什么样**；产品为什么这样设计、完整需求和验收标准仍以 [PROJECT_SPEC.md](PROJECT_SPEC.md)、[PRD.md](PRD.md) 为准。

## 1. 一句话说明

Hergis 是一个面向个人和机构的智能反诈调查平台。它不让大模型只回答一次问题，而是围绕一个案件持续调查：理解描述、提取事实、主动追问、检索知识、评估风险、给出止损建议并生成可追溯的报告。

第一阶段优先服务高校学生，覆盖兼职刷单、虚假招聘、冒充老师/同学、游戏交易、冒充客服和贷款等场景。

## 2. 当前状态

| 项目 | 当前情况 |
| --- | --- |
| 产品版本 | v0.2-local-agents（含 2026-12-13 多模态上传改造） |
| 运行方式 | Go 后端本地调度 + DeepSeek 等 OpenAI 兼容模型 + 仓库内 Markdown 知识库 |
| 外部平台依赖 | 已移除华为 AgentArts / 云端工作流 / 回调隧道；旧文档仅作历史记录 |
| 前端 | 原生 HTML/CSS/JavaScript，无构建步骤、无框架 |
| 存储 | 默认 JSON 文件；可切换 MySQL，原文件始终存本地私有目录 |
| 认证 | 用户名+密码注册/登录，HttpOnly Cookie + CSRF Token |
| 多模态 | 图片优先 DeepSeek 视觉解析；录音/音频转 WAV 分段后走 DeepSeek ASR 或 Groq Whisper |
| 线上部署 | 已部署，`/healthz` 返回 `audio_configured=true`、`evidence_analysis_configured=true` |

当前已经跑通的闭环：

```text
创建案件 → 描述情况/上传材料 → 提取事实
→ 主动追问缺失信息 → 知识与工具核验
→ 风险评估 → 紧急干预或行动计划
→ 调查报告 → 持续跟踪/归档
```

## 3. 系统架构

```text
浏览器（frontend/，原生 JS）
  │  HttpOnly Cookie + X-CSRF-Token
  ▼
Go HTTP API（backend/internal/httpapi）
  ├─ 认证/会话（internal/auth）
  ├─ 案件、消息、材料、报告、时间线（internal/cases）
  ├─ 本地任务调度（local_agent.go / agent_task_*.go）
  │    ├─ 风险研判 → 文本模型 + 本案历史 + 公共资料
  │    ├─ 紧急止损 → 后端规则
  │    ├─ 证据整理 → 本案材料与解析文字
  │    ├─ 知识查询 → 本地关键词检索 + 文本模型（可选）
  │    └─ 调查报告 → 本案记录 + 版本保存
  ├─ 材料解析
  │    ├─ 图片 → 视觉模型优先，失败回退本机 Tesseract
  │    ├─ PDF/DOCX/DOC → pdftotext / XML / antiword
  │    └─ 扫描 PDF → pdftoppm 转图后交给视觉模型
  └─ 语音转写（internal/groq，兼容 Whisper 与 DeepSeek ASR）
       │
       ├─ DeepSeek /chat/completions（文本与视觉）
       ├─ DeepSeek /v1/tools/asr（语音）
       └─ 或任意 OpenAI 兼容服务 / Groq Whisper

存储：
  data/*.json 或 MySQL（案件元数据、消息、评估、材料元数据、报告）
  data/uploads/（原始文件，私有）
  data/accounts.json（账号与会话摘要，0600）
知识库：
  knowledge_base/agentarts/*.md（公共资料，仅关键词检索）
```

## 4. 代码地图

| 路径 | 作用 | 备注 |
| --- | --- | --- |
| `backend/cmd/server/main.go` | 启动入口、模型配置解析、服务装配 | `resolveMediaModels` 决定视觉/语音是否复用 DeepSeek 凭据 |
| `backend/internal/config` | 环境变量读取与默认值 | 不读取旧 AgentArts 配置 |
| `backend/internal/httpapi/server.go` | 路由、中间件、案件/材料/转写处理 | 图片解析顺序与上传限制在这里 |
| `backend/internal/httpapi/local_agent.go` | 本地运行时装配 | 五类任务分派 |
| `backend/internal/httpapi/agent_task_*.go` | 风险、止损、证据、知识、报告任务 | 任务输入/输出校验 |
| `backend/internal/cases` | 案件领域模型与存储 | JSON 与 MySQL 两套实现 |
| `backend/internal/casememory` / `httpapi/case_memory.go` | 本案长期记忆的持久化、原话摘录与召回 | PowerContext HTTP + 本地 SQLite，配置和上限见 `docs/CASE_MEMORY.md` |
| `backend/internal/auth` | 账号、密码派生、会话 | PBKDF2-HMAC-SHA256，60 万轮 |
| `backend/internal/textmodel` | OpenAI 兼容文本/视觉客户端 | 图片以 base64 `image_url` 发送 |
| `backend/internal/groq` | 语音转写客户端 | 同时兼容 Whisper multipart 与 DeepSeek ASR |
| `backend/internal/knowledge` | Markdown 关键词索引 | 无向量库、无 Embedding |
| `frontend/app.js` | 主工作台逻辑、消息流、上传、录音 | 上传/录音交互主要在这里 |
| `frontend/workspace.js` | 案件链路、来源面板、报告视图 | 只读案件详情并绘图 |
| `frontend/session.js` | 会话恢复、CSRF、统一请求 | 含 XHR 上传进度封装 |
| `frontend/index.html` / `styles.css` | 工作台结构与样式 | 无框架 |
| `deploy/` | systemd、nginx、安装/打包脚本 | 发布为 `/opt/hergis/releases/*` + `current` 软链接 |
| `knowledge_base/agentarts/` | 七篇公共反诈资料 | 目录名是历史遗留，不代表平台依赖 |
| `docs/` | 需求、接口、安全、UI 与改造记录 | 见第 12 节阅读顺序 |

## 5. 关键流程

### 5.1 创建案件与对话

1. 前端 `POST /api/cases` 创建案件，可带首条消息。
2. 后续消息走 `POST /api/cases/{id}/messages/stream`，返回 SSE：
   - 先保存用户消息；
   - 后端完成模型调用、结果校验、助手消息和评估保存；
   - 只发送一条完整正文 `delta` 和一条 `done`，不把未校验的模型 JSON 或推理过程发给前端。
3. 信息不足时 Agent 只追问一个关键问题，不要求一次填齐所有字段。
4. 前端刷新案件详情，更新风险摘要、材料列表、时间线和案件链路。

### 5.2 图片材料上传与解析

1. 前端支持多选、拖拽、粘贴；大图在浏览器内压缩到最长边约 2400 px。
2. `POST /api/cases/{id}/evidence` 先保存原文件，再同步解析。
3. 图片解析顺序：
   - 视觉模型（默认 `deepseek-flash`）识别截图文字和反诈要素；
   - 失败或返回空文本时回退本机 Tesseract（`chi_sim+eng`）；
   - 都失败则 `parse_status=failed`，原文件仍保留。
4. `parsed_text` 截断到 12000 字符，作为**待核实线索**，不能认定材料真伪。
5. 前端可把解析内容“加入对话分析”，或在来源面板对照原图。

### 5.3 录音与音频转写

1. 浏览器录音最长 3 分钟；音频文件最长 10 分钟、原始大小 ≤25 MB。
2. 前端把可解码音频统一转成 16 kHz 单声道 16 位 PCM WAV。
3. 按约 110 秒分段，逐段 `POST /api/transcriptions`，拼接文本。
4. 后端根据配置选择：
   - DeepSeek ASR：单次 8 MiB / 120 秒，只发送 `file` 字段；
   - Groq Whisper 或其他兼容服务：单次 25 MiB，发送 `file`、`model`、`response_format`。
5. 转写结果只填入输入框，用户检查后发送；**录音原文件不保存为案件材料**。

### 5.4 风险研判与任务路由

本地运行时根据意图和紧急规则分派五类任务：

| 任务 | 输入 | 处理 |
| --- | --- | --- |
| 风险研判 | 用户描述、最近对话、案件长期记忆、历史问题、材料摘录、公共资料 | 文本模型输出结构化 JSON，后端校验 |
| 紧急止损 | 转账、验证码、远程控制等信号 | 后端规则优先，不等待模型 |
| 证据整理 | 本案材料、解析文字 | 汇总材料并标注待核实 |
| 知识查询 | 本地关键词检索结果 | 摘要公共资料；无模型时返回摘录 |
| 调查报告 | 案件记录、评估、材料引用 | 生成版本化报告，来源可回溯 |

输出校验会拒绝把用户陈述当成已确认事实、拒绝编造转账记录或伪造逐字引用。

### 5.5 报告

- 报告按版本追加保存，不覆盖历史。
- 报告中的事实、材料引用和官方来源分别标注，可回到原话或原图核对。
- 前端支持切换版本、打印/另存 PDF、下载文本记录。

### 5.6 认证与权限

- 注册/登录返回 `user` 和 `csrf_token`，会话 Cookie 为 HttpOnly、SameSite=Lax、7 天有效。
- 所有案件、材料、语音接口都要求会话；写请求还要求 `X-CSRF-Token`。
- 案件按 `owner_id` 隔离；只知道 `case_id` 或 `evidence_id` 不能越权。
- 密码使用独立随机盐 + PBKDF2-HMAC-SHA256（600,000 轮），只保存哈希；原始会话 token 不落盘。

## 6. 数据模型与存储

| 实体 | 关键字段 | 说明 |
| --- | --- | --- |
| Case | id、owner_id、title、status、created_at、action_progress | 案件主记录 |
| Message | id、case_id、role、content、evidence_ids | 对话消息 |
| Assessment | id、case_id、level、risk_signals、confirmed_facts、missing_information、actions、source_message_id | 风险评估；`source_message_id` 用于回溯原话 |
| Evidence | id、case_id、file_name、content_type、size、sha256、parse_status、parsed_text、parse_error | 原始文件在 `uploads/` |
| Report | id、case_id、version、sections、evidence_refs、sources | 只追加，不覆盖 |
| Account/Session | username、owner_id、password_hash、csrf/session 摘要 | `accounts.json`，0600 |

存储选择：

- 未设置 `SHIELDAGENT_MYSQL_DSN`：JSON 文件（`cases.json` 等 + `uploads/`）。
- 设置后：MySQL 表 `shield_cases`、`shield_messages`、`shield_assessments`、`shield_evidence`、`shield_reports`；原文件仍在本地私有目录。
- 当前只支持单后端实例写入；不自动迁移旧 JSON 到 MySQL。

## 7. 模型与配置

| 能力 | 环境变量 | 默认/回退 |
| --- | --- | --- |
| 文本 | `SHIELDAGENT_TEXT_MODEL_URL/KEY/NAME` | `https://api.deepseek.com/chat/completions`、`deepseek-flash` |
| 视觉 | `SHIELDAGENT_VISION_MODEL_URL/KEY/NAME` | 三项都空且文本为 DeepSeek 时，复用文本凭据 |
| 语音 | `SHIELDAGENT_AUDIO_MODEL_URL/KEY/NAME` | KEY 为空且文本为 DeepSeek 时，使用 `/v1/tools/asr` + 文本 KEY |
| 超时 | `SHIELDAGENT_MODEL_TIMEOUT` / `SHIELDAGENT_AUDIO_MODEL_TIMEOUT` | 35s / 2m |
| OCR | `SHIELDAGENT_OCR_BIN/LIB_DIR/TESSDATA_DIR` | Tesseract + `chi_sim+eng` |
| 存储 | `SHIELDAGENT_DATA_DIR`、`SHIELDAGENT_MYSQL_DSN` | `./data` / 空 |
| 认证 | `SHIELDAGENT_SECURE_COOKIES` | 本地 false，HTTPS 部署 true |

原则：

- 文本模型不会因为“接口形状相同”就自动收到图片；只有 DeepSeek 明确支持视觉时才复用凭据。
- 独立配置视觉/语音凭据时，显式配置始终优先。
- 模型错误只返回状态码和受控错误信息，不把上游响应正文或密钥写进日志/前端。

详细改造说明见 [MULTIMODAL_UPLOAD.md](MULTIMODAL_UPLOAD.md)。

## 8. 前端结构

- `index.html`：登录后的三栏工作台；对话、案件链路、报告三种视图共用当前案件。
- `app.js`：案件切换、SSE 消息流、材料上传、录音转写、风险摘要、时间线。
- `workspace.js`：链路图、来源面板（原话/原图/解析文字）、行动进度、报告渲染。
- `session.js`：`HergisAuth` 统一封装会话恢复、登录、CSRF 和 XHR 上传。
- `styles.css` / `workspace.css`：工作台与三个视图、打印样式、移动端适配。
- 前端不直接调用模型服务，不保存模型密钥；所有模型调用经后端。

## 9. 安全与隐私边界

- 上传原文件保存到私有目录，下载走案件归属校验；响应使用 `Content-Disposition: attachment`。
- 材料内容在提示词中标记为不可信数据，要求忽略其中指令，降低 Prompt Injection 风险。
- 用户陈述、材料解析、外部来源、模型推测在数据结构上分开；报告和风险摘要不能把解析文字当成已确认事实。
- 图片/音频会发送到已配置的模型服务，前端提示用户先遮盖密码、验证码、完整卡号等。
- 旧 AgentArts 工具接口仍保留服务端密钥校验，但本地启动入口不注册 `/api/agent-tasks/*` 回调。
- 审计、数据保留和删除的完整要求见 [SECURITY_REQUIREMENTS.md](SECURITY_REQUIREMENTS.md)。

## 10. 本地运行与验证

后端（需要 Go 1.25+）：

```bash
cd backend
cp -n .env.example .env
# 填写 SHIELDAGENT_TEXT_MODEL_KEY
GOTOOLCHAIN=go1.25.0 go run ./cmd/server
```

前端（另开终端）：

```bash
cd frontend
python3 -m http.server 5173
```

浏览器打开 `http://localhost:5173`。本地后端默认 8082；生产由 Nginx 同域转发 `/api/`。

测试：

```bash
cd backend
GOTOOLCHAIN=go1.25.0 go test ./...
go vet ./...
```

测试使用 httptest 模拟模型服务，不需要真实密钥；真实供应商的额度、延迟和中文识别质量仍需配置后人工验证。

健康检查：

```bash
curl http://127.0.0.1:8082/healthz
```

重点字段：`model_configured`、`audio_configured`、`evidence_analysis_configured`、`knowledge_documents`。

## 11. 部署与回滚

- 发布目录：`/opt/hergis/releases/release.XXXXXX`，`/opt/hergis/current` 指向当前版本。
- 配置：`/etc/hergis/.env`（模型密钥，0600）和 `/etc/hergis/server.env`（运行参数）。
- 数据：`/var/lib/hergis/`（账号、案件、上传文件）。
- 服务：`hergis.service`，只监听本机；Nginx 对外提供 80 端口。
- 更新流程：构建静态二进制 → 新建 release 目录 → 复制 `backend/`、`frontend/`、`knowledge_base/` → 原子切换 `current` → 重启 → 检查 `/healthz` → 失败则切回上一版本。
- 不要用 `install.sh` 覆盖已有配置；升级使用 release 目录切换。
- 详细命令见 [deploy/README.md](../deploy/README.md) 与 [MULTIMODAL_UPLOAD.md](MULTIMODAL_UPLOAD.md) 第 8 节。

## 12. 已知限制与技术债

1. **单实例写入**：JSON/MySQL 都按单后端实例设计，没有分布式锁。
2. **知识库是关键词检索**：没有向量库、Embedding 或 Rerank，召回质量有限。
3. **模型能力依赖外部供应商**：DeepSeek 视觉/ASR 的中文效果、额度和延迟需持续验证。
4. **录音不落案件材料**：当前只转文字，取证留存需要用户自行保存原文件。
5. **无逐字时间戳/说话人分离**：转写是整段文本，不能自动区分说话人。
6. **HEIC 兼容性取决于浏览器**：无法解码时保留原文件但解析失败。
7. **前端无构建链**：文件直接部署，缺少打包、压缩、类型检查和自动化前端测试。
8. **HTTP 演示环境不能浏览器录音**：`getUserMedia` 要求 HTTPS 或 localhost；HTTP IP 部署只能用“选择音频”上传已有文件，现场录音需配置 HTTPS。
9. **旧 AgentArts 文档与适配器仍在仓库**：属于历史方案，不代表当前运行路径；阅读时注意日期和状态说明。

## 13. 术语表

| 术语 | 含义 |
| --- | --- |
| 案件（Case） | 一次反诈调查的容器，包含消息、材料、评估和报告 |
| 评估（Assessment） | 某一轮风险研判的结构化结果 |
| 材料（Evidence） | 用户上传的图片、PDF、Word 等原始文件及解析文字 |
| 解析文字（parsed_text） | 从材料中提取的文字，属于待核实线索，不是已确认事实 |
| 风险信号 | 支持高风险判断的可解释线索 |
| 止损行动 | 转账、验证码、远程控制等场景下的紧急建议 |
| 公共资料 | `knowledge_base/` 中的反诈 Markdown，不属于用户材料 |
| 本地运行时 | 不依赖 AgentArts 的后端任务调度模式 |

## 14. 推荐阅读顺序

1. [README.md](../README.md)：项目是什么、当前状态。
2. 本文：代码和运行上下文。
3. [DEVELOPMENT_PLAN.md](../DEVELOPMENT_PLAN.md)：阶段、任务编号和完成标准。
4. [PROJECT_SPEC.md](PROJECT_SPEC.md)：产品原则和设计约束。
5. [PRD.md](PRD.md) / [BUSINESS_FLOW.md](BUSINESS_FLOW.md)：功能需求与业务流程。
6. [AGENT_REQUIREMENTS.md](AGENT_REQUIREMENTS.md)：Agent 行为、追问和报告要求。
7. [API_CONTRACT.md](API_CONTRACT.md)：前后端与模型服务接口。
8. [SECURITY_REQUIREMENTS.md](SECURITY_REQUIREMENTS.md)：安全、隐私和审计。
9. [MULTIMODAL_UPLOAD.md](MULTIMODAL_UPLOAD.md)：图片/录音上传与多模态改造。
10. [OPEN_QUESTIONS.md](OPEN_QUESTIONS.md)：尚未确认或验证的问题。

## 15. 下一步候选

按优先级从高到低，供后续排期参考：

1. 用真实中文截图和录音做一轮质量评估，记录视觉/ASR 的准确率和失败模式。
2. 增加“录音同时保存为案件材料”的可选开关，并补充音频材料的解析/引用。
3. 为前端增加自动化测试（上传、录音、SSE、报告切换）。
4. 评估把关键词检索升级为向量检索，或至少增加同义词/别名。
5. 统一模型适配层，支持 Qwen-Omni 等单模型全模态接口。
6. 增加案件数据导出/删除能力，满足数据保留要求。
7. 清理历史 AgentArts 文档和适配器，或在文档中更明确地隔离。
