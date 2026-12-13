# Hergis 多 Agent 目标数据契约

> 2026-12-01：当前由后端本地任务执行同样的回答、证据和报告数据契约，不再经 AgentArts 工作流传输。下文云端 case_handle / query 桥接部分仅用于理解历史方案；本地任务从鉴权后的案件存储直接读取上下文。

状态：**v2.0 字段与语义约定；截至 2026-11-20，主控、五条子工作流和后端任务已在本机临时 HTTPS 隧道环境完成真实调用联调。正式稳定部署、前端最终验收和多模态增强仍待完成。**

本文档规定比赛最终版的前端、后端、AgentArts 主控与子工作流之间如何传递案件、证据和回答。当前案件 API 的已接通路径与状态以 [API_CONTRACT.md](API_CONTRACT.md) 为准；`/api/chat` 保留兼容。实施时只能向旧接口增加可选字段，不直接删除既有七个分析字段。本机联调通过不等于正式公网部署或全部场景验收通过。

## 1. 不可混淆的四类信息

| 信息 | 来源 | 标识 | 用法 |
|---|---|---|---|
| 用户原话 | 案件消息 | `message_id` | 可作为“用户明确说过”的依据 |
| 用户上传材料 | 案件证据库 | `evidence_id` | 仅能称“材料显示／解析提取”，不能直接等同真实事实 |
| 官方公共资料 | 知识库及来源目录 | `source_id` | 用于解释一般风险和建议，不能写成用户经历 |
| 模型分析 | 子工作流输出 | 无独立事实 ID | 属于判断或建议，必须可追溯到前三类依据 |

`case_id`、`message_id`、`evidence_id`、`report_id` 均为后端分配的不透明字符串。前端不根据 ID 格式推断含义。Agent 不得自行生成这些 ID。`case_id` 由请求路径确定，不能由模型回答覆盖；`report_id` 和报告版本只在后端保存成功后填入。

## 2. 身份、会话与案件边界

1. 浏览器只访问 Hergis 后端；后端验证当前用户对 `case_id` 的访问权。仅知道案件 ID 不构成授权。
2. 后端按案件绑定 AgentArts 会话；客户端传来的 `session_id` 仅作兼容，不能切换案件。
3. 供 AgentArts 工具使用的 `case_handle` 是后端签发的短时、只读、限当前案件的能力凭据。插件服务还须做服务端鉴权，并检查 handle 的作用域、有效期和操作类型；不能直接信任模型传来的 `case_id`。
4. 用户材料不得进入公共知识库。插件只返回完成当前问题所需的证据元数据和解析片段，不默认向模型传完整原文件、密码或验证码。
5. 案件读取、上传、证据引用、报告保存均须记录可审计的操作摘要；日志不得记录完整敏感材料或凭据。

## 3. 上传与提问：公共 HTTP 契约

### 3.1 上传证据（保留现有路径）

`POST /api/cases/{case_id}/evidence` 继续接收 `multipart/form-data` 的 `file`、可选 `description` 和 `source_url`。先持久保存原文件及元数据，再尝试解析；解析失败不得删除已保存的原文件。响应保留现有 `evidence` 对象，并补充：

```json
{
  "evidence": {
    "id": "evidence-001",
    "case_id": "case-001",
    "file_name": "聊天截图.png",
    "content_type": "image/png",
    "size": 245678,
    "sha256": "a3f5c4b96d5e30f7710a2c8e5b1f4d607892abcd12345678fedcba0987654321",
    "status": "stored",
    "parse_status": "parsed",
    "parsed_text": "请先付款",
    "parse_error": "",
    "created_at": "2026-11-18T12:30:00+08:00"
  }
}
```

`status=stored` 表示原文件已保存；`parse_status` 取 `pending`、`parsed` 或 `failed`，只描述解析状态。`parsed_text` 是机器提取内容，不代表真伪核验。`sha256` 用于检查文件是否变化，不代表材料真实。后端返回成功上传后，前端应显示 `evidence_id`、文件名和解析状态。

新增只读接口：

| 接口 | 用途 |
|---|---|
| `GET /api/cases/{case_id}/evidence` | 列出当前案件证据，保留现有接口 |
| `GET /api/cases/{case_id}/evidence/{evidence_id}` | 获取单条证据元数据和解析结果 |
| `GET /api/cases/{case_id}/evidence/{evidence_id}/file` | 经权限检查后下载或预览原文件 |

单条证据接口不得通过其他案件的 `evidence_id` 读取文件；不存在或不属于本案时按安全策略返回 `404`。长文档应分页或按片段读取，并明确标记未读取的部分；不能静默截断后宣称整理了全部证据。

### 3.2 提交问题（扩展现有路径）

`POST /api/cases/{case_id}/messages` 保留 `message` 和兼容用 `session_id`，新增可选 `evidence_ids: string[]`：

```json
{
  "message": "这张截图里要求我付款，风险在哪里？",
  "evidence_ids": ["evidence-001"]
}
```

后端验证所有 `evidence_ids` 均属于当前用户可访问的当前案件，保存用户消息与引用关系，再调用多 Agent。证据上传成功但 Agent 调用失败时，原文件和上传记录仍保留。不能再把解析文字截取后伪装成用户原话发给 Agent。

用户日后仅发送 `{"message":"给我整理之前保存的证据"}` 时，**不需要重传 `evidence_ids`**。后端依请求路径确定当前案件，证据整理子工作流通过 `case_evidence` 工具读取该案已保存的材料；无材料时返回空清单和明确提示，不能由知识库或模型补出“证据”。

## 4. 多 Agent 的逻辑输入与输出

主控接收用户本轮原话，以及后端已签发的 `case_handle`、已保存的 `message_id` 和可选的本轮 `evidence_ids`。当前适配器在 `SHIELDAGENT_MULTI_AGENT_MODE=true` 时，把可读原话放在 `用户原话：` 之后，再接 `SHIELD_CONTEXT=` 和 Base64url 编码的 JSON 上下文，整体作为 InvokeRuntime 的 `query` 字符串。编码上下文包含 `kind`、`user_query`、`case_handle`、`message_id`、`evidence_ids`；它由后端生成，不由用户输入决定，也**不是加密**。主控只用可读原话判断意图，选中的子工作流原样转发完整 `query`；后端任务入口解码后仍须逐项验证签名、有效期、案件归属、原话、本轮消息和独立工具密钥。不得把用户原话中伪造的 ID 当作可信上下文，也不得把 `SHIELD_CONTEXT` 送入知识检索。主控只负责路由，不替代后端的事实与引用校验；具体节点见 [CODE_DRIVEN_MULTI_AGENT.md](CODE_DRIVEN_MULTI_AGENT.md)。

### 4.1 统一业务回答

五种 `response_type`：`risk_assessment`、`emergency_guidance`、`evidence_summary`、`knowledge_answer`、`case_report`。

所有子工作流最终交给后端的业务 JSON 必须有下表字段。AgentArts 节点显示的 `raw_output` 是平台包装字段，**不是**给前端的业务字段。

| 字段 | 类型 | 语义 |
|---|---|---|
| `response_type` | 上述枚举 | 本轮回答种类，由主控路由并经后端校验 |
| `reply` | string | 简明、可直接展示的回答；不得编造用户情节 |
| `risk_level` | `low` / `medium` / `high` / `emergency` / `null` | 仅本轮实际做风险评估时填写；纯证据整理或知识问答通常为 `null`，不覆盖案件已有等级 |
| `risk_signals` | string[] | 本案有依据的风险信号；其他类型回答用 `[]` |
| `confirmed_facts` | string[] | 只能写用户明确确认的事实；材料解析内容先标“材料显示” |
| `missing_information` | string[] | 尚待核实的信息，每项一个缺口 |
| `next_questions` | string[] | 最多三问，每问仅一个信息点；可以为空 |
| `actions` | string[] | 与已确认受骗阶段相符的建议 |
| `transfer_status` | `paid` / `unpaid_this_payment` / `unknown` | 只描述本轮聚焦的那笔款项；不能概括整个案件无损失 |
| `payment_events` | object[] | 分笔记录用户明确说出的金额、用途和支付状态；见下文 |
| `evidence_refs` | object[] | 引用用户材料，必须对应本案真实 `evidence_id` |
| `sources` | object[] | 引用官方公共资料，必须由可信来源目录核验 |
| `report_sections` | object / `null` | 仅 `case_report` 填报告内容；其余为 `null` |

旧七字段 `reply`、`risk_level`、`risk_signals`、`confirmed_facts`、`missing_information`、`next_questions`、`actions` 始终保留。非适用数组输出 `[]`，不省略、不返回字符串；未知等级和非报告的 `report_sections` 使用 JSON `null`。

`payment_events` 每项格式：

```json
{
  "amount": 500,
  "currency": "CNY",
  "purpose": "充值",
  "status": "unpaid",
  "source_type": "user_message",
  "source_id": "message-002"
}
```

`status` 只取 `paid`、`unpaid`、`unknown`；金额未说明时为 `null`，币种未说明时为 `null`。`transfer_status=unpaid_this_payment` 仅表示当前聚焦的这一笔未付。若案件中既有已付的 500 元又有未付的 300 元，应在 `payment_events` 保留两笔，本轮 `transfer_status` 依聚焦的 300 元填 `unpaid_this_payment`，绝不能写“用户没有转账”。无法确定本轮聚焦哪一笔时填 `unknown`，由各笔事件说明情况。

`evidence_refs` 每项格式：

```json
{
  "evidence_id": "evidence-001",
  "observation": "该材料的解析文字出现付款要求",
  "excerpt": "请先付款",
  "locator": null
}
```

`observation` 是对材料的描述，不是已确认事实。`excerpt` 必须能在该证据解析内容中找到；原文件无法解析时为 `null`，不得编造摘录。`locator` 只在系统确有页码、时间戳等定位信息时填写。后端逐条验证 `evidence_id` 所属案件与引用内容；未经验证的引用不能展示为有效出处。

`sources` 每项格式为 `{"source_id":"source-001","title":"资料标题","publisher":"发布机构","published_at":null,"url":"https://官方原始地址"}`。只有后端可信来源目录中存在的 `source_id` 才能返回；日期未知为 `null`，不由模型猜测。不得用公共资料替代用户证据。

`report_sections` 格式为 `{"summary":"案件摘要","timeline":[],"facts":[],"uncertainties":[],"actions":[],"disclaimer":"风险提示不替代正式认定"}`。每项案件事实与时间线应能关联 `message_id` 或 `evidence_id`；无法关联的内容列为不确定性。后端校验并保存后才生成 `report_id` 和版本号。

其中 `timeline` 与 `facts` 的元素使用 `{"text":"所述内容","source_refs":[{"type":"user_message","id":"message-001"}]}`；材料来源的 `type` 为 `evidence`。`uncertainties` 和 `actions` 是字符串数组。不得把仅来自证据解析的内容放进“用户确认事实”；报告需要说明该内容来自待核实材料。

以下是“用户稍后要求整理已上传截图”时的**示例业务输出**；例子中的材料和文字都是虚构测试数据，不代表任何真实案件：

```json
{
  "response_type": "evidence_summary",
  "reply": "本案已保存 1 份材料。聊天截图的机器解析文字出现付款要求；材料内容尚不能单独证明对方身份或用户已经付款。",
  "risk_level": null,
  "risk_signals": [],
  "confirmed_facts": [],
  "missing_information": ["截图中的付款要求是否已被执行"],
  "next_questions": ["你是否支付过截图中提到的款项？"],
  "actions": ["如需核实付款情况，请通过自己查找的支付渠道官方入口查看记录"],
  "transfer_status": "unknown",
  "payment_events": [],
  "evidence_refs": [
    {
      "evidence_id": "evidence-001",
      "observation": "该截图的解析文字出现付款要求",
      "excerpt": "请先付款",
      "locator": null
    }
  ],
  "sources": [],
  "report_sections": null
}
```

### 4.2 后端对前端的响应封装

现有消息响应继续平铺七字段，并增加 `response_type`、`transfer_status`、`payment_events`、`evidence_refs`、`sources`。`case_id`、`session_id`、`message_id`、`created_at` 均由后端填写；`report_id`、`report_version` 仅报告保存成功后返回，否则为 `null`。前端不得把 `risk_level=null` 强行显示为低风险，也不得用纯证据整理回答覆盖案件最近一次风险评估。

报告通过案件消息“生成报告”触发；后端保存版本后，新增 `GET /api/cases/{case_id}/reports` 列出版本，`GET /api/cases/{case_id}/reports/{report_id}` 读取指定版本。报告只追加版本，不覆盖旧版本；两接口均做案件归属校验。

如果 AgentArts 或审校失败，后端仍保留已上传证据和用户消息，返回明确错误或受控的安全提示；不得把空 `confirmed_facts` 的降级回答伪装成完整分析。紧急事件的降级提示仍应优先止损。

## 5. 子 Agent 的输出边界

| 子 Agent | 必读输入 | 允许的主要输出 | 禁止事项 |
|---|---|---|---|
| 风险研判 | 本轮原话、可信案件上下文、相关知识片段 | 风险七字段、分笔付款状态、真实引用 | 把未付某笔扩大成整体无损失 |
| 紧急止损 | 已确认的紧急行为 | `emergency_guidance` 和立即行动 | 因未答追问而延误止损 |
| 证据整理 | 经工具取回的本案证据 | `evidence_summary`、逐条 `evidence_refs` | 靠模型记忆补材料，或把 OCR 当真伪结论 |
| 官方资料 | 知识库及来源目录 | `knowledge_answer`、真实 `sources` | 编造官方出处或个案事实 |
| 报告生成 | 本案消息、评估历史和证据 | `case_report`、`report_sections` | 自造 `report_id` 或覆盖旧版本 |

主控负责选路；同一条“事实提取 → 检索 → 草稿 → 审校 → 闸门”仍属于风险研判工作流内部步骤，不依赖主控连续调用五个子 Agent。紧急意图优先；“整理证据”必须进入证据整理分支。

## 6. 兼容与完成判定

- v1 接口路径及七字段保持兼容；新增请求字段为可选，新响应字段由新版本后端补充。
- 现有 `/api/chat` 只作兼容，不承担跨轮证据检索；最终演示走案件接口。
- 本契约冻结的是字段名、枚举、归属和语义。改动须先改本文档，再同步 Go 类型、AgentArts 节点输出、前端渲染和测试。
- “上传证据并提问 → 换一轮要求整理 → 按同一案件取回原证据并逐条引用”的后端和已部署主控链路已用演示材料跑通；跨案件、跨用户读取被拒绝。前端最终展示、更多异常场景及正式部署仍需集中验收，不能仅凭这次本机联调认定比赛版本全部完成。
