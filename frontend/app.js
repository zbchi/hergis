// API origin and authenticated fetch are shared with the login page.
const CASE_SESSIONS_KEY = "shieldagent-case-session-ids";

const form = document.querySelector("#chat-form");
const input = document.querySelector("#message-input");
const messages = document.querySelector("#messages");
const sendButton = document.querySelector("#send-button");
const clearButton = document.querySelector("#clear-button");
const newCaseButton = document.querySelector("#new-case-button");
const characterCount = document.querySelector("#character-count");
const serviceStatus = document.querySelector("#service-status");
const statusDot = serviceStatus.querySelector(".status-dot");
const caseList = document.querySelector("#case-list");
const caseTitle = document.querySelector("#case-title");
const caseMeta = document.querySelector("#case-meta");
const editTitleButton = document.querySelector("#edit-title-button");
const titleEditForm = document.querySelector("#title-edit-form");
const titleInput = document.querySelector("#title-input");
const riskCard = document.querySelector("#risk-card");
const riskLevel = document.querySelector("#risk-level");
const riskHint = document.querySelector("#risk-hint");
const evidenceInput = document.querySelector("#evidence-input");
const evidenceSection = document.querySelector("#evidence-section");
const recordButton = document.querySelector("#record-button");
const recordCancelButton = document.querySelector("#record-cancel-button");
const audioInput = document.querySelector("#audio-input");
const audioFileButton = document.querySelector("#audio-file-button");
const voiceStatus = document.querySelector("#voice-status");
const urgentNotice = document.querySelector("#urgent-notice");
const ACTIVE_CASE_KEY = "shieldagent-active-case-id";

let sessionId = "";
let activeCase = null;
let activeSend = null;
let viewVersion = 0;
let mediaRecorder = null;
let recordingStream = null;
let recordingChunks = [];
let recordingTimer = null;
let recordingStartedAt = 0;
let recordingCancelled = false;
const MAX_AUDIO_BYTES = 25 * 1024 * 1024;
const MAX_RECORDING_MS = 3 * 60 * 1000;
const MAX_AUDIO_SECONDS = 10 * 60;
const ASR_SEGMENT_SECONDS = 110;
const MAX_EVIDENCE_BYTES = 10 * 1024 * 1024;

function getCaseSessions() {
  try {
    return JSON.parse(localStorage.getItem(CASE_SESSIONS_KEY) || "{}");
  } catch {
    return {};
  }
}

function getSessionId(caseId) {
  const sessions = getCaseSessions();
  if (sessions[caseId]) return sessions[caseId];
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return `web-${Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("")}`;
}

function saveSessionId(caseId, value) {
  const sessions = getCaseSessions();
  sessions[caseId] = value;
  localStorage.setItem(CASE_SESSIONS_KEY, JSON.stringify(sessions));
}

function setServiceStatus(state, text) {
  statusDot.className = `status-dot ${state}`;
  serviceStatus.lastElementChild.textContent = text;
}

function scrollToMessage(message, behavior = "instant") {
  if (!message || !messages.contains(message)) return;
  const top = messages.scrollTop + message.getBoundingClientRect().top - messages.getBoundingClientRect().top;
  messages.scrollTo({ top: Math.max(0, top), behavior });
}

function appendMessage(role, text) {
  if (role === "user") messages.querySelector(".welcome-message")?.remove();
  const message = document.createElement("div");
  message.className = `message ${role}`;

  if (role === "assistant") {
    message.innerHTML = `
      <div class="assistant-avatar" aria-hidden="true">H</div>
      <div class="message-body">
        <p class="message-author">Hergis</p>
        <p></p>
      </div>
    `;
    message.querySelector("p:last-child").textContent = text;
  } else {
    message.textContent = text;
  }

  messages.appendChild(message);
  messages.scrollTop = messages.scrollHeight;
  return message;
}

function appendFollowupQuestions(questions) {
  // Compatibility for older records whose question was stored separately.
  // New replies already contain the question and need no additional UI.
  const question = Array.isArray(questions) ? questions.find(item => typeof item === "string" && item.trim()) : "";
  if (!question) return;
  const message = [...messages.querySelectorAll(".message.assistant")].at(-1);
  const body = message?.querySelector(".message-body > p:last-of-type");
  if (!body || /[？?]/.test(body.textContent)) return;
  body.textContent += "\n\n" + question.trim();
}

function appendTyping() {
  const typing = document.createElement("div");
  typing.className = "message assistant typing";
  typing.innerHTML = `
    <div class="assistant-avatar" aria-hidden="true">H</div>
    <div class="message-body">正在分析你提供的信息……</div>
  `;
  messages.appendChild(typing);
  messages.scrollTop = messages.scrollHeight;
  return typing;
}

function appendSourceLinks(message, sources) {
  if (!message || !Array.isArray(sources) || !sources.length) return;
  const details = document.createElement("details");
  details.className = "message-sources";
  const summary = document.createElement("summary");
  summary.textContent = "参考官方资料";
  const list = document.createElement("div");
  list.className = "message-source-list";
  for (const source of sources) {
    let url;
    try { url = new URL(source.url); } catch { continue; }
    if (url.protocol !== "https:" && url.protocol !== "http:") continue;
    const link = document.createElement("a");
    link.href = url.href;
    link.textContent = source.title || url.hostname;
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    list.appendChild(link);
  }
  if (!list.childElementCount) return;
  details.append(summary, list);
  message.querySelector(".message-body").appendChild(details);
}

function errorMessage(data, fallback) {
  return data?.error?.message || data?.error || fallback;
}

async function request(path, options = {}) {
  const response = await HergisAuth.request(path, options);
  const data = await response.json().catch(() => ({}));
  if (!response.ok) {
    const error = new Error(errorMessage(data, "后端请求失败"));
    error.code = data?.error?.code;
    throw error;
  }
  return data;
}

function streamError(message, code) {
  const error = new Error(message);
  error.code = code;
  return error;
}

async function streamCaseMessage(caseId, message, currentSessionId, signal, onDelta) {
  const response = await HergisAuth.request(`/api/cases/${encodeURIComponent(caseId)}/messages/stream`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
    body: JSON.stringify({ message, session_id: currentSessionId }),
    signal,
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw streamError(errorMessage(data, "后端请求失败"), data?.error?.code);
  }
  if (!response.body || !response.headers.get("content-type")?.toLowerCase().includes("text/event-stream")) {
    throw streamError("后端未返回流式响应，本次分析未完成", "INVALID_STREAM");
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder("utf-8");
  let pending = "";
  try {
    while (true) {
      const { value, done } = await reader.read();
      pending += decoder.decode(value || new Uint8Array(), { stream: !done });
      let boundary;
      while ((boundary = /\r?\n\r?\n/.exec(pending))) {
        const frame = pending.slice(0, boundary.index);
        pending = pending.slice(boundary.index + boundary[0].length);
        let eventName = "";
        const dataLines = [];
        for (const line of frame.split(/\r?\n/)) {
          if (line.startsWith("event:")) eventName = line.slice(6).trim();
          else if (line.startsWith("data:")) dataLines.push(line.slice(5).trimStart());
        }
        if (!eventName && !dataLines.length) continue;
        let payload;
        try { payload = JSON.parse(dataLines.join("\n")); }
        catch { throw streamError("流式响应格式无效，本次分析未完成", "INVALID_STREAM"); }
        if (eventName === "delta") {
          if (typeof payload?.text !== "string") throw streamError("流式正文格式无效", "INVALID_STREAM");
          onDelta(payload.text);
        } else if (eventName === "done") {
          if (typeof payload?.reply !== "string" || !payload.reply.trim()) throw streamError("完整回复格式无效", "INVALID_STREAM");
          return payload;
        } else if (eventName === "error") {
          throw streamError(typeof payload?.message === "string" ? payload.message : "本次分析未完成", payload?.code);
        }
      }
      if (done) throw streamError("连接中断，本次分析未完成", "STREAM_INTERRUPTED");
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
}

async function checkBackend() {
  try {
    const data = await request("/healthz");
    if (data.status === "ok" && data.model_configured) {
      setServiceStatus("online", "调查助手已连接");
    } else if (data.status === "ok") {
      setServiceStatus("pending", "AI 暂未连接");
      serviceStatus.title = "服务已启动，请填写文本模型的 API 密钥后开始分析。";
    }
  } catch {
    setServiceStatus("offline", "暂时无法连接服务");
  }
}

function formatDate(value) {
  if (!value) return "";
  return new Date(value).toLocaleString("zh-CN", {
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function statusLabel(value) {
  return { pending: "待调查", investigating: "调查中", reported: "已生成报告", tracking: "持续跟踪", archived: "已归档" }[value] || "状态未知";
}

function formatSize(value) {
  if (!Number.isFinite(Number(value))) return "大小未知";
  const size = Number(value);
  return size < 1048576 ? Math.max(1, Math.round(size / 1024)) + " KB" : (size / 1048576).toFixed(1) + " MB";
}

function riskLabel(value) {
  return {
    low: "低风险",
    medium: "中风险",
    high: "高风险",
    emergency: "紧急风险",
  }[value] || "待进一步确认";
}

function renderList(elementId, values, emptyText = "暂无记录") {
  const element = document.querySelector(`#${elementId}`);
  element.replaceChildren();
  const items = Array.isArray(values) && values.length ? values : [emptyText];
  items.forEach((value) => {
    const item = document.createElement("li");
    item.textContent = value;
    if (value === emptyText) item.className = "muted-item";
    element.appendChild(item);
  });
}

function renderAssessment(assessment) {
  const level = assessment?.risk_level || null;
  riskLevel.textContent = riskLabel(level);
  riskCard.dataset.level = level || "unknown";
  riskHint.textContent = level
    ? "以上判断来自当前已保存的调查信息，后续补充材料后可能发生变化。"
    : assessment
      ? "先把情况了解清楚，再给出判断和建议。"
      : "说说你遇到的事情，我们一起理清情况。";
  renderList("risk-signals", assessment?.risk_signals);
  if (assessment?.risk_signals?.length) {
    for (const [index, item] of [...document.querySelector("#risk-signals").children].entries()) {
      const link = document.createElement("button");
      link.type = "button";
      link.className = "risk-signal-button";
      link.textContent = assessment.risk_signals[index];
      link.addEventListener("click", () => investigationWorkspace.showRisk(assessment.risk_signals[index]));
      item.replaceChildren(link);
    }
  }
  renderList("confirmed-facts", assessment?.confirmed_facts);
  renderList("missing-information", assessment?.missing_information);
  urgentNotice.hidden = !["high", "emergency"].includes(level);
}

function renderEvidence(items) {
  const element = document.querySelector("#evidence-list");
  element.replaceChildren();
  if (!items?.length) {
    const empty = document.createElement("li");
    empty.className = "muted-item";
    empty.textContent = "暂无材料";
    element.appendChild(empty);
    return;
  }
  items.forEach((item) => {
    const entry = document.createElement("li");
    const title = document.createElement("div");
    title.textContent = item.file_name + " · " + formatSize(item.size) + " · " + formatDate(item.created_at);
    entry.appendChild(title);
    const status = document.createElement("p");
    status.className = item.parse_status === "parsed" ? "evidence-parse-status parsed" : "evidence-parse-status";
    status.textContent = item.parse_status === "parsed" ? "资料已解析" : item.parse_error || "资料未解析";
    entry.appendChild(status);
    const sourceButton = document.createElement("button");
    sourceButton.type = "button";
    sourceButton.className = "source-ref-button";
    sourceButton.textContent = "核对原材料 ↗";
    sourceButton.addEventListener("click", () => investigationWorkspace.openSource({ type: "evidence", id: item.id }));
    entry.appendChild(sourceButton);
    if (item.parsed_text) {
      const details = document.createElement("details");
      details.className = "evidence-analysis";
      const summary = document.createElement("summary");
      summary.textContent = "查看解析内容";
      const text = document.createElement("p");
      text.textContent = item.parsed_text;
      const useButton = document.createElement("button");
      useButton.type = "button";
      useButton.className = "evidence-use-button";
      useButton.textContent = "加入对话分析";
      useButton.addEventListener("click", () => {
        const prompt = "请结合以下调查材料进行分析：\n" + item.parsed_text;
        input.value = prompt.slice(0, 2000);
        input.dispatchEvent(new Event("input"));
        input.focus();
        setVoiceStatus(prompt.length > 2000 ? "已填入解析内容的前 2000 字。" : "解析内容已填入输入框，请检查后发送。");
      });
      details.append(summary, text, useButton);
      entry.appendChild(details);
    }
    element.appendChild(entry);
  });
}

async function loadTimeline(caseId) {
  const data = await request(`/api/cases/${encodeURIComponent(caseId)}/timeline`);
  if (activeCase?.id !== caseId) return;
  const list = document.querySelector("#timeline-list");
  list.replaceChildren();
  const items = (data.items || []).slice();
  if (activeCase && !items.some((item) => item.type === "case_created")) {
    items.push({ id: activeCase.id, type: "case_created", title: "创建案件", created_at: activeCase.created_at });
  }
  items.sort((a, b) => new Date(a.created_at) - new Date(b.created_at));
  if (!items.length) { list.innerHTML = "<li class=\"muted-item\">暂无调查记录</li>"; return; }
  items.forEach((item) => {
    const entry = document.createElement("li");
    const title = document.createElement("strong");
    const time = document.createElement("time");
    title.textContent = item.title || "调查记录";
    time.textContent = formatDate(item.created_at);
    entry.append(title, time);
    list.appendChild(entry);
  });
}

function renderMessages(items, followupQuestions = [], sources = []) {
  messages.replaceChildren();
  if (!items?.length) {
    const welcome = document.createElement("div");
    welcome.className = "welcome-message";
    welcome.innerHTML = `
      <div class="assistant-avatar" aria-hidden="true">H<span class="avatar-spark">✳</span></div>
      <div class="welcome-copy">
        <p class="welcome-kicker">YOUR SAFETY, A LITTLE CLEARER.</p>
        <h3>别急着相信，<br /><span>我们一起核实。</span></h3>
        <p class="welcome-description">无论是可疑的消息，还是拿不准的转账要求。<br class="desktop-break" />把情况告诉 Hergis，一起梳理线索，找到安全的下一步。</p>
        <div class="welcome-steps" aria-label="调查流程"><span><b>01</b>描述情况</span><i aria-hidden="true"></i><span><b>02</b>梳理线索</span><i aria-hidden="true"></i><span><b>03</b>行动建议</span></div>
      </div>
    `;
    messages.appendChild(welcome);
    return;
  }

  items.forEach((item) => {
    const node = appendMessage(item.role === "assistant" ? "assistant" : "user", item.content);
    if (item.id) node.dataset.messageId = item.id;
  });
  appendSourceLinks([...messages.querySelectorAll(".message.assistant")].at(-1), sources);
  const latestUserMessage = [...messages.querySelectorAll(".message.user")].at(-1);
  appendFollowupQuestions(followupQuestions);
  scrollToMessage(latestUserMessage);
}

function renderCaseList(items) {
  const current = items?.find(item => item.id === activeCase?.id);
  if (current) {
    activeCase.title = current.title;
    caseTitle.textContent = current.title;
  }
  caseList.replaceChildren();
  if (!items?.length) {
    const empty = document.createElement("p");
    empty.className = "panel-placeholder";
    empty.innerHTML = '<span class="empty-case-icon" aria-hidden="true">＋</span><strong>还没有调查记录</strong><span>从一条可疑信息开始，<br />让每次判断更有依据。</span>';
    caseList.appendChild(empty);
    return;
  }

  items.forEach((item) => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = `case-item ${item.id === activeCase?.id ? "active" : ""}`;
    button.title = item.title;
    button.innerHTML = `<strong></strong><span></span><em></em>`;
    button.querySelector("strong").textContent = item.title;
  button.querySelector("span").textContent = `${riskLabel(item.risk_level)} · ${statusLabel(item.status)}`;
    button.querySelector("em").textContent = formatDate(item.updated_at);
    button.addEventListener("click", () => loadCase(item.id).catch((error) => {
      caseTitle.textContent = "无法打开案件";
      caseMeta.textContent = error.message;
      setServiceStatus("offline", "案件不存在或网络不可用");
    }));
    caseList.appendChild(button);
  });
}

async function loadCases() {
  caseList.innerHTML = "<p class=\"panel-placeholder\">正在加载案件……</p>";
  const data = await request("/api/cases");
  renderCaseList(data.items);
  if (data.items?.length && !activeCase) {
    const savedId = localStorage.getItem(ACTIVE_CASE_KEY);
    await loadCase(data.items.some((item) => item.id === savedId) ? savedId : data.items[0].id);
  }
}

async function createCase({ preserveConversation = false, signal } = {}) {
  const data = await request("/api/cases", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ title: "新的反诈调查" }),
    signal,
  });
  if (signal?.aborted) return data.case;
  await loadCase(data.case.id, { preserveConversation });
  return data.case;
}

async function loadCase(caseId, { preserveConversation = false } = {}) {
  const version = ++viewVersion;
  if (!preserveConversation) activeSend?.controller.abort();
  caseTitle.textContent = "正在打开案件…";
  const data = await request(`/api/cases/${encodeURIComponent(caseId)}`);
  if (version !== viewVersion) return;
  activeCase = data.case;
  sessionId = getSessionId(activeCase.id);
  editTitleButton.disabled = false;
  localStorage.setItem(ACTIVE_CASE_KEY, activeCase.id);
  caseTitle.textContent = activeCase.title;
  caseMeta.textContent = `案件 ${activeCase.id} · ${statusLabel(activeCase.status)} · 创建于 ${formatDate(activeCase.created_at)}`;
  if (!preserveConversation) renderMessages(data.messages, data.latest_assessment?.next_questions, data.latest_assessment?.sources);
  renderAssessment(data.latest_risk_assessment || data.latest_assessment);
  renderEvidence(data.evidence);
  await investigationWorkspace.update(data);
  if (version !== viewVersion) return;
  try { await loadTimeline(activeCase.id); } catch (error) {
    if (version !== viewVersion) return;
    const timeline = document.querySelector("#timeline-list");
    timeline.replaceChildren();
    const failure = document.createElement("li");
    failure.className = "error-item";
    failure.textContent = `时间线加载失败：${error.message}`;
    timeline.appendChild(failure);
  }
  if (version !== viewVersion) return;
  const cases = await request("/api/cases");
  if (version === viewVersion) renderCaseList(cases.items);
}

function closeTitleEditor() {
  titleEditForm.hidden = true;
  editTitleButton.hidden = false;
  caseTitle.hidden = false;
}

editTitleButton.addEventListener("click", () => {
  if (!activeCase) return;
  titleInput.value = activeCase.title;
  caseTitle.hidden = true;
  editTitleButton.hidden = true;
  titleEditForm.hidden = false;
  titleInput.focus();
  titleInput.select();
});

document.querySelector("#cancel-title-edit").addEventListener("click", closeTitleEditor);
titleEditForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const title = titleInput.value.trim();
  if (!activeCase || !title) return;
  const saveButton = titleEditForm.querySelector("[type=submit]");
  saveButton.disabled = true;
  try {
    const data = await request(`/api/cases/${encodeURIComponent(activeCase.id)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ title }),
    });
    activeCase = data.case;
    caseTitle.textContent = activeCase.title;
    caseMeta.textContent = `案件 ${activeCase.id} · ${statusLabel(activeCase.status)} · 创建于 ${formatDate(activeCase.created_at)}`;
    closeTitleEditor();
    await investigationWorkspace.update(await request(`/api/cases/${encodeURIComponent(activeCase.id)}`));
    const cases = await request("/api/cases");
    renderCaseList(cases.items);
    setServiceStatus("online", "案件名称已保存");
  } catch (error) {
    setServiceStatus("offline", `名称保存失败：${error.message}`);
  } finally {
    saveButton.disabled = false;
  }
});

function evidenceAccepted(file) {
  return file.type.startsWith("image/") || /\.(pdf|docx?)$/i.test(file.name);
}

function uploadStatusItem(file) {
  const item = document.createElement("li");
  item.className = "upload-pending";
  const thumbURL = file.type.startsWith("image/") ? URL.createObjectURL(file) : "";
  if (thumbURL) {
    const thumb = document.createElement("img");
    thumb.className = "upload-thumb";
    thumb.alt = "";
    thumb.src = thumbURL;
    item.appendChild(thumb);
  }
  const name = document.createElement("span");
  name.className = "upload-name";
  name.textContent = `等待上传：${file.name}`;
  const bar = document.createElement("div");
  bar.className = "upload-progress";
  const fill = document.createElement("i");
  bar.appendChild(fill);
  item.append(name, bar);
  return { item, name, fill, thumbURL, file };
}

// Large phone screenshots frequently exceed the server's 10 MB limit. Shrink
// them locally first; small screenshots are uploaded untouched to preserve text.
async function prepareEvidenceFile(file) {
  if (!file.type.startsWith("image/") || file.type === "image/gif") return file;
  const mustConvert = file.size > 4 * 1024 * 1024 || !/^image\/(png|jpeg|webp)$/i.test(file.type);
  if (!mustConvert) return file;
  try {
    let bitmap;
    try {
      bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
    } catch {
      bitmap = await createImageBitmap(file);
    }
    const maxSide = 2400;
    const scale = Math.min(1, maxSide / Math.max(bitmap.width, bitmap.height));
    if (scale === 1 && file.size <= MAX_EVIDENCE_BYTES) {
      bitmap.close?.();
      return file;
    }
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(bitmap.width * scale));
    canvas.height = Math.max(1, Math.round(bitmap.height * scale));
    const context = canvas.getContext("2d");
    context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    bitmap.close?.();
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.9));
    if (!blob || blob.size >= file.size) return file;
    return new File([blob], file.name.replace(/\.[^.]+$/, "") + ".jpg", { type: "image/jpeg" });
  } catch {
    return file;
  }
}

async function uploadEvidenceFiles(files) {
  if (!activeCase) { evidenceInput.value = ""; return; }
  const chosen = [...files].filter(evidenceAccepted);
  if (!chosen.length) {
    alert("仅支持图片、PDF 和 Word 文档。");
    evidenceInput.value = "";
    return;
  }
  const caseID = activeCase.id;
  const list = document.querySelector("#evidence-list");
  const entries = [];
  for (const file of chosen) {
    const entry = uploadStatusItem(file);
    list.prepend(entry.item);
    entries.push(entry);
  }
  let succeeded = 0;
  let failed = 0;
  for (const entry of entries) {
    if (activeCase?.id !== caseID) break;
    try {
      const prepared = await prepareEvidenceFile(entry.file);
      if (prepared.size > MAX_EVIDENCE_BYTES) throw new Error("文件压缩后仍超过 10 MB");
      entry.name.textContent = `正在上传：${prepared.name}（${formatSize(prepared.size)}）`;
      const formData = new FormData();
      formData.append("file", prepared);
      const uploaded = await HergisAuth.upload(
        `/api/cases/${encodeURIComponent(caseID)}/evidence`,
        formData,
        (progress) => { entry.fill.style.width = `${Math.round(progress * 100)}%`; },
      );
      entry.fill.style.width = "100%";
      entry.name.textContent = uploaded.evidence?.parse_status === "parsed"
        ? `已解析：${prepared.name}`
        : `已保存：${prepared.name} · ${uploaded.evidence?.parse_error || "解析暂不可用"}`;
      succeeded++;
    } catch (error) {
      entry.item.className = "upload-pending error-item";
      entry.name.textContent = `上传失败：${entry.file.name} · ${error.message}`;
      entry.fill.style.background = "var(--danger)";
      failed++;
    }
  }
  evidenceInput.value = "";
  if (activeCase?.id !== caseID) return;
  const failureItems = entries.filter((entry) => entry.item.classList.contains("error-item"));
  try {
    const detail = await request(`/api/cases/${encodeURIComponent(caseID)}`);
    if (activeCase?.id !== caseID) return;
    renderEvidence(detail.evidence);
    const refreshedList = document.querySelector("#evidence-list");
    for (const entry of failureItems) refreshedList.prepend(entry.item);
    for (const entry of entries) {
      if (entry.thumbURL && !failureItems.includes(entry)) URL.revokeObjectURL(entry.thumbURL);
    }
    await investigationWorkspace.update(detail);
    await loadTimeline(caseID);
    setServiceStatus("online", failed ? `${succeeded} 个材料已上传，${failed} 个失败` : `${succeeded} 个材料已保存`);
  } catch (error) {
    setServiceStatus("offline", `材料已上传，但刷新列表失败：${error.message}`);
  }
}

function formatDuration(ms) {
  const total = Math.floor(ms / 1000);
  return `${String(Math.floor(total / 60)).padStart(2, "0")}:${String(total % 60).padStart(2, "0")}`;
}

function setVoiceStatus(message) {
  voiceStatus.textContent = message;
}

function showVoiceRetry(file, message) {
  voiceStatus.replaceChildren(document.createTextNode(message));
  const retry = document.createElement("button");
  retry.type = "button";
  retry.className = "voice-retry";
  retry.textContent = "重试";
  retry.addEventListener("click", () => {
    setVoiceStatus("正在识别音频…");
    void transcribeAudio(file);
  });
  voiceStatus.appendChild(retry);
}

function audioExtension(type) {
  if (type.includes("mp4")) return "m4a";
  if (type.includes("ogg")) return "ogg";
  if (type.includes("wav")) return "wav";
  return "webm";
}

function stopRecordingStream() {
  recordingStream?.getTracks().forEach((track) => track.stop());
  recordingStream = null;
  if (recordingTimer) clearInterval(recordingTimer);
  recordingTimer = null;
}

// DeepSeek ASR accepts only 16-bit PCM WAV or Ogg Opus, and Groq Whisper also
// handles WAV, so convert every browser-decodable input to mono 16 kHz WAV.
// Segments stay below the provider's per-request size/time limits.
async function decodeAudioFile(file) {
  const AudioContextClass = window.AudioContext || window.webkitAudioContext;
  const OfflineClass = window.OfflineAudioContext || window.webkitOfflineAudioContext;
  if (!AudioContextClass || !OfflineClass) throw new Error("当前浏览器不支持音频转换，请使用最新版浏览器。");
  const context = new AudioContextClass();
  try {
    return await context.decodeAudioData(await file.arrayBuffer());
  } catch {
    throw new Error("浏览器无法解码此音频，请换用 WAV、MP3、M4A 或 WebM 后重试。");
  } finally {
    context.close?.();
  }
}

function encodeWav(samples, sampleRate) {
  const buffer = new ArrayBuffer(44 + samples.length * 2);
  const view = new DataView(buffer);
  const writeString = (offset, value) => {
    for (let index = 0; index < value.length; index++) view.setUint8(offset + index, value.charCodeAt(index));
  };
  writeString(0, "RIFF");
  view.setUint32(4, 36 + samples.length * 2, true);
  writeString(8, "WAVE");
  writeString(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeString(36, "data");
  view.setUint32(40, samples.length * 2, true);
  let offset = 44;
  for (let index = 0; index < samples.length; index++) {
    const sample = Math.max(-1, Math.min(1, samples[index]));
    view.setInt16(offset, sample < 0 ? sample * 0x8000 : sample * 0x7fff, true);
    offset += 2;
  }
  return new Blob([buffer], { type: "audio/wav" });
}

async function renderWavSegment(audio, start, duration) {
  const sampleRate = 16000;
  const frames = Math.max(1, Math.ceil(duration * sampleRate));
  const OfflineClass = window.OfflineAudioContext || window.webkitOfflineAudioContext;
  const context = new OfflineClass(1, frames, sampleRate);
  const source = context.createBufferSource();
  source.buffer = audio;
  source.connect(context.destination);
  source.start(0, start, Math.max(0, Math.min(duration, audio.duration - start)));
  const rendered = await context.startRendering();
  return encodeWav(rendered.getChannelData(0), sampleRate);
}

async function transcribeAudio(file) {
  if (!(file.type.startsWith("audio/") || /\.(flac|m4a|mp3|mp4|mpeg|mpga|oga|ogg|wav|webm)$/i.test(file.name))) {
    setVoiceStatus("不支持此音频格式，请选择 mp3、m4a、wav、webm、ogg 或 flac 音频。");
    audioInput.value = "";
    return;
  }
  if (file.size > MAX_AUDIO_BYTES) {
    setVoiceStatus("音频不能超过 25 MB。");
    return;
  }
  recordButton.disabled = true;
  audioFileButton.disabled = true;
  setVoiceStatus("正在解码音频…");
  try {
    const audio = await decodeAudioFile(file);
    if (!audio.duration || !audio.length) throw new Error("音频为空或无法读取。");
    if (audio.duration > MAX_AUDIO_SECONDS) throw new Error("音频超过 10 分钟，请截取后重试。");
    const total = Math.max(1, Math.ceil(audio.duration / ASR_SEGMENT_SECONDS));
    const parts = [];
    for (let index = 0; index < total; index++) {
      const start = index * ASR_SEGMENT_SECONDS;
      const duration = Math.min(ASR_SEGMENT_SECONDS, audio.duration - start);
      setVoiceStatus(total > 1 ? `正在识别第 ${index + 1}/${total} 段…` : "正在识别音频…");
      const wav = await renderWavSegment(audio, start, duration);
      if (wav.size > 8 * 1024 * 1024) throw new Error("单段音频超过 8 MB，请缩短录音。");
      const formData = new FormData();
      formData.append("file", new File([wav], `audio-${index + 1}.wav`, { type: "audio/wav" }));
      const result = await request("/api/transcriptions", { method: "POST", body: formData });
      if (result.text?.trim()) parts.push(result.text.trim());
    }
    const text = parts.join("");
    if (!text) throw new Error("没有识别到语音内容。");
    const combined = [input.value.trim(), text].filter(Boolean).join("\n");
    input.value = combined.slice(0, 2000);
    input.dispatchEvent(new Event("input"));
    input.focus();
    setVoiceStatus(combined.length > 2000 ? "识别完成，文本较长，已填入前 2000 个字符。" : "识别完成，请检查文本后发送。");
  } catch (error) {
    showVoiceRetry(file, "识别失败：" + error.message);
  } finally {
    recordButton.disabled = false;
    audioFileButton.disabled = false;
    audioInput.value = "";
  }
}

async function startRecording() {
  if (!navigator.mediaDevices?.getUserMedia || !window.MediaRecorder) {
    setVoiceStatus("当前浏览器不支持录音，请选择音频文件。");
    return;
  }
  try {
    recordingStream = await navigator.mediaDevices.getUserMedia({ audio: true });
    const mimeType = ["audio/webm;codecs=opus", "audio/mp4", "audio/ogg;codecs=opus"]
      .find((type) => MediaRecorder.isTypeSupported(type));
    mediaRecorder = mimeType ? new MediaRecorder(recordingStream, { mimeType }) : new MediaRecorder(recordingStream);
    recordingChunks = [];
    recordingCancelled = false;
    mediaRecorder.addEventListener("dataavailable", (event) => {
      if (event.data.size) recordingChunks.push(event.data);
    });
    mediaRecorder.addEventListener("stop", () => {
      stopRecordingStream();
      recordButton.textContent = "录音";
      recordButton.setAttribute("aria-pressed", "false");
      recordCancelButton.hidden = true;
      audioFileButton.disabled = false;
      if (recordingCancelled) {
        setVoiceStatus("已取消录音。");
        return;
      }
      const blob = new Blob(recordingChunks, { type: mediaRecorder.mimeType || "audio/webm" });
      if (!blob.size) {
        setVoiceStatus("没有录到音频，请重试。");
        return;
      }
      const file = new File([blob], "recording-" + Date.now() + "." + audioExtension(blob.type), { type: blob.type });
      void transcribeAudio(file);
    }, { once: true });
    mediaRecorder.start(1000);
    recordingStartedAt = Date.now();
    recordButton.textContent = "结束录音";
    recordButton.setAttribute("aria-pressed", "true");
    recordCancelButton.hidden = false;
    audioFileButton.disabled = true;
    setVoiceStatus(`录音中 00:00 / ${formatDuration(MAX_RECORDING_MS)}，再次点击结束。`);
    recordingTimer = setInterval(() => {
      const elapsed = Date.now() - recordingStartedAt;
      if (elapsed >= MAX_RECORDING_MS && mediaRecorder?.state === "recording") {
        mediaRecorder.stop();
        setVoiceStatus("录音已达 3 分钟上限，正在识别…");
        return;
      }
      setVoiceStatus(`录音中 ${formatDuration(elapsed)} / ${formatDuration(MAX_RECORDING_MS)}，再次点击结束。`);
    }, 500);
  } catch (error) {
    stopRecordingStream();
    recordCancelButton.hidden = true;
    recordButton.textContent = "录音";
    recordButton.setAttribute("aria-pressed", "false");
    audioFileButton.disabled = false;
    setVoiceStatus(error.name === "NotAllowedError" ? "请允许浏览器使用麦克风后重试。" : "无法开始录音：" + error.message);
  }
}

recordButton.addEventListener("click", () => {
  if (mediaRecorder?.state === "recording") {
    mediaRecorder.stop();
    setVoiceStatus("正在识别音频…");
  } else {
    void startRecording();
  }
});

recordCancelButton.addEventListener("click", () => {
  recordingCancelled = true;
  if (mediaRecorder?.state === "recording" || mediaRecorder?.state === "paused") {
    mediaRecorder.stop();
  } else {
    stopRecordingStream();
    recordButton.textContent = "录音";
    recordButton.setAttribute("aria-pressed", "false");
    recordCancelButton.hidden = true;
    audioFileButton.disabled = false;
    setVoiceStatus("已取消录音。");
  }
});

audioFileButton.addEventListener("click", () => audioInput.click());
audioInput.addEventListener("change", () => {
  const file = audioInput.files?.[0];
  if (file) void transcribeAudio(file);
});

window.addEventListener("beforeunload", stopRecordingStream);

async function sendMessage(message) {
  if (activeSend) return;
  investigationWorkspace.setBusy(true);
  const userMessage = appendMessage("user", message);
  const operation = { controller: new AbortController(), caseId: activeCase?.id };
  activeSend = operation;
  sendButton.disabled = true;
  newCaseButton.disabled = true;
  input.disabled = true;
  let assistantMessage;
  let typing;

  try {
    if (!activeCase) {
      const createdCase = await createCase({ preserveConversation: true, signal: operation.controller.signal });
      if (operation.controller.signal.aborted || activeCase?.id !== createdCase.id) return;
      operation.caseId = createdCase.id;
    }
    if (operation.controller.signal.aborted) return;
    typing = appendTyping();
    const data = await streamCaseMessage(
      operation.caseId, message, sessionId, operation.controller.signal,
      (delta) => {
        if (operation.controller.signal.aborted || activeCase?.id !== operation.caseId) return;
        if (!assistantMessage) {
          typing?.remove();
          assistantMessage = appendMessage("assistant", "");
        }
        const body = assistantMessage.querySelector(".message-body p:last-child");
        body.textContent += delta;
        messages.scrollTop = messages.scrollHeight;
      },
    );
    if (operation.controller.signal.aborted || activeCase?.id !== operation.caseId) return;
    typing?.remove();
    if (!assistantMessage) assistantMessage = appendMessage("assistant", "");
    assistantMessage.querySelector(".message-body p:last-child").textContent = data.reply;
    appendSourceLinks(assistantMessage, data.sources);
    sessionId = data.session_id || sessionId;
    saveSessionId(operation.caseId, sessionId);
    appendFollowupQuestions(data.next_questions);
    scrollToMessage(userMessage, "smooth");
    renderAssessment(data);
    setServiceStatus("online", "调查分析已完成");
    try {
      const [cases, detail] = await Promise.all([
        request("/api/cases"),
        request(`/api/cases/${encodeURIComponent(operation.caseId)}`),
      ]);
      if (activeCase?.id === operation.caseId && !operation.controller.signal.aborted) {
        activeCase = detail.case;
        renderAssessment(detail.latest_risk_assessment || detail.latest_assessment);
        renderEvidence(detail.evidence);
        await investigationWorkspace.update(detail);
        caseMeta.textContent = `案件 ${activeCase.id} · ${statusLabel(activeCase.status)} · 创建于 ${formatDate(activeCase.created_at)}`;
        renderCaseList(cases.items);
        await loadTimeline(operation.caseId);
      }
    } catch (refreshError) {
      console.warn("Refresh after completed analysis failed:", refreshError);
    }
    return true;
  } catch (error) {
    if (operation.controller.signal.aborted || activeCase?.id !== operation.caseId) return;
    typing?.remove();
    if (!assistantMessage) assistantMessage = appendMessage("assistant", "");
    assistantMessage.classList.add("incomplete");
    const body = assistantMessage.querySelector(".message-body");
    const note = document.createElement("p");
    note.className = "message-incomplete-note";
    note.textContent = `本次分析未完成：${error.message}`;
    body.appendChild(note);
    const retry = document.createElement("button");
    retry.type = "button";
    retry.className = "retry-button";
    retry.textContent = "重新发送";
    retry.addEventListener("click", () => {
      if (activeSend) return;
      assistantMessage.remove();
      void sendMessage(message);
    });
    body.appendChild(retry);
    setServiceStatus("offline", "本次分析未完成");
    // The first user message (and its title) is saved before model analysis.
    try {
      const cases = await request("/api/cases");
      if (activeCase?.id === operation.caseId && !operation.controller.signal.aborted) renderCaseList(cases.items);
    } catch { /* Keep the original analysis error visible if refresh also fails. */ }
  } finally {
    if (activeSend === operation) {
      activeSend = null;
      investigationWorkspace.setBusy(false);
      sendButton.disabled = false;
      newCaseButton.disabled = false;
      input.disabled = false;
      if (activeCase?.id === operation.caseId) input.focus();
    }
  }
}

form.addEventListener("submit", (event) => {
  event.preventDefault();
  const message = input.value.trim();
  if (!message || sendButton.disabled) return;
  input.value = "";
  characterCount.textContent = "0 / 2000";
  sendMessage(message);
});

input.addEventListener("input", () => {
  characterCount.textContent = `${input.value.length} / 2000`;
});

input.addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !event.shiftKey) {
    event.preventDefault();
    form.requestSubmit();
  }
});

document.querySelectorAll("[data-prompt]").forEach((button) => {
  button.addEventListener("click", () => {
    input.value = button.dataset.prompt;
    input.dispatchEvent(new Event("input"));
    input.focus();
  });
});

newCaseButton.addEventListener("click", () => createCase().catch((error) => {
  setServiceStatus("offline", error.message);
  caseList.replaceChildren();
  const failure = document.createElement("p");
  failure.className = "error-item";
  failure.textContent = `创建案件失败：${error.message}`;
  caseList.appendChild(failure);
}));
clearButton.addEventListener("click", () => {
  activeSend?.controller.abort();
  renderMessages([]);
  renderAssessment(null);
});

evidenceInput.addEventListener("change", () => {
  const files = [...(evidenceInput.files || [])];
  if (files.length) void uploadEvidenceFiles(files);
  evidenceInput.value = "";
});

let evidenceDragDepth = 0;
function hasDraggedFiles(event) {
  return [...(event.dataTransfer?.types || [])].includes("Files");
}
for (const type of ["dragenter", "dragover"]) {
  evidenceSection.addEventListener(type, (event) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    if (type === "dragenter") evidenceDragDepth++;
    evidenceSection.classList.add("evidence-drop-active");
  });
}
for (const type of ["dragleave", "drop"]) {
  evidenceSection.addEventListener(type, (event) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    if (type === "dragleave") {
      evidenceDragDepth = Math.max(0, evidenceDragDepth - 1);
      if (evidenceDragDepth > 0) return;
    } else {
      evidenceDragDepth = 0;
    }
    evidenceSection.classList.remove("evidence-drop-active");
    if (type === "drop" && event.dataTransfer?.files?.length) {
      void uploadEvidenceFiles(event.dataTransfer.files);
    }
  });
}
document.addEventListener("paste", (event) => {
  if (!activeCase) return;
  const files = [...(event.clipboardData?.items || [])]
    .filter((item) => item.kind === "file" && item.type.startsWith("image/"))
    .map((item) => item.getAsFile())
    .filter(Boolean);
  if (!files.length) return;
  event.preventDefault();
  void uploadEvidenceFiles(files);
});

async function start() {
  const user = await HergisAuth.restore();
  if (!user) { window.location.replace("./login.html"); return; }
  HergisAuth.selectUser(user);
  document.querySelector("#sidebar-user-name").textContent = user.username;
  document.querySelector("#sidebar-user-initial").textContent = user.username[0].toUpperCase();
  document.querySelector("#session-loading").hidden = true;
  document.querySelector(".app-shell").hidden = false;
  await checkBackend();
  try {
    await loadCases();
  } catch (error) {
    caseList.replaceChildren();
    const failure = document.createElement("p");
    failure.className = "error-item";
    failure.textContent = `案件加载失败：${error.message}`;
    caseList.appendChild(failure);
    setServiceStatus("offline", "网络断开或后端不可用");
  }
}

document.querySelector("#logout-button").addEventListener("click", async event => {
  const button = event.currentTarget;
  button.disabled = true;
  activeSend?.controller.abort();
  stopRecordingStream();
  try { await HergisAuth.logout(); window.location.replace("./login.html"); }
  catch (error) { setServiceStatus("offline", error.message); button.disabled = false; }
});
window.addEventListener("pagehide", () => { document.querySelector(".app-shell").hidden = true; document.querySelector("#session-loading").hidden = false; });
window.addEventListener("pageshow", event => { if (event.persisted) window.location.reload(); });
start().catch(() => { document.querySelector("#session-loading-message").textContent = "暂时无法连接服务，请刷新页面重试。"; });
