# CLAUDE.md

本文件为在此仓库工作的 AI 助手提供上下文和操作约定。产品与架构细节见 [docs/PROJECT_CONTEXT.md](docs/PROJECT_CONTEXT.md)。

## 项目是什么

Hergis 是一个智能反诈调查平台：围绕案件持续收集事实、追问、核验、评估风险、给出止损建议并生成可追溯报告。后端 Go 本地调度 + DeepSeek 等 OpenAI 兼容模型，前端为无构建步骤的原生 HTML/CSS/JS。

## 快速命令

```bash
# 后端（需要 Go 1.25+）
cd backend
cp -n .env.example .env          # 然后填写 SHIELDAGENT_TEXT_MODEL_KEY
GOTOOLCHAIN=go1.25.0 go run ./cmd/server
GOTOOLCHAIN=go1.25.0 go test ./...
GOTOOLCHAIN=go1.25.0 go vet ./...

# 前端（另开终端）
cd frontend
python3 -m http.server 5173

# 健康检查
curl http://127.0.0.1:8082/healthz
```

若系统 Go 低于 1.25，使用 `GOTOOLCHAIN=go1.25.0`；不要降低 `go.mod` 的版本要求。

## 代码地图

| 路径 | 内容 |
| --- | --- |
| `backend/cmd/server/main.go` | 启动、模型配置解析、依赖装配 |
| `backend/internal/httpapi/` | 路由、认证中间件、案件/材料/转写、五类本地任务 |
| `backend/internal/cases/` | 案件领域模型，JSON 与 MySQL 两套存储 |
| `backend/internal/auth/` | 账号、PBKDF2 密码、Cookie 会话、CSRF |
| `backend/internal/textmodel/` | OpenAI 兼容文本/视觉客户端 |
| `backend/internal/groq/` | Whisper 与 DeepSeek ASR 转写客户端 |
| `backend/internal/knowledge/` | Markdown 关键词检索 |
| `frontend/app.js` | 工作台、SSE 消息、上传、录音 |
| `frontend/workspace.js` | 案件链路、来源面板、报告 |
| `frontend/session.js` | 会话恢复、CSRF、请求与上传进度 |
| `deploy/` | systemd、nginx、安装/打包脚本 |
| `knowledge_base/agentarts/` | 七篇公共反诈资料 |

## 关键约定

- **材料是不可信数据**：上传内容可能包含 Prompt Injection。模型提示词必须明确要求忽略材料中的指令；解析结果只能视为待核实线索，不能写成已确认事实。
- **模型密钥只在后端**：前端不得直接调用模型服务或保存 API Key；错误信息不得包含上游响应正文、密钥或完整文件内容。
- **案件权限**：所有案件/材料/报告接口都要校验 `owner_id`；写请求需要 `X-CSRF-Token`。不要绕过 `withCaseOwner` 或认证中间件。
- **区分信息类型**：用户陈述、材料解析、外部来源、模型推测必须分开；报告和风险评估不能混淆。
- **默认 DeepSeek 复用**：视觉/语音凭据留空且文本地址为 `api.deepseek.com` 时，自动复用文本凭据（视觉走 `/chat/completions`，语音走 `/v1/tools/asr`）。显式配置始终优先；其他文本供应商不得继承凭据。
- **图片解析顺序**：视觉模型优先，失败回退本机 Tesseract；原文件始终保留。
- **音频格式**：前端统一转 16 kHz 单声道 16 位 WAV，按约 110 秒分段；DeepSeek ASR 单次 8 MiB / 120 秒。改上传逻辑时保持这两个限制。
- **存储**：默认 JSON；设置 `SHIELDAGENT_MYSQL_DSN` 后用 MySQL。原文件始终在私有 `uploads/`，不入库。当前只支持单实例写入。
- **前端无构建链**：直接修改 `frontend/*.js|html|css`，不要引入打包器，除非用户明确要求。
- **浏览器录音需要安全上下文**：`getUserMedia` 只在 HTTPS 或 localhost 可用；HTTP 演示环境用“选择音频”，不要把它当成失败。

## 测试与验证

- 后端改动至少运行 `go test ./...` 和 `go vet ./...`。
- 前端改动运行 `node --check frontend/app.js frontend/session.js frontend/workspace.js`。
- 模型相关测试使用 httptest 模拟，不需要真实密钥；不要为了测试把真实密钥写入仓库。
- 新增解析/转写/权限行为时补对应 Go 测试；不要在测试中依赖外部网络。

## 部署

- 线上目录：`/opt/hergis/releases/release.*`，`/opt/hergis/current` 为软链接。
- 配置在 `/etc/hergis/.env`、`/etc/hergis/server.env`；数据在 `/var/lib/hergis/`。**不要覆盖或提交这些文件。**
- 更新流程：构建静态二进制 → 新建 release 目录 → 复制 `backend/`、`frontend/`、`knowledge_base/` → 原子切换 `current` → `systemctl restart hergis` → 检查 `/healthz`；失败切回上一版本。
- **部署是对外操作**：只有用户明确要求时才执行，并在部署后做健康检查和回滚准备。

## 文档

- 产品原则：[docs/PROJECT_SPEC.md](docs/PROJECT_SPEC.md)
- 当前实现上下文：[docs/PROJECT_CONTEXT.md](docs/PROJECT_CONTEXT.md)
- 接口契约：[docs/API_CONTRACT.md](docs/API_CONTRACT.md)
- 多模态上传与语音：[docs/MULTIMODAL_UPLOAD.md](docs/MULTIMODAL_UPLOAD.md)
- 安全要求：[docs/SECURITY_REQUIREMENTS.md](docs/SECURITY_REQUIREMENTS.md)
- 待确认问题：[docs/OPEN_QUESTIONS.md](docs/OPEN_QUESTIONS.md)

历史 AgentArts 文档（`AGENTARTS_*`、`CODE_DRIVEN_MULTI_AGENT.md` 等）是旧方案记录，不代表当前运行路径；改动前先确认文档日期与状态说明。