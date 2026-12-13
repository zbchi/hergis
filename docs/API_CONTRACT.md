# Hergis 公共接口契约

本文档是 Hergis 前端、Go 后端和模型服务之间的公共接口约定。

三位队员开发前必须先阅读本文档。接口路径、字段名称和字段含义发生变化时，必须先修改本文档，再修改代码。

本文档不包含任何 API Key 或其他敏感配置。

多任务、跨轮证据引用和报告字段详见 [MULTI_AGENT_DATA_CONTRACT.md](MULTI_AGENT_DATA_CONTRACT.md)。自 2026-12-01 起，运行入口使用后端本地任务调度、DeepSeek 等兼容模型接口和本地公共知识库。旧平台桥接字段仅保留作历史参考，不作为新接口的输入；`/api/chat` 继续兼容。

## 调查可视化新增字段（2026-12-02）

`GET /api/cases/{case_id}` 追加以下字段，原有字段不变：

| 字段 | 含义 |
| --- | --- |
| `events` | 本案用户陈述的节点列表；每项包含 `id`、`title`、`text`、`created_at`、`source_ref: {type: "user_message", id: "原消息编号"}`。跳过助手回复、提问及报告控制消息。按系统记录顺序展示，不表示独立核验或因果。 |
| `action_items` | 最近风险评估建议的行动列表；每项含 `id`、`title`、`completed`、可选 `completed_at`。相同文字共用稳定编号。 |
| `case.action_progress` | 可选对象，记录行动编号到用户勾选完成时间的映射。 |
| `latest_assessment.source_message_id` / `latest_risk_assessment.source_message_id` | 新评估对应的用户消息编号。历史评估允许省略，前端不得猜测引用。 |

`PATCH /api/cases/{case_id}/actions` 使用与其他案件接口相同的匿名身份 Cookie 和归属验证。请求：

```json
{"action_id":"从action_items读取的编号","completed":true}
```

成功返回 `200 {"case": {...}, "action_items": [...]}`。`completed: false` 撤销勾选；勾选不修改风险等级，不表示银行、警方已受理或风险已解除。省略完成状态或格式错误返回 `400 INVALID_REQUEST`，非当前建议的行动返回 `400 ACTION_NOT_FOUND`，不属于当前身份的案件返回 `404 CASE_NOT_FOUND`。状态写入 JSON / MySQL 案件 payload，刷新及重启后保留。

报告视图复用现有 `/reports` 版本接口，前端通过案件消息发送“生成报告”创建新版本。打印和另存 PDF 由浏览器完成，文本下载包含报告原有来源编号与引用材料目录，不打包原文件。原材料仍通过带归属验证的 `/evidence/{evidence_id}/file` 获取。

## 1. 接口边界

Hergis 的调用链路如下：

```text
浏览器前端
    ↓ Hergis HTTP API
Go 后端
    ↓ 本地任务分派、案件上下文和公共知识检索
风险研判 / 紧急止损 / 证据整理 / 知识查询 / 调查报告
    ↓ 按需直接调用兼容模型 API
    ↓
Go 后端整理结果
    ↓
浏览器前端展示
```

职责划分：

| 模块 | 负责内容 |
|---|---|
| 前端 | 页面展示、用户输入、文件选择、调用 Hergis 后端接口 |
| Go 后端 | 案件、消息、证据和风险记录；本地任务分派、知识检索、直接模型调用及统一错误处理 |
| 模型服务 | 根据本案允许发送的上下文生成文本分析；视觉和语音分别配置 |

前端禁止直接调用模型供应商。所有 API Key 只能保存在 Go 后端运行环境中。

## 2. 接口基础约定

### 2.1 基础地址

本地开发环境：

```text
http://localhost:8080
```

生产或比赛演示环境的地址由部署环境决定，前端不能把生产地址写死在业务代码中。

### 2.2 请求格式

除文件上传外，所有请求体均使用以下媒体类型；除文件上传和第 4.5.1 节的流式响应外，所有响应体也使用此媒体类型：

```http
Content-Type: application/json
```

字符编码统一为 UTF-8。

第 4.5.1 节的请求体仍为 JSON，成功响应改用 `text/event-stream; charset=utf-8`。该接口是待实现的新增契约，当前前后端尚未提供它。

### 2.3 ID 格式

案件 ID、消息 ID、证据 ID 和会话 ID 都是字符串。

前端不得根据 ID 的具体生成规则编写业务逻辑。

### 2.4 时间格式

时间统一使用 ISO 8601 格式，并带时区，例如：

```text
2026-11-09T12:30:00+08:00
```

## 3. 当前已经存在的接口

以下接口属于第一阶段接口，第二阶段不能随意删除或改变含义。

### 3.1 健康检查

```http
GET /healthz
```

成功响应：

```json
{
  "status": "ok",
  "agent_runtime": "local",
  "model_configured": true,
  "knowledge_documents": 7,
  "audio_configured": false,
  "evidence_analysis_configured": true
}
```

字段说明：

| 字段 | 类型 | 说明 |
|---|---|---|
| status | string | 后端状态，正常时为 `ok` |
| agent_runtime | string | 当前为 local，本地五类任务调度 |
| model_configured | boolean | 文本地址、密钥和模型名是否齐全，不代表已验证上游鉴权和额度 |
| knowledge_documents | integer | 启动时读取的本地公共 Markdown 文档数 |
| audio_configured | boolean | 是否填写语音模型凭据 |
| evidence_analysis_configured | boolean | 是否配置可用于材料整理的文本或视觉模型；图片优先交给视觉模型，失败后回退本机 OCR |

### 3.2 兼容聊天接口

```http
POST /api/chat
```

请求体：

```json
{
  "message": "有人让我做兼职刷单，后来要求我充值500元。",
  "session_id": "web-demo-session-001"
}
```

字段说明：

| 字段 | 必填 | 类型 | 说明 |
|---|---:|---|---|
| message | 是 | string | 用户输入，不能为空 |
| session_id | 否 | string | 会话标识，不传时由后端生成 |

成功响应：

```json
{
  "session_id": "web-demo-session-001",
  "reply": "本地任务返回的分析结果"
}
```

该接口用于兼容旧页面和测试工具，是不绑定案件的单轮接口；session_id 仅作标识，不建立模型侧持久会话。多轮调查和证据取回应使用案件接口。

## 4. 第二阶段案件接口

以下接口是第二阶段的公共接口契约。

### 4.1 创建案件

```http
POST /api/cases
```

请求体：

```json
{
  "title": "兼职刷单调查",
  "initial_message": "有人邀请我做兼职刷单，先返了20元，后来让我充值500元。"
}
```

字段说明：

| 字段 | 必填 | 类型 | 说明 |
|---|---:|---|---|
| title | 否 | string | 案件名称，不传时由后端生成 |
| initial_message | 否 | string | 创建案件时的初始描述 |

成功响应：

```json
{
  "case": {
    "id": "case-001",
    "title": "兼职刷单调查",
    "status": "investigating",
    "risk_level": null,
    "created_at": "2026-11-09T12:30:00+08:00",
    "updated_at": "2026-11-09T12:30:00+08:00"
  }
}
```

### 4.2 更新案件名称

```http
PATCH /api/cases/{case_id}
Content-Type: application/json
```

请求体：`{"title":"兼职刷单调查"}`。案件名称必填，最多 120 个字符。成功时返回更新后的 `case`；案件不存在时返回 `404 CASE_NOT_FOUND`。

### 4.3 获取案件列表

```http
GET /api/cases
```

成功响应：

```json
{
  "items": [
    {
      "id": "case-001",
      "title": "兼职刷单调查",
      "status": "investigating",
      "risk_level": "high",
      "updated_at": "2026-11-09T12:35:00+08:00"
    }
  ]
}
```

### 4.4 获取案件详情

```http
GET /api/cases/{case_id}
```

成功响应：

```json
{
  "case": {
    "id": "case-001",
    "title": "兼职刷单调查",
    "status": "investigating",
    "risk_level": "high",
    "created_at": "2026-11-09T12:30:00+08:00",
    "updated_at": "2026-11-09T12:35:00+08:00"
  },
  "messages": [
    {
      "id": "message-001",
      "case_id": "case-001",
      "role": "user",
      "content": "有人让我做兼职刷单，先返了我20元，现在让我充值500元。我还没充。",
      "created_at": "2026-11-09T12:30:00+08:00"
    }
  ],
  "evidence": [],
  "latest_assessment": {
    "risk_level": "high",
    "risk_signals": ["以兼职刷单为名先返小额款", "随后要求充值"],
    "confirmed_facts": ["有人让我做兼职刷单", "先返了我20元", "现在让我充值500元", "我还没充"],
    "missing_information": ["用户如何接触到这份兼职信息"],
    "next_questions": ["你是怎么接触到这份兼职信息的？"],
    "actions": ["不要支付这笔500元"],
    "response_type": "risk_assessment",
    "transfer_status": "unpaid_this_payment"
  },
  "latest_risk_assessment": {
    "risk_level": "high",
    "response_type": "risk_assessment"
  }
}
```

上例只演示关键字段；实际 `latest_assessment` 与 `latest_risk_assessment` 均为完整评估对象，案件无对应评估时为 `null`。知识问答、证据整理等非风险回答不会清除 `latest_risk_assessment`。

### 4.5 向案件发送调查消息

```http
POST /api/cases/{case_id}/messages
```

请求体：

```json
{
  "message": "有人让我做兼职刷单，先返了我20元，现在让我充值500元。我还没充。",
  "evidence_ids": []
}
```

`message` 必填，`evidence_ids` 可选且最多 10 条，必须属于当前案件；不传表示本轮不新增证据关联。session_id 仅作兼容，后端从当前 case_id 读取历史，不同案件不会共享模型上下文。稍后要求“整理之前上传的证据”时，仅向同一案件发送新消息，**不需要重新上传，也不需要重传旧 evidence_ids**。

成功响应：

```json
{
  "case_id": "case-001",
  "session_id": "由后端按案件生成的会话标识",
  "message_id": "message-002",
  "reply": "先返20元后又要求充值500元，存在较高风险。这笔费用先不要支付。",
  "risk_level": "high",
  "risk_signals": ["以兼职刷单为名先返小额款", "随后要求充值"],
  "confirmed_facts": ["有人让我做兼职刷单", "先返了我20元", "现在让我充值500元", "我还没充"],
  "missing_information": ["用户如何接触到这份兼职信息"],
  "next_questions": ["你是怎么接触到这份兼职信息的？"],
  "actions": ["不要支付这笔500元"],
  "response_type": "risk_assessment",
  "transfer_status": "unpaid_this_payment",
  "payment_events": [],
  "evidence_refs": [],
  "sources": [
    {
      "source_id": "brush-order-miit-2026",
      "title": "“足不出户”“轻松赚钱”？小心刷单返利陷阱！",
      "publisher": "福建省通信管理局",
      "published_at": "2026-07-28",
      "url": "https://fjca.miit.gov.cn/ztzl/fzzt/art/2026/art_ae26ef9cf2924c15a6208d7b38c78d33.html"
    }
  ],
  "report_id": null,
  "report_version": null,
  "created_at": "2026-11-09T12:36:00+08:00"
}
```

这是字段形状示例，不保证模型每轮生成相同文案或相同数组项。`response_type` 可为 `risk_assessment`、`emergency_guidance`、`evidence_summary`、`knowledge_answer`、`case_report`；`transfer_status` 为 `paid`、`unpaid_this_payment` 或 `unknown`。`risk_level: null` 表示本轮未给风险等级，不能显示成“低风险”。`evidence_refs` 引用本案材料，`sources` 引用经后端核对的官方资料，两者不可混用。`report_id`、`report_version` 仅在报告保存成功后有值。

### 4.5.1 SSE 发送调查结果（已实现）

该接口供前端显示已校验保存的助手回复；现有 `POST /api/cases/{case_id}/messages` 保持不变。当前后端在校验、持久化完成后发送一条完整正文 delta 和一条 done，不透传模型 token 或内部推理，不用定时打字模拟流式生成。

```http
POST /api/cases/{case_id}/messages/stream
Content-Type: application/json
Accept: text/event-stream
```

请求体、字段校验和按案件隔离会话的规则与第 4.5 节相同：

```json
{
  "message": "有人让我先交2000元解冻费。",
  "session_id": "session-case-001"
}
```

`session_id` 可省略；即使提供，后端也只读取当前 case_id 的已保存历史，不能借此跨案件共享上下文。成功时返回 HTTP `200`，响应头为 `Content-Type: text/event-stream; charset=utf-8`。每个事件由 event 行和单行 JSON data 组成，后接空行；实际网络读取边界不一定与事件边界一致。

事件顺序为零条或多条 `delta`，最后恰好一条 `done` 或 `error`。客户端主动断开时，不保证收到终止事件。

`delta` 表示可以立即展示的新增正文，不是完整回复：

```text
event: delta
data: {"text":"这笔解冻费"}

event: delta
data: {"text":"先不要支付。"}

```

`delta.text` 必须是 `reply` 中面向用户的文字；可以包含正常换行和 Markdown，但不能包含原始 SSE、半截 JSON、`reasoning_content`、工具调用、知识库原文或调试轨迹。上游没有可安全提取的正文片段时，可以不发送 `delta`，不能用定时打字动画伪装成上游流式输出。

`done` 表示本轮完整结果已校验并保存。字段、类型和含义与第 4.5 节的成功响应一致；`risk_level` 允许为 `null`，各列表字段始终为数组：

```text
event: done
data: {"case_id":"case-001","session_id":"session-case-001","message_id":"message-002","reply":"这笔解冻费先不要支付。","risk_level":"high","risk_signals":["放款前要求先交解冻费"],"confirmed_facts":["对方要求先交2000元解冻费"],"missing_information":[],"next_questions":["你是否提供过短信验证码？"],"actions":["不要支付这笔费用"],"created_at":"2026-11-09T12:36:00+08:00"}

```

`done.reply` 是权威的完整回复。前端应以它替换或校准已显示文字，不能再追加一遍；风险卡片和追问也只在 done 后更新。模型 JSON 和内部推理不会进入 SSE 正文。

请求校验失败、案件不存在或上游在流开始前失败时，使用第 7 节的 HTTP 状态码和 JSON 错误体，不发送 SSE。流已经开始后发生失败时，HTTP 状态保持 `200`，改发终止事件：

```text
event: error
data: {"code":"MODEL_ERROR","message":"本次分析未完成，请稍后重试"}

```

`error.code` 使用第 7 节中适用的错误码；`message` 是可直接展示的安全提示，不得包含 API Key、上游原始响应或内部推理。`error` 后不得再发 `done`。收到 `error` 的前端应标记已显示片段为未完成，不更新风险评估，也不得静默自动重试。

用户消息的保存语义与第 4.5 节一致：请求通过校验后，调用模型前保存用户消息；即使后续失败，该用户消息仍可能出现在案件历史中。临时 `delta` 不落库；只有完整结果校验通过且助手消息和评估保存成功后，才发送 `done`。若客户端中断，后端应取消上游请求，不能把未完成片段保存成助手结论。手动再次提交属于新请求；本接口不承诺自动去重。

### 4.6 获取案件消息

```http
GET /api/cases/{case_id}/messages
```

成功响应：

```json
{
  "items": [
    {
      "id": "message-001",
      "case_id": "case-001",
      "role": "user",
      "content": "有人让我做兼职刷单。",
      "created_at": "2026-11-09T12:30:00+08:00"
    },
    {
      "id": "message-002",
      "case_id": "case-001",
      "role": "assistant",
      "content": "请问你是否已经转账？",
      "created_at": "2026-11-09T12:30:01+08:00"
    }
  ]
}
```

### 4.7 上传案件证据

```http
POST /api/cases/{case_id}/evidence
Content-Type: multipart/form-data
```

表单字段：

| 字段 | 必填 | 类型 | 说明 |
|---|---:|---|---|
| file | 是 | file | 图片、PDF 或 Word 文件 |
| description | 否 | string | 用户对材料的补充说明 |
| source_url | 否 | string | 用户提供的可疑链接 |

成功响应：

```json
{
  "evidence": {
    "id": "evidence-001",
    "case_id": "case-001",
    "file_name": "聊天截图.png",
    "content_type": "image/png",
    "size": 245678,
    "sha256": "<原文件的64位十六进制SHA-256摘要>",
    "status": "stored",
    "parse_status": "parsed",
    "parsed_text": "截图解析文字示例；仍需核对原文件",
    "parse_error": "",
    "created_at": "2026-11-09T12:38:00+08:00"
  }
}
```

后端**先保存原文件，再同步尝试解析**。图片优先交给视觉模型识别截图文字和反诈要素，失败时回退本机 Tesseract OCR；视觉模型未单独配置且文本地址为 api.deepseek.com 时复用 deepseek-flash 凭据。PDF 使用 pdftotext，DOCX 从正文 XML 提取，旧 DOC 需 antiword；有文本模型时可整理提取文字。扫描 PDF 需 pdftoppm 和视觉模型，最多处理前三页。parsed_text 仅为待核实线索，不能认定真伪或付款。解析失败仍返回 201 并保留原文件，在 parse_status / parse_error 说明原因。上传区提示材料可能发送至已配置的模型服务。

### 4.8 获取案件证据

```http
GET /api/cases/{case_id}/evidence
```

成功响应：

```json
{
  "items": [
    {
      "id": "evidence-001",
      "case_id": "case-001",
      "file_name": "聊天截图.png",
      "content_type": "image/png",
      "size": 245678,
      "status": "stored",
      "parse_status": "parsed",
      "created_at": "2026-11-09T12:38:00+08:00"
    }
  ]
}
```

### 4.9 获取调查时间线

```http
GET /api/cases/{case_id}/timeline
```

成功响应：

```json
{
  "items": [
    {
      "id": "timeline-001",
      "type": "case_created",
      "title": "创建案件",
      "created_at": "2026-11-09T12:30:00+08:00"
    },
    {
      "id": "timeline-002",
      "type": "message_created",
      "title": "用户补充调查信息",
      "created_at": "2026-11-09T12:36:00+08:00"
    },
    {
      "id": "timeline-003",
      "type": "risk_assessed",
      "title": "风险等级更新为高风险",
      "created_at": "2026-11-09T12:36:01+08:00"
    }
  ]
}
```

时间线包含 `case_created`、`message_created`、`risk_assessed`、`evidence_uploaded` 和 `report_created` 事件，按 `created_at` 升序返回。

### 4.10 语音转写

```http
POST /api/transcriptions
Content-Type: multipart/form-data
```

表单字段 file 必填。Groq Whisper 服务最大 25 MiB；DeepSeek ASR 最大 8 MiB、单次最长 120 秒。前端会把浏览器可解码的音频转换为 16 kHz 单声道 16 位 PCM WAV，并按 110 秒分段上传，因此录音和常见音频格式都能使用。成功返回 200 和 {"text":"识别出的文本"}，不保存音频；前端填入输入框供用户检查。通过 SHIELDAGENT_AUDIO_MODEL_URL / KEY / NAME 配置服务；密钥为空且文本模型为 DeepSeek 时自动使用 /v1/tools/asr 和文本密钥。未配置返回 503 AUDIO_NOT_CONFIGURED，超限返回 413 AUDIO_TOO_LARGE，上游失败返回 502 AUDIO_ERROR。


### 4.11 已接通的权限、证据与报告扩展

案件接口以浏览器身份 Cookie 隔离。首次访问会签发随机 `HttpOnly` Cookie；前端请求带 `credentials: include`。只知道 `case_id` 或 `evidence_id` 不构成权限。该身份是比赛演示用匿名身份，不等于正式账号登录；清除 Cookie 后不能自动认领旧案。

- `GET /api/cases/{case_id}/evidence/{evidence_id}`：返回本案证据元数据和解析文字。
- `GET /api/cases/{case_id}/evidence/{evidence_id}/file`：经归属校验后以附件形式下载原文件，不保证浏览器内联预览。
- `GET /api/cases/{case_id}/reports` 与 `GET /api/cases/{case_id}/reports/{report_id}`：读取已保存的报告版本；版本只追加。
- `POST /api/cases/{case_id}/messages` 可选传 `evidence_ids: string[]`，最多 10 条且必须属于本案；消息会持久保存这些关联。响应增加 `response_type`、`transfer_status`、`payment_events`、`evidence_refs`、`sources`、`report_id`、`report_version`。报告 ID 仅由后端保存成功后生成。非风险类回答不会清除本案上次风险等级。
- `GET /api/cases/{case_id}` 另返回 `latest_risk_assessment`，供前端在证据整理／知识问答之后保留原风险摘要。

后端还提供仅供服务端使用的只读工具：`POST /api/tools/case-evidence/list`、`/detail`、`/case-history/list`、`/official-source/lookup`、`/url-structure/check`。工具需服务端密钥；案件工具还需后端签发的短时单案 handle。**前端不得调用这些路径或保存密钥。**当前已部署的五条薄工作流调用 `/api/agent-tasks/{task}`；工具和桥接配置见 [CODE_DRIVEN_MULTI_AGENT.md](CODE_DRIVEN_MULTI_AGENT.md)。

## 4.12 HTTP 状态码

| 接口 | 成功状态 | 主要错误状态 |
|---|---:|---|
| `GET /healthz` | 200 | - |
| `POST /api/chat` | 200 | 400、502、503、504 |
| `POST /api/cases` | 201 | 400、500 |
| `PATCH /api/cases/{case_id}` | 200 | 400、404、500 |
| `GET /api/cases` | 200 | 500 |
| `GET /api/cases/{case_id}` | 200 | 404、500 |
| `GET /api/cases/{case_id}/messages` | 200 | 404、500 |
| `POST /api/cases/{case_id}/messages` | 200 | 400、404、502、503、504 |
| `POST /api/cases/{case_id}/messages/stream`（待实现） | 200 SSE | 流开始前：400、404、502、503、504 JSON；流开始后：`error` 事件 |
| `GET /api/cases/{case_id}/evidence` | 200 | 404、500 |
| `POST /api/cases/{case_id}/evidence` | 201 | 400、404、413、415、500 |
| `GET /api/cases/{case_id}/evidence/{evidence_id}` | 200 | 404、500 |
| `GET /api/cases/{case_id}/evidence/{evidence_id}/file` | 200 | 404、500 |
| `GET /api/cases/{case_id}/reports` | 200 | 404、500 |
| `GET /api/cases/{case_id}/reports/{report_id}` | 200 | 404、500 |
| `POST /api/transcriptions` | 200 | 400、413、415、502、503、504 |
| `GET /api/cases/{case_id}/timeline` | 200 | 404、500 |

JSON 请求体最多 1 MiB。证据文件最多 10 MiB，multipart 请求总大小最多 11 MiB；空文件返回 400，超限返回 413，不支持的文件类型返回 415。上传材料后会同步尝试本机提取或已配置的外部模型解析；解析失败仍保留原文件，并在 `parse_status` 和 `parse_error` 中标记。访问其他用户的案件或用本案路径读取另一案件的材料返回 404，不向调用者泄露归属信息。

## 5. Agent 分析结果规范

案件 API 的业务分析结果保留以下七个基础字段，并在消息响应中增加第 4.5 节所列扩展字段：

```json
{
  "reply": "给用户看的自然语言回复",
  "risk_level": "low",
  "risk_signals": [],
  "confirmed_facts": [],
  "missing_information": [],
  "next_questions": [],
  "actions": []
}
```

字段说明：

| 字段 | 类型 | 说明 |
|---|---|---|
| reply | string | 面向用户的解释和回复 |
| risk_level | string 或 null | `low`、`medium`、`high`、`emergency`；证据不足时允许为 null |
| risk_signals | string[] | 已发现的风险信号 |
| confirmed_facts | string[] | 用户已经明确确认的事实 |
| missing_information | string[] | 影响判断但尚未确认的信息 |
| next_questions | string[] | 下一步需要用户回答的问题，单轮最多 3 个 |
| actions | string[] | 当前阶段建议用户采取的行动 |

重要规则：

1. 推测不能写入 `confirmed_facts`。
2. 普通互联网搜索结果不能直接当作官方证据。
3. 未命中黑名单不能解释为绝对安全。
4. 用户已经转账、泄露验证码或安装可疑软件时，优先输出紧急行动建议。
5. 风险等级是辅助提示，不是公安机关的正式诈骗认定。
6. 后端只接受 `low`、`medium`、`high`、`emergency` 四个非空风险值；信息不足或非风险类型回答可为 `null`。普通文本回复不得推断风险等级，未涉及的列表为空数组。
7. 结构化结果可以是标准 JSON，也可以是仅包含 JSON 的 Markdown `json` 代码块。其他自然语言包裹的 JSON 不作为结构化结果解析。

## 6. 案件状态和风险等级

### 6.1 案件状态

案件状态用于描述调查流程：

| 状态 | 含义 |
|---|---|
| pending | 案件已创建但还没有开始调查 |
| investigating | 正在进行对话调查 |
| reported | 已生成调查报告 |
| tracking | 用户继续补充材料或跟踪案件 |
| archived | 用户主动归档案件 |

### 6.2 风险等级

风险等级用于描述当前风险：

| 等级 | 含义 |
|---|---|
| low | 暂未发现明显诈骗特征 |
| medium | 存在可疑信号，需要继续核实 |
| high | 存在多个明显诈骗特征 |
| emergency | 可能正在发生资金、账户或设备安全损失 |

案件状态和风险等级必须独立保存。例如：

```text
案件状态：reported
风险等级：emergency
```

这是允许的，表示报告已经生成，但案件风险仍然紧急。

## 7. 统一错误格式

所有新增接口的错误响应统一使用：

```json
{
  "error": {
    "code": "CASE_NOT_FOUND",
    "message": "案件不存在",
    "request_id": "request-001"
  }
}
```

错误码建议：

| HTTP 状态码 | code | 含义 |
|---:|---|---|
| 400 | INVALID_REQUEST | 请求参数错误 |
| 404 | CASE_NOT_FOUND | 案件不存在 |
| 413 | FILE_TOO_LARGE | 上传文件超过限制 |
| 415 | UNSUPPORTED_FILE_TYPE | 文件类型不支持 |
| 502 | MODEL_ERROR | 直接模型调用失败或返回无效内容 |
| 502 | MODEL_INVALID_RESPONSE | 调查结果的引用或报告校验失败 |
| 502 | MODEL_AUTH_FAILED | 模型密钥无效或无权限 |
| 503 | MODEL_NOT_CONFIGURED | 文本模型配置不完整 |
| 503 | MODEL_RATE_LIMITED | 上游限流或额度限制 |
| 504 | MODEL_TIMEOUT | 模型请求超时 |
| 502 | AUDIO_ERROR | 语音模型调用失败 |
| 503 | AUDIO_NOT_CONFIGURED | 语音模型未配置 |
| 504 | AUDIO_TIMEOUT | 语音识别超时 |
| 500 | INTERNAL_ERROR | 后端内部错误 |

错误信息不得包含 API Key、完整请求头或其他敏感配置。

## 8. 前端使用规则

前端必须遵守以下规则：

- 只调用 Hergis Go 后端接口。
- 不读取或保存模型或工具 API Key。
- 不根据文字颜色自行判断风险等级，使用后端返回的 `risk_level`。
- `risk_level` 为 null 时显示“待进一步确认”。
- 对 `loading`、`empty`、`error` 和 `success` 状态分别处理。
- 不能把测试数据永久写死为正式结果。
- 不能把 Agent 的推测展示为“已确认事实”。
- 流式 POST 使用 `fetch` 读取响应体并按 SSE 事件解析；不得用只支持 GET 的 `EventSource` 直接调用第 4.5.1 节接口。网络块可能拆开 UTF-8 字符或 SSE 事件，前端须缓冲至完整事件再解析。

## 9. 版本和变更规则

当前接口版本：

```text
v1 路径兼容 + v2 多任务扩展字段（本地运行时，2026-12-01）
```

修改接口时必须：

1. 先修改本文档。
2. 说明修改原因。
3. 标记新增、修改或废弃的字段。
4. 同步修改后端测试和前端调用代码。
5. 在 Pull Request 中说明是否影响其他模块。

不能直接删除已有字段。字段废弃时，至少保留一个过渡周期。

## 10. 多 Agent 联调验收案例

使用下面的场景进行整体测试：

```text
有人让我做兼职刷单，先返了我20元，现在让我充值500元。我还没充。
```

预期结果：

1. 前端可以创建一个案件。
2. 用户消息可以发送到 Go 后端。
3. Go 后端本地分派任务并直接调用配置的文本模型。
4. Agent 返回 `risk_assessment`、`high` 和 `unpaid_this_payment`，只说明这笔 500 元未充，不推断用户整体没有损失。
5. 追问不预设对方主动联系、指定平台或用户已付款。
6. 页面可以展示风险等级、已知事实、待核实信息、建议和追问。
7. 后端可以保存消息和风险评估结果。
8. 刷新页面后，案件和调查记录仍然可以查看。

证据主线另验收：上传一份演示材料并提问；隔一轮仅发送“整理之前上传的证据”；响应应为 `evidence_summary`，`evidence_refs` 引用该案件原有 `evidence_id`，无需重传文件；另一案件或另一用户读取该证据应返回 404。生成两次报告时版本应递增，旧版本仍可读取。屏幕共享已开启的案例应返回 `emergency_guidance` 并优先提示停止共享。

## 11. 当前实现状态

| 接口或能力 | 状态 |
|---|---|
| `GET /healthz` | 第一阶段已实现 |
| `POST /api/chat` | 第一阶段已实现 |
| `POST /api/cases` | 第二阶段已实现 |
| `GET /api/cases` | 第二阶段已实现 |
| `GET /api/cases/{id}` | 第二阶段已实现 |
| `GET /api/cases/{id}/messages` | 第二阶段已实现 |
| `POST /api/cases/{id}/messages` | 第二阶段已实现 |
| `POST /api/cases/{id}/messages/stream` | 已实现校验、保存后发送 delta 和 done |
| `GET /api/cases/{id}/evidence` | 第二阶段已实现 |
| `POST /api/cases/{id}/evidence` | 已实现先保存原文件、再按配置尝试视觉模型／本机 OCR／文本提取；图片优先视觉模型，解析失败仍保留原文件 |
| `GET /api/cases/{id}/evidence/{evidence_id}` 与 `/file` | 已实现单案权限校验和原文件下载 |
| `GET /api/cases/{id}/reports` 与 `/{report_id}` | 已实现报告版本列表和读取 |
| `POST /api/transcriptions` | 可配置 Groq Whisper 等兼容服务；DeepSeek 文本凭据可自动启用 /v1/tools/asr |
| `GET /api/cases/{id}/timeline` | 第二阶段已实现 |
| 本地五类任务调度 | 已实现显式意图和紧急规则路由，无外部平台依赖 |
| 结构化风险、紧急止损、证据整理、官方资料、报告 | 已覆盖模拟模型回归；真实供应商质量需填写密钥后验证 |
| 图片、PDF、Word 解析 | 已支持视觉模型与本机 OCR 回退、多选/拖拽/粘贴上传和大图压缩；外部模型不可用时仍保留原文件。音频先转 WAV 并分段识别 |

