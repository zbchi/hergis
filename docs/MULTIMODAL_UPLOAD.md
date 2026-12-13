# 多模态材料上传与语音识别改造

> 日期：2026-12-13  
> 范围：图片材料解析、录音/音频上传、前端上传体验  
> 状态：代码、自动化测试与线上部署均已完成（2026-12-13）

## 使用指南（先看这里）

图片分析和录音分析都围绕“当前案件”工作。先登录并进入一个案件，再上传材料或录音；分析结果会进入本案的调查上下文。

### 1. 图片分析怎么用

适用材料：聊天截图、转账记录、招聘广告、客服对话、网页或 App 截图、合同/通知照片。

操作步骤：

1. 打开案件，在右侧“调查材料”区域点击“上传”。
2. 选择一张或多张图片；也可以直接把图片拖进“调查材料”区域，或复制截图后在页面内粘贴。
3. 等待缩略图旁的进度条完成。状态显示“已解析：xxx.png”表示解析成功；显示“已保存：xxx.png · 原因”表示原图已保存但解析失败。
4. 点击“查看解析内容”，对照原图检查模型提取的文字和要素。
5. 需要让 Agent 结合材料分析时，点击“加入对话分析”，解析文字会填入输入框；补充一句你的问题再发送，例如：
   - “请结合这张聊天截图，判断这是不是刷单诈骗。”
   - “截图里对方要求我下载哪个 App？有哪些风险信号？”
   - “这是招聘方发来的合同，帮我看看有没有异常收费。”
6. 分析回复里引用了材料时，可以点“核对原材料”回到原图，逐条比对。

建议：

- 尽量上传完整聊天上下文，不要只截一句话；完整截图更容易判断对方身份、话术和转账要求。
- 先用文字补充背景，例如“这是兼职群里的管理员私聊我”，Agent 的判断会更准确。
- 上传前遮盖密码、验证码、完整银行卡号、身份证号和无关的个人信息。
- 图片解析结果只是“待核实线索”，不是对材料真伪的认定；涉及转账、身份和网址时务必对照原图。

支持格式与限制：

- PNG、JPEG、WebP、GIF；PDF、DOC、DOCX 也可上传。
- 单文件不超过 10 MB；大图会在浏览器本地压缩到最长边约 2400 px 后再上传。
- 支持多选、拖拽和粘贴；多张图片按顺序解析。
- 旧材料不会因为本次升级自动重新解析，需要重新上传才会走视觉模型。

### 2. 录音分析怎么用

适用场景：电话录音、语音消息、与对方沟通的现场录音，或你自己口述案情。

操作步骤：

1. 在输入框下方点击“录音”，浏览器询问时允许使用麦克风。
2. 说话，状态栏会显示录音计时；最长 3 分钟。再次点击“结束录音”开始识别。
3. 识别完成后，文字会填入消息输入框，并提示“识别完成，请检查文本后发送”。
4. 检查并修改识别文字，确认无误后按发送，让 Agent 结合这段陈述分析。
5. 也可以点击“选择音频”，上传已有音频文件，流程相同。

> 浏览器麦克风只在 HTTPS 或 localhost 下可用。当前 HTTP IP 演示环境请使用“选择音频”上传已录好的文件；需要现场录音时先配置域名和 HTTPS。

录音过程中的操作：

- 点“取消录音”会立即停止并丢弃本次录音，不会发起识别。
- 识别失败时，状态栏会显示失败原因和“重试”按钮；点“重试”会重新识别同一段音频，不需要重录。
- 音频较长时会自动分段识别，状态栏显示“正在识别第 1/2 段……”。

支持格式与限制：

- 浏览器可解码的音频：WebM/Opus、M4A/MP4、MP3、WAV、Ogg、FLAC。
- 音频文件最长 10 分钟、原始大小不超过 25 MB；录音最长 3 分钟。
- 上传前会统一转换为 16 kHz 单声道 16 位 WAV，并按约 110 秒分段，以适配语音服务限制。

注意：

- 当前录音**只用于转写文字，不会保存为案件材料**。如果录音本身需要留存取证，请自行保存原始文件。
- 转写不区分说话人，也不会自动判断哪句话是对方说的；发送前最好补一句“前面是对方说的，后面是我说的”。
- 转写可能受口音、背景噪音、通话音质影响；关键金额、账号和网址请人工核对。

### 3. 图片和录音如何参与风险分析

- 图片解析出的 `parsed_text` 会作为本案材料保存，可被后续对话、证据整理和报告引用。
- 录音转写的文字进入消息输入框，发送后成为一条普通用户消息；Agent 会把它当作你的陈述，而不是已核验事实。
- 两者都不会被当作“已确认事实”：报告和风险摘要会区分用户陈述、材料解析内容和外部来源，仍需要人工核对原件。
- 想让 Agent 同时看图片和录音：先上传图片，把解析内容加入对话；再录音转写并发送，在文字里说明两者的关系。

### 4. 常见问题

| 现象 | 可能原因 | 处理方式 |
| --- | --- | --- |
| 图片显示“已保存”但没有解析内容 | 视觉模型未配置、图片格式不支持、上游超时或图片过于模糊 | 查看状态里的原因；换清晰 PNG/JPEG 重试；确认后端 `evidence_analysis_configured=true` |
| 图片解析文字缺字或串行 | 截图被裁切、压缩过度、气泡遮挡 | 上传原图或更完整的截图；不要多次转发压缩 |
| 录音按钮无反应 | 浏览器不支持录音、非 HTTPS 环境或麦克风权限被拒绝 | 允许麦克风；HTTP 演示环境改用“选择音频”；正式录音需 HTTPS |
| 录音识别失败 | 音频过长、格式无法解码、网络或语音服务异常 | 缩短到 10 分钟内；换 WAV/MP3；点“重试” |
| 识别成功但文字为空 | 音量过低、没有清晰语音 | 靠近麦克风重录，或先转成 WAV 再上传 |
| 想重新分析旧图片 | 旧材料保留原解析结果 | 重新上传同一张图片，新上传会走当前视觉模型 |

### 5. 上线后的快速自检

1. 访问 `/healthz`，确认 `evidence_analysis_configured` 和 `audio_configured` 为 `true`。
2. 新建一个测试案件，上传一张带文字的聊天截图，确认状态变为“已解析”，并能看到解析文字。
3. 录一段 5–10 秒的清晰语音，确认文字能填入输入框。
4. 发送一条“请结合刚才的截图和录音判断风险”，确认回复能引用材料和陈述。
5. 如果任一步失败，查看 `journalctl -u hergis -f` 的报错，并确认模型密钥、额度与网络正常。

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

本次改造已完成线上部署：新二进制替换 `/opt/hergis/current` 后重启 `hergis.service`，`/healthz` 已确认音频与材料解析均可用。后续更新按以下流程执行：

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