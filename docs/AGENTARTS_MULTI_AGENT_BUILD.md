# AgentArts 多 Agent 赛用配置清单（旧版复杂工作流方案）

当前实施路线已改为「主控 + 五条薄工作流 + 后端任务实现」。请优先按 [CODE_DRIVEN_MULTI_AGENT.md](CODE_DRIVEN_MULTI_AGENT.md) 配置；本文件保留作原方案备份，不要按下面的复杂节点清单继续新建工作流。

状态：本地后端接口与数据契约已准备；平台配置、公开 HTTPS 地址、真实 MySQL 连接和整链路实测未完成。不要将本文件视为已部署证明。

## 先决条件

1. 后端需部署在 AgentArts 能访问的 **HTTPS** 地址。`localhost:8080` 只在本机有效，不能填入云端 HTTP/插件节点。HTTPS 服务只开放 `/api/tools/` 所需路径；原文件下载仍要求浏览器案件 Cookie，工具不提供原文件下载。网络侧要限制访问和记录调用摘要，不记录正文、密钥或 handle。
2. 服务器本地配置 `SHIELDAGENT_MYSQL_DSN`（数据库仅存案件／消息／证据元数据和报告；原文件仍在 `SHIELDAGENT_DATA_DIR/uploads`），以及独立随机的 `SHIELDAGENT_CASE_TOOL_KEY`、`SHIELDAGENT_CASE_HANDLE_SECRET`。两者各至少 32 字节，不能写进提示词或仓库。
3. AgentArts 的插件或 HTTP 节点使用 `Authorization: Bearer <CASE_TOOL_KEY>`。密钥只放平台的鉴权配置，不允许模型自行拼接、输出或要求用户提供。所有案件读取接口还必须携带由后端生成的 `case_handle`；仅有 tool key 或猜到 `case_id` 均不能读取案件。
4. 现有反诈知识库继续用于一般模式；用户案件材料只在后端私有库。官方引用必须先查后端可信来源目录，不能直接照搬模型生成的网址。

## 工具 HTTP 契约

下面均为 `POST`、`Content-Type: application/json`，都需要同一个静态工具密钥。前三项案件读取接口还要求 `case_handle`。后端返回 JSON；非 2xx 时工作流必须停止引用，不能臆造成功。

| 名称 | 路径 | 请求体 | 用途 |
|---|---|---|---|
| `case_evidence_list` | `/api/tools/case-evidence/list` | `{"case_handle":"...","offset":0,"limit":10}` | 列出本案证据；返回 `items,total,next_offset,has_more`。`parsed_text` 最多 4000 字，`text_truncated=true` 表示未读完。 |
| `case_evidence_detail` | `/api/tools/case-evidence/detail` | `{"case_handle":"...","evidence_id":"..."}` | 读取本案一份证据；最多 12000 字，超长需明确提示尚未完整阅读。 |
| `case_history_list` | `/api/tools/case-history/list` | `{"case_handle":"...","offset":0,"limit":10}` | 读取本案消息与研判历史，分别返回总数与 `has_more`；供报告工作流。 |
| `official_source_lookup` | `/api/tools/official-source/lookup` | `{"topic":"screen_sharing"}` 或 `{"source_id":"handbook-2025"}` | 返回可信来源目录中真实的 `source_id/title/publisher/published_at/url`。 |
| `url_structure_check` | `/api/tools/url-structure/check` | `{"url":"用户明确给出的网址"}` | 只给 URL 结构信号，不查询网站内容、黑名单或安全结论。 |

`url_structure_check` 只有在用户确实提供网址时才调用。工具给出的“无结构信号”不等于安全。

## 多 Agent 输入

[InvokeRuntime 官方文档](https://support.huaweicloud.com/api-agentarts/InvokeRuntime.html)把多智能体正文规定为 `query` 字符串。后端启用 `SHIELDAGENT_MULTI_AGENT_MODE=true` 后，会把本轮原话和受信任的上下文编码为该字符串：

```json
{"kind":"shieldagent_case_turn_v1","user_query":"给我整理之前的证据","case_handle":"后端短时签名令牌","message_id":"message-...","evidence_ids":[]}
```

这段 JSON 是 **query 字符串的内容**，不是额外的 API 字段。用户只能控制 `user_query`，不能直接覆盖外层字段。`case_handle` 五分钟过期、只读、仅限一案，工具服务还要验证静态密钥和当前案件归属。工作流要把 `user_query` 作为用户原话，绝不能把 `case_handle`、`message_id` 或 `evidence_ids` 作为模型凭空生成的值。

## 子工作流与主控顺序

先发布以下工作流，再在“开发中心 → 智能体管理 → 多智能体”创建主控。官方说明要求子工作流先发布部署，主控才能添加；主控可按意图调度子工作流，并可配置起始、默认及结束工作流：[多智能体配置](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0106.html)。

1. `风险研判`：复用已有“事实提取 → 知识检索 → 草稿 → 事实审校 → 安全闸门”。入口必须拿 `user_query`，不能直接把整个 JSON envelope 当用户原话。输出 `response_type=risk_assessment` 和统一业务 JSON。若本轮带证据 ID，需要经 `case_evidence_detail` 读取后才能引用；不能把 OCR 当用户已确认事实。
2. `紧急止损`：明确已付款、已泄露验证码、已安装可疑软件、已开启屏幕共享等优先路由。先给当前安全动作，再追问，输出 `emergency_guidance`。不要因为缺字段延迟止损。
3. `证据整理`：每次都调用 `case_evidence_list`，必要时逐条调用 `case_evidence_detail` 并按 `has_more` 分页。输出 `evidence_summary`，每项材料观察附真实 `evidence_id`；摘录必须能在解析文字中找到。无证据时明确说本案尚无材料，不用知识库补材料。与“生成报告”分开。
4. `官方资料`：知识库检索 → `official_source_lookup` 核对出处 → 输出 `knowledge_answer`；`sources` 的元数据由后端再次覆盖为可信目录值。只回答一般知识，不把资料案例写成用户经历。
5. `报告生成`：调用 `case_history_list` 和 `case_evidence_list/detail`，输出 `case_report` 和 `report_sections`。每个时间线／事实条目附本案 `message_id` 或 `evidence_id`。后端校验后生成新 `report_id` 与版本号；旧版本保留。

主控路由优先级：**紧急止损 > 证据整理 > 报告生成 > 官方资料 > 风险研判**。无法分类时进入默认澄清工作流。已上传证据但问“这张图哪里可疑”时走风险研判并调用证据工具；稍后说“整理证据”时走证据整理，**不用重新上传**。主控只按 `user_query` 判断意图，外层 handle 只供工具调用，不参与事实判断。各子工作流执行动作第一版设为“终止”，避免一次提问无意跳多个工作流。平台也支持“起始工作流”做上下文解包；启用前必须用实际试运行确认它能把拆出的 `user_query` 和 `case_handle` 传给子工作流，不要仅凭画布连线判断已生效。

统一输出细节见 [MULTI_AGENT_DATA_CONTRACT.md](MULTI_AGENT_DATA_CONTRACT.md)。业务结果至少保留旧七字段，同时增加 `response_type`、`transfer_status`、`payment_events`、`evidence_refs`、`sources`、`report_sections`。AgentArts 包装的 `raw_output` 不属于业务字段。后端对证据编号、摘录、官方出处、报告来源做二次校验；失败时用户消息和原文件仍在本案。

## 平台操作完成后的后端切换

先在平台做每个工作流／工具的最小连通试运行，再提交版本并部署多智能体 API。把新的调用 URL 和 API Key 仅填到本地 `backend/.env` 的 `AGENTARTS_API_URL`、`AGENTARTS_API_KEY`，并把 `SHIELDAGENT_MULTI_AGENT_MODE=true`。启动后用本案上传、跨轮整理、跨案件拒绝、报告版本等场景集中测试。**未完成平台试运行前不要启用该开关。**
