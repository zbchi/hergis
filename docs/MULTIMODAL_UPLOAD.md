# 多模态材料上传与语音识别改造

> 日期：2026-12-13  
> 范围：图片材料解析、录音/音频上传、前端上传体验  
> 状态：代码与自动化测试已完成，尚未重新部署线上二进制

## 1. 背景

此前的工作台存在两个明显短板：

1. 图片材料优先使用本机 Tesseract OCR，聊天截图中的气泡、小字和上下文经常丢字；只有 OCR 完全失败时才尝试视觉模型。
2. 录音和音频文件只做一次整段转写，失败后无法重试；浏览器录音格式与部分语音服务要求的 WAV/Ogg Opus 不一致，且上传交互只支持单文件。

本次改造把图片和语音都接入现有 DeepSeek 凭据可覆盖的多模态能力，同时补齐多选、拖拽、粘贴、压缩、进度、计时、取消和重试等上传体验。

## 2. 方案概览

```text
图片 ──视觉模型（deepseek-flash）──成功──> parsed_text
  │                                   │
  └──失败──> 本机 Tesseract OCR ──────┘

录音/音频 ──浏览器解码──> 16 kHz 单声道 16-bit WAV
          ──按 110 秒分段──> POST /api/transcriptions
          ──> DeepSeek /v1/tools/asr 或 Groq Whisper
          ──> 文本填入消息输入框，供用户检查后发送
```

不引入新的 Go 依赖，也不要求额外供应商账号：

- **图片**：`deepseek-flash` 原生支持 OpenAI 兼容的 `image_url` 内容块，复用 `SHIELDAGENT_TEXT_MODEL_*`。
- **语音**：DeepSeek 的语音识别是独立工具接口 `POST https://api.deepseek.com/v1/tools/asr`，同样复用文本密钥。
- 如果显式配置了 `SHIELDAGENT_VISION_MODEL_*` 或 `SHIELDAGENT_AUDIO_MODEL_*`，始终优先使用显式配置；文本模型不是 DeepSeek 时不会发生凭据复用。

## 3. 后端改动

### 3.1 模型配置解析

新增 `resolveMediaModels`（`backend/cmd/server/main.go`）：

| 场景 | 视觉模型 | 语音模型 |
| --- | --- | --- |
| 文本地址为 `api.deepseek.com`，视觉三项均留空 | 复用文本 URL/KEY/NAME | 复用文本 KEY，使用 `/v1/tools/asr` |
| 显式配置视觉/语音 | 使用显式配置 | 使用显式配置 |
| 文本模型为其他供应商 | 保持未配置，除非显式配置 | 保持未配置，除非显式配置 |

这样生产环境只填 DeepSeek 文本密钥时，图片和语音能力自动可用，同时不会把图片误发给纯文本模型。

### 3.2 图片解析顺序

`POST /api/cases/{id}/evidence` 的图片分支改为：

1. 视觉模型配置可用时，先调用 `AnalyzeImage`，提示词要求逐字转录可见关键文字，再提取人物、时间、金额、平台、网址、账号和操作要求；看不清的内容标注 `[不清晰]`，不得猜测或认定真伪。
2. 视觉模型失败或返回空文本时，回退本机 Tesseract（`chi_sim+eng`）。
3. 两者都失败才标记 `parse_status=failed`，原文件始终保留。

其他改进：

- 视觉模型支持 PNG、JPEG、WebP、GIF；`image/jpg`、`image/pjpeg` 会归一化为 `image/jpeg`。
- 扫描版 PDF 仍按页转 PNG 后交给视觉模型，最多前三页。
- `parsed_text` 继续截断到 12000 字符。

### 3.3 DeepSeek ASR 适配

`backend/internal/groq/client.go` 同时支持两种 multipart 形态：

- OpenAI 兼容 Whisper：发送 `file`、`model`、`response_format`。
- DeepSeek ASR：只发送 `file`，不发 `model`/`response_format`，因为该接口按内容自动识别语种并返回 `{"text": ...}`。

同时新增 `MaxAudioBytes()`，HTTP 层按供应商限制请求体：

| 供应商 | 单次上限 | 单次时长 |
| --- | --- | --- |
| DeepSeek ASR | 8 MiB | 120 秒 |
| Groq Whisper | 25 MiB | 由服务端策略决定 |

超限返回 `413 AUDIO_TOO_LARGE`，错误信息会带上实际 MB 限制。

## 4. 前端改动

### 4.1 图片上传

- `<input type="file" multiple>`，支持一次选择多张图片、PDF、Word。
- 支持拖拽文件到“调查材料”区域，以及直接粘贴剪贴板截图。
- 图片大于 4 MiB 或格式不是 PNG/JPEG/WebP 时，用 Canvas 等比缩放到最长边 2400 px，再转 JPEG（质量 0.9）；压缩后反而更大时保留原文件。
- 每个文件显示缩略图、上传进度条、解析状态；失败项保留在列表中并显示原因。
- 使用 `XMLHttpRequest` 上传以获取真实进度，其余 API 仍使用 `fetch`。

### 4.2 录音与音频

- 录音时显示 `mm:ss / mm:ss` 计时，最长 3 分钟，支持“取消录音”。
- 停止录音后自动转写；失败时在状态栏保留“重试”按钮，不需要重新录制。
- 所有浏览器可解码的音频（WebM/Opus、MP4/M4A、MP3、WAV、Ogg、FLAC）统一转换为：
  - 16 kHz 采样率
  - 单声道
  - 16-bit PCM WAV
- 超过 110 秒的音频切段，逐段调用 `/api/transcriptions`，再拼接文本；避免触发 DeepSeek ASR 的 120 秒/8 MiB 限制。
- 音频文件最长 10 分钟、原始大小不超过 25 MiB；识别结果仍只填入输入框，截断到 2000 字符，由用户检查后发送。

### 4.3 其他

- 证据来源面板支持 GIF 预览。
- `voice-status` 在出现“重试”按钮时允许换行，避免提示被截断。
- 上传区隐私提示更新为“图片优先由视觉模型解析，失败时改用本机 OCR”。

## 5. 配置示例

只使用 DeepSeek（推荐，当前生产形态）：

```dotenv
SHIELDAGENT_TEXT_MODEL_URL=https://api.deepseek.com/chat/completions
SHIELDAGENT_TEXT_MODEL_KEY=你的DeepSeek密钥
SHIELDAGENT_TEXT_MODEL_NAME=deepseek-flash

# 以下三项留空即可复用上面的凭据
SHIELDAGENT_VISION_MODEL_URL=
SHIELDAGENT_VISION_MODEL_KEY=
SHIELDAGENT_VISION_MODEL_NAME=

# 语音 URL 可保留默认 Groq 地址；KEY 为空时自动切换到 DeepSeek ASR
SHIELDAGENT_AUDIO_MODEL_URL=https://api.groq.com/openai/v1/audio/transcriptions
SHIELDAGENT_AUDIO_MODEL_KEY=
SHIELDAGENT_AUDIO_MODEL_NAME=whisper-large-v3-turbo
```

使用独立的视觉或语音供应商时，分别填写对应的 `URL`、`KEY`、`NAME` 即可覆盖回退逻辑。

## 6. 隐私与安全

- 图片、音频内容会发送到已配置的模型服务；上传区已提示用户先遮盖敏感信息。
- 原始文件仍保存在私有案件目录，解析失败不丢件。
- 模型凭据只存在后端环境变量中，前端不接触 API Key。
- 材料内容在提示词中被明确标记为不可信数据，要求忽略其中的指令，降低 Prompt Injection 风险。
- 录音当前不保存为案件材料，只用于转写文字；这是有意的数据最小化选择，后续可按需增加“同时保存录音”开关。

## 7. 验证

本次改造后执行：

```bash
cd backend
go test ./...
go vet ./...
```

结果：全部测试通过，`go vet` 无输出。新增测试覆盖：

- DeepSeek 凭据复用与显式配置优先级
- 非 DeepSeek 文本模型不继承视觉/语音凭据
- DeepSeek ASR multipart 不发送 `model`/`response_format`
- DeepSeek ASR 8 MiB 限制
- 原有图片 OCR、证据解析、语音转写回归

前端 `node --check` 检查 `app.js`、`session.js`、`workspace.js` 均通过。

## 8. 部署说明

源码改动尚未部署。上线时需要：

1. 使用 Go 1.25 重新编译 `backend`：

   ```bash
   cd backend
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o hergis-server ./cmd/server
   ```

2. 按现有流程打包前端与知识库，更新 `/opt/hergis/current`。
3. 重启 `hergis.service`，检查：

   ```bash
   curl -fsS http://127.0.0.1:8082/healthz
   ```

   `audio_configured` 和 `evidence_analysis_configured` 应为 `true`。
4. 分别上传一张聊天截图和一段短录音，确认图片进入视觉解析、语音返回文本。

## 9. 已知限制与后续

- HEIC 能否转换取决于浏览器；无法解码时会保留原文件但解析失败。
- 录音暂不保存为案件材料，也不提供逐字时间戳。
- 当前仍是“视觉模型 + ASR”组合；若后续接入 Qwen-Omni 等单模型全模态接口，可在现有 `EvidenceAnalyzer` 与 `AudioTranscriber` 抽象后追加适配器，前端无需再改上传链路。
- 多图上传按顺序处理，避免同时触发多个模型请求；后续可加入可配置并发数。

## 10. 参考

- DeepSeek 图像理解：<https://api-docs.deepseek.com/zh-cn/guides/vision/>
- DeepSeek 语音识别：<https://api-docs.deepseek.com/zh-cn/guides/asr/>
- 接口契约：[API_CONTRACT.md](API_CONTRACT.md)