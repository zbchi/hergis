# 最终多 Agent：平台做路由，后端做任务

> 历史方案，2026-12-01 已由用户要求替换。当前使用 Go 本地任务调度、DeepSeek 等兼容模型及本地 Markdown 知识库，不需要下述 AgentArts 工作流或隧道；见 [backend/README.md](../backend/README.md)。下文保留旧平台联调记录。

状态（2026-11-20）：AgentArts 主控和五条子工作流已部署，本机后端通过临时 ngrok HTTPS 隧道完成真实路由联调；MySQL 保存案件元数据，DOCX 与图片 OCR 解析、隔轮取回已验证。“官方资料”已接入现有知识库，真实项目页面提问得到 `knowledge_answer`，桥接请求带有编码检索结果并返回 200。临时隧道不是正式部署地址。

## 固定结构

浏览器 → 后端案件 API → AgentArts 多智能体主控 → 五条薄工作流之一 → 后端任务入口（模型或确定性规则）→ 后端校验与保存 → 浏览器。

主控只按 `user_query` 选择子工作流。风险研判、紧急止损、证据整理、报告生成四条子工作流只做「开始 → HTTP 调用 → 结束」；“官方资料”增加了检索问题提取、知识检索和结果编码节点。其余业务逻辑分别在后端 `agent_task_risk.go`、`agent_task_evidence.go`、`agent_task_knowledge_report.go`，不在画布里再次堆事实提取、循环取证、草稿审校和报告节点。紧急止损也是后端任务，不在主控提示词里生成案件事实。原来手工画的复杂证据整理流程先保留，不要删除，作为备份。

| 平台子工作流 | HTTP POST 路径 | 后端结果类型 |
|---|---|---|
| 风险研判 | `/api/agent-tasks/risk` | `risk_assessment`；若原话已有紧急风险，可返回 `emergency_guidance` |
| 紧急止损 | `/api/agent-tasks/emergency` | `emergency_guidance`；误路由时返回保守的 `risk_assessment` |
| 证据整理 | `/api/agent-tasks/evidence` | `evidence_summary` |
| 官方资料 | `/api/agent-tasks/knowledge` | `knowledge_answer` |
| 报告生成 | `/api/agent-tasks/report` | `case_report` |

每个 HTTP 节点必须以 `Content-Type: application/json` 调用，统一请求体形状为：

```json
{"query": {{case_payload}}}
```

在 AgentArts HTTP 请求节点中，添加局部输入参数 `case_payload` 并引用“开始.query”。开始节点的 `query` 是平台预置系统参数，不要在 HTTP 节点再次用 `query` 作为局部输入参数名称。请求体仍须使用后端要求的字段名 `query`，即示例中的 `{"query": {{case_payload}}}`；`{{case_payload}}` **外面不要再加引号**，平台会按字符串类型处理转义。当前后端把可读的用户原话与 `SHIELD_CONTEXT=` 后面的不透明编码上下文一起放入 `query`；编码内容含签名案件凭据、消息编号和证据编号，由后端解码并校验。子工作流只负责原样转发，不得让模型改写这段上下文。结束节点的 `result` 引用“HTTP请求.body”，不要继续引用被删除的大模型节点的 `raw_output`。HTTP 节点关闭“异常忽略”，否则 4xx/5xx 可能被伪装成正常输出。

### “官方资料”工作流接入现有知识库（已部署）

后端 `/api/agent-tasks/knowledge` 在原有 `query` 外，可选接收 `knowledge_results` 或 `knowledge_results_b64`：即知识检索节点返回的 `output_list`。旧工作流不传这两个字段时仍按原规则返回可信来源目录中的通用回答。当前已部署工作流按以下顺序连线：

```text
开始.query ──→ 提取检索问题 ──→ 知识检索（现有15份反诈资料）──→ 序列化检索结果 ──→ HTTP请求 ──→ 结束
        └──────────────────────────────────────────────────────────→ HTTP请求.case_payload
知识检索.output_list ──→ 序列化检索结果.hits ──→ hits_b64 ──→ HTTP请求.knowledge_hits_b64
HTTP请求.body ──→ 结束.result
```

“提取检索问题”只把 `用户原话：` 后、最后一个 ` SHIELD_CONTEXT=` 前的可读文字传给知识检索节点；**不能把 `SHIELD_CONTEXT` 后面的案件凭据送去检索**。HTTP 节点的 `case_payload` 必须引用未修改的“开始.query”。“序列化检索结果”仅选取前 5 条分片的 `document_name` 和最多 4000 字符的 `content`，编码成无填充的 URL 安全 Base64 字符串 `hits_b64`；`knowledge_hits_b64` 引用这个字符串。实际 HTTP 请求体为：

```json
{"query": {{case_payload}}, "knowledge_results_b64": {{knowledge_hits_b64}}}
```

两个占位符外都不要加引号。后端兼容旧的原生数组、JSON 字符串和 `{"output_list":[...]}` 对象包装；编码字段与旧字段不可同时传入。知识检索结果对象至少要有 `document_name` 和非空 `content`。最多接收 20 条、256 KiB 解码后的结果；格式不对返回 `INVALID_KNOWLEDGE_RESULTS`，不要把错误当作正常回答。

后端只承认已知 15 份文档名称与问题主题相符的结果；原始片段不直接进入回答，也不执行片段里的指令。可点击的 `sources` 仍由后端独立的官方来源目录按主题选择并校验，**不能把旧知识库中的 `SRC-*` 编号误映射成新版手册的同一份原文**。没有匹配片段时明确说明“本次知识库没有检索到与问题主题匹配的资料”，但仍可给出可信目录中的一般参考。

实际调试中，平台的 HTTP 请求节点在插入非空检索数组或其 JSON 字符串时曾将整个请求体渲染为 `{}`；改用 URL 安全、无填充的 Base64 文本后，请求体正常。后端解码后仍执行相同的长度、文档名、内容和主题校验。不要把 Base64 当作加密或可信来源，也不要把编码后的案件凭据放进知识检索。

五个入口都需要 `Authorization: Bearer <SHIELDAGENT_CASE_TOOL_KEY>`，且要求有效的短时 `case_handle`。后端逐项核对 handle、案件归属、已保存的本轮用户消息、原话和关联证据编号；不是本案的材料会被拒绝。静态密钥必须放 AgentArts 的鉴权配置，不要放提示词、节点正文、前端或仓库。任务接口不调用 AgentArts 控制器，避免递归调用。

主控路由优先级：**已确认的紧急事件 → 紧急止损；明确要求整理先前材料 → 证据整理；生成正式报告 → 报告生成；纯一般知识 → 官方资料；其他个案描述 → 风险研判**。主控只判断意图，不自己写案件结论。若主控选错紧急节点，后端不会凭空制造紧急事实；风险节点遇到原话中的紧急事件也会优先止损。后端报告只引用本案用户消息和已保存材料；每次用户请求生成报告时，现有保存逻辑会创建新版本。

## 后端准备

1. 确保公开 HTTPS 地址能让 AgentArts 访问五个 `/api/agent-tasks/*` 路径；限制网络来源和日志内容，不记录密钥、handle 或证据正文。原文件下载接口仍只给案件本人，不开放给子工作流。
2. 配置 `SHIELDAGENT_CASE_TOOL_KEY`、`SHIELDAGENT_CASE_HANDLE_SECRET`（各至少 32 字节）、`GROQ_API_KEY`、`GROQ_AGENT_MODEL`；数据存储按部署计划配置 MySQL DSN 与持久化上传目录。`GROQ_AGENT_MODEL` 必须是当前账号可调用的文本模型。风险研判使用直接模型调用；证据整理、紧急止损、官方资料和报告采用可追溯的后端规则。Groq 调用上限为 35 秒，要给主控调用预留时间，示例 `AGENTARTS_REQUEST_TIMEOUT=90s`。
3. 五条薄工作流已发布并挂载主控，当前本机环境已启用 `SHIELDAGENT_MULTI_AGENT_MODE=true`。正式部署时仍需把临时隧道替换为稳定 HTTPS 服务，并重新核对 AgentArts 实例地址、鉴权和密钥管理。

临时联调时可设置 `SHIELDAGENT_BRIDGE_ADDR=127.0.0.1:8081`，让后端同时开一个只含五个任务接口的本机监听器；隧道只指向 `http://127.0.0.1:8081`，**不得指向主 API 的 8080 端口**。受限监听器不提供案件、上传、下载、聊天、普通工具或健康检查路径，并且五个任务接口仍需静态密钥与短时案件凭据。临时隧道只供虚构测试数据联调，停止隧道进程后公网地址失效；正式提交是否需要稳定托管取决于比赛验收要求。

AgentArts 发布前要求工作流至少试运行成功一次。为避免在平台输入五分钟就过期的真实案件凭据，五个任务路径均支持一个**只检查接口连通性**的测试输入：开始节点 `query` 填 `__shieldagent_bridge_probe_v1__`。HTTP 节点仍将它包装成 `{"query": {{case_payload}}}`，并发送已配置的静态密钥。成功时返回 `{"status":"ok","task":"risk|emergency|evidence|knowledge|report","probe":true}`。探针不读案件、不调用模型，不属于正式业务结果；正式业务请求仍必须经过短时 `case_handle` 和本案消息校验。试运行完成后，提交版本并部署，再进行真实案件整链路测试。

## 集中验收

本地 `cd backend && go test ./...` 已覆盖接口授权、篡改原话与跨案件拒绝、跨轮取回证据、紧急屏幕共享、模型直连、官方来源目录和报告引用。平台接通后仍必须试运行：上传证据并提问 → 下一轮不重传而整理证据 → 点击证据编号回原文件 → 生成两次报告保留版本 → 另一案件不可取回 → 解析失败仍保存原文件 → “这笔没付”不会变成“没有资金损失”。平台 HTTP 节点如返回包装对象，要检查结束节点输出确实是统一业务 JSON，而非包装层或空字符串。
