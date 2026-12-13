# AgentArts 能力验证记录

> 历史平台验证记录。2026-12-01 起使用本地运行时和直接模型接口，本文不再作为当前部署依赖。

## 1. 目的

本文件用于区分 AgentArts 的官方已说明能力、已在账号中验证的能力和仍待验证的能力。任何未完成真实实验的内容都不能写成项目已实现能力。

## 2. 官方资料入口

- [AgentArts产品用户指南](https://support.huaweicloud.com/agentarts/index.html)
- [选择开发路径](https://support.huaweicloud.com/qs-agentarts/agentarts_04_0002.html)
- [示例：搭建第一个低码智能体](https://support.huaweicloud.com/lowcode-agentarts/agentarts_04_0002.html)
- [低码应用开发流程](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0001.html)
- [工作流介绍](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0041.html)
- [开始节点与文件输入](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0060.html)
- [知识库上传文档](https://support.huaweicloud.com/highcode-agentarts/agentarts_10_208.html)
- [工作流试运行](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0051.html)
- [调用工作流/智能体 API](https://support.huaweicloud.com/api-agentarts/InvokeRuntime.html)
- [发布并部署应用为 API 服务](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0031.html)
- [在工作流中使用 MCP](https://support.huaweicloud.com/lowcode-agentarts/agentarts_05_0139.html)

## 3. 基于官方文档的初步结论

| 能力 | 官方资料状态 | 项目状态 | 需要的验证 |
| --- | --- | --- | --- |
| 创建单智能体 | 官方文档有说明 | 待在比赛账号验证 | 创建测试 Agent 并完成一次对话 |
| 配置模型和提示词 | 官方文档有说明 | 待验证 | 记录可用模型、限额和输出行为 |
| 可视化工作流 | 官方文档有说明 | 待验证 | 创建开始、LLM、知识、判断、结束节点 |
| 知识库上传文档 | 官方文档有说明 | 待验证 | 上传反诈资料并做命中测试 |
| File/Array<File>输入 | 官方文档有说明 | 待验证 | 上传截图和多个文件，记录格式限制 |
| 工作流试运行和链路观察 | 官方文档有说明 | 待验证 | 检查节点输入、输出和异常信息 |
| 发布为 API | 官方文档有说明 | 部分验证 | 已取得测试运行时地址和 API Key，并完成 Go 后端配置；真实调用仍需解决上游响应超时 |
| API 流式响应 | API文档有说明 | 待验证 | Go 客户端已按 SSE 事件解析，但当前测试请求在等待响应头阶段超时 |
| MCP 服务 | 官方文档有说明 | 待验证 | 先用平台精选工具，再验证自定义服务 |
| 多智能体协作 | 官方资料有相关路径 | 非P0 | 先不作为核心依赖，等待单Agent评估结果 |
| 会话持久化 | 平台能力和业务需求需区分 | 待验证 | 测试会话跨请求、跨日和失败恢复 |
| 业务案件持久化 | 不能假定由AgentArts承担 | 自建后端职责 | 明确案件、材料和报告保存方案 |
| 复杂外部工具核验 | 依赖工具可用性和授权 | 待验证 | 记录来源、限额、失败和隐私影响 |

## 4. 验证顺序

### VA-001 服务与账号

- 确认 AgentArts 服务已开通。
- 确认团队使用区域、模型和资源额度。
- 确认平台是否允许团队成员协作。

### VA-002 最小单Agent

- 创建 Hergis 测试应用。
- 配置系统提示词。
- 使用文字输入完成三类诈骗案例测试。
- 保存输入、输出和平台截图。

### VA-003 知识库

- 上传反电信网络诈骗法和官方宣传手册。
- 测试“刷单”“冒充客服”“已转账”等问题。
- 记录命中文档、切片和相似度/命中信息。
- 调整分段后重新比较。

### VA-004 工作流和追问

- 配置开始、信息提取、知识检索、判断、提问和结束节点。
- 测试证据完整、不完整、拒答和已转账分支。
- 验证是否能保存和继续上下文。

### VA-005 文件输入

- 测试图片、PDF、Word 和多文件输入。
- 记录单文件/文件数组限制、大小限制、支持格式和解析状态。
- 测试损坏文件、空文件和包含Prompt Injection内容的文件。

### VA-006 API 集成

- 发布测试版本并取得运行时名称、访问地址和鉴权要求。
- 用临时后端调用，不把密钥提交到仓库。
- 记录请求字段、响应字段、错误码、超时和流式事件。
- 记录 AgentArts 返回的结构化信息是否适合前端展示。

### VA-007 Demo 与部署

- 验证 AgentArts 内置网页或自建网页的可访问方式。
- 验证案件材料和报告是否持久保存。
- 验证评委从新会话开始能完成核心流程。

## 5. 业务系统边界

AgentArts 负责平台智能体运行能力；业务后端负责用户、案件、材料、权限、审计和报告持久化。除非实验和官方资料明确支持，不得把案件生命周期、用户权限和长期材料保存默认交给 AgentArts。

## 5.1 2026-11-04 最小 API 联调记录

- 区域：西南-贵阳一（`cn-southwest-2`）。
- 本地实现：`backend/internal/agentarts/client.go`。
- 已验证：Go 服务可以读取本地环境变量；`/healthz` 返回配置状态；请求使用单智能体的顶层 `query` 字段、`Authorization`、`X-Invoke-Mode` 和 `x-hw-agentarts-session-id`；客户端支持 SSE 响应中的 `message.content`、`summary_response.content` 和工作流 `data.text`。
- 实际结果：调用地址建立请求后，在等待上游响应头阶段超时，尚未获得 AgentArts 的 HTTP 响应或事件流。
- 当前结论：Go 后端代码链路已完成，但 AgentArts 运行时、模型配置、API Key/部署状态或网络响应仍需在控制台进一步核验，不能宣称真实 Agent 调用已经成功。
- 安全：API Key 仅写入本地 `backend/.env`，该文件已被 `.gitignore` 忽略；联调结束后应在 AgentArts 中重新生成密钥。

## 6. 未验证能力的记录格式

每项新实验必须记录：

- 验证编号。
- 日期和账号区域。
- 平台版本或页面路径。
- 输入资料类型。
- 操作步骤。
- 实际输出。
- 失败信息。
- 结论：已验证 / 部分验证 / 未验证。
- 对架构和需求的影响。

## 7. 当前结论

项目可以先以“单主控 Agent + 工作流 + AgentArts 知识库 + 少量工具”的路线推进。多 Agent、自定义 MCP、复杂持续记忆和外部实时核验都不是第一阶段的前置条件，必须先通过实验确认价值和平台限制。
