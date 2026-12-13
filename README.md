# Hergis

## 新成员先看这里

如果你刚加入项目，不要先从产品需求文档或代码开始。请先阅读：

1. [项目上下文](docs/PROJECT_CONTEXT.md)：当前代码实际状态、系统架构、关键流程、数据与模型配置、已知限制。
2. [项目开发执行计划](DEVELOPMENT_PLAN.md)：当前阶段、团队分工、任务编号、依赖关系和完成标准。
3. [项目总设计需求](docs/PROJECT_SPEC.md)：项目要解决什么问题，以及不能违反的产品原则。
4. [待确认问题](docs/OPEN_QUESTIONS.md)：当前还没有确定或没有验证的问题。

使用 AI 助手开发时，同时阅读 [CLAUDE.md](CLAUDE.md) 中的命令、约定和部署注意事项。

当前运行方式（2026-12-01）：Go 后端在本地分派风险研判、紧急止损、证据整理、知识查询和报告任务，直接调用 DeepSeek 等兼容模型接口。知识库使用仓库内公共 Markdown；不再依赖华为 AgentArts、云端工作流或临时隧道。启动和配置以 [backend/README.md](backend/README.md) 为准。

Hergis 是一个面向个人用户和组织机构的通用型智能反诈 Agent 平台。项目第一阶段优先服务高校学生，重点覆盖兼职刷单、虚假招聘、冒充老师或同学、游戏交易、冒充客服和贷款等高发场景，但产品设计不局限于校园反诈。

项目的核心不是“让大模型回答一次问题”，而是让 Agent 围绕一个案件持续调查：理解用户描述，提取事实，识别信息缺口，主动追问，检索可信知识，评估风险，必要时触发紧急干预，并生成可解释、可跟踪的调查报告。

## 项目目标

1. 建立可以独立运行、按需选择模型供应商的反诈调查流程；原 AgentArts 比赛方案保留为历史记录。
2. 建设具备真实产品基础的反诈调查平台，而不是一次性聊天 Demo。
3. 建立可长期维护的需求、Agent 行为、数据安全和验收基线。

## 核心业务闭环

```text
创建案件 → 描述情况/上传材料 → Agent 提取事实
→ 主动追问缺失信息 → 知识与工具核验
→ 风险评估 → 紧急干预或行动计划
→ 调查报告 → 持续跟踪/归档
```

## 产品原则

- Agent 优先：必须产生可解释的业务行为，不只是生成文字。
- 主动调查：信息不足时追问，不能在证据不足时给出确定性结论。
- 证据优先：区分用户事实、提取内容、外部来源、推测和未核实信息。
- 安全优先：转账、验证码泄露、远程控制等情况优先止损。
- 可解释、可追踪、可扩展：风险等级、调查过程和报告版本均可回溯。

## 当前范围

当前目录包含项目需求文档、Go 后端公共接口和反诈调查工作台前端。已支持案件、调查消息、风险摘要、时间线、证据上传、报告版本、本地资料检索和直接模型调用；真实模型效果需填写密钥后验证。

## 文档导航

| 文档 | 用途 |
| --- | --- |
| [PROJECT_SPEC.md](docs/PROJECT_SPEC.md) | 项目总设计需求基线，所有后续工作优先依据本文件 |
| [PROJECT_CONTEXT.md](docs/PROJECT_CONTEXT.md) | 当前代码状态、架构、关键流程、数据模型和已知限制 |
| [MULTIMODAL_UPLOAD.md](docs/MULTIMODAL_UPLOAD.md) | 图片视觉解析、录音转写和上传体验改造说明 |
| [PRD.md](docs/PRD.md) | 具备唯一编号的详细功能需求和验收标准 |
| [BUSINESS_FLOW.md](docs/BUSINESS_FLOW.md) | 用户旅程、案件流程、追问、核验、干预和异常流程 |
| [AGENT_REQUIREMENTS.md](docs/AGENT_REQUIREMENTS.md) | 主控 Agent、调查状态、追问、工具、风险分析和报告要求 |
| [UI_REQUIREMENTS.md](docs/UI_REQUIREMENTS.md) | 工作台、对话、报告、案件管理和时间线页面要求 |
| [SECURITY_REQUIREMENTS.md](docs/SECURITY_REQUIREMENTS.md) | 隐私、文件、Prompt Injection、工具和审计安全要求 |
| [MVP_SCOPE.md](docs/MVP_SCOPE.md) | P0/P1/P2范围、阶段依赖、验收和非目标 |
| [AGENTARTS_VALIDATION.md](docs/AGENTARTS_VALIDATION.md) | 历史 AgentArts 平台验证记录，非当前部署前提 |
| [OPEN_QUESTIONS.md](docs/OPEN_QUESTIONS.md) | 需求歧义、产品决策和平台验证事项 |
| [API_CONTRACT.md](docs/API_CONTRACT.md) | 前端、Go 后端和模型服务之间的公共接口契约 |
| [backend/README.md](backend/README.md) | Go 后端启动、配置和接口调用说明 |
| [frontend/README.md](frontend/README.md) | 前端页面启动和联调说明 |
| [CLAUDE.md](CLAUDE.md) | AI 助手开发约定、命令、代码地图和部署注意事项 |

## 当前项目状态

- 阶段：第二阶段公共接口与反诈调查工作台开发。
- 模型接入：本地调度 + DeepSeek 默认配置，支持替换兼容服务；华为配置不再由启动入口读取。
- 产品版本：v0.2-local-agents。
- 当前已完成：Go 服务、`/healthz`、兼容接口 `/api/chat`、案件及消息流接口、案件时间线、证据保存、本地七篇资料检索和模拟模型回归测试。
- 当前已完成：前端案件列表、调查对话、风险摘要和基础响应式工作台。
- 当前已完成：图片视觉解析（失败回退本机 OCR）、录音转 WAV 分段识别、多选/拖拽/粘贴上传和上传进度；2026-12-13 已部署。
- 下一步：用真实中文截图和录音做质量评估；按需完善报告页面、录音留存和前端自动化测试。

## 后续开发约束

任何开发任务开始前，必须阅读本 README、[PROJECT_SPEC.md](docs/PROJECT_SPEC.md) 和相关专项文档。需求编号、验收标准和开放问题必须保持一致；发现冲突时先记录并确认，不得直接改变核心产品决策。
