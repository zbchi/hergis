// All views use the same owner-scoped case detail. No extra model calls are
// needed to draw the graph, view sources, or update a completion checkbox.
const investigationWorkspace = (() => {
  const $ = (selector) => document.querySelector(selector);
  let detail = null;
  let reports = [];
  let reportID = "";
  let selectedNode = "";
  let busy = false;
  let actionSaving = false;
  let reportRequest = 0;
  let sourceRequest = null;
  let imageURL = "";

  function element(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function button(text, onClick, className = "workspace-button") {
    const node = element("button", className, text);
    node.type = "button";
    node.addEventListener("click", onClick);
    return node;
  }

  function date(value) {
    return value ? new Date(value).toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }) : "时间未记录";
  }

  function masked(value) {
    return String(value || "").replace(/\d{6,}/g, "[已隐去数字]");
  }

  function emptyState(title, text, action) {
    const box = element("div", "workspace-empty");
    box.append(element("span", "empty-orbit", "◇"), element("h4", "", title), element("p", "", text));
    if (action) box.append(action);
    return box;
  }

  function setView(view) {
    for (const tab of document.querySelectorAll(".view-tab")) {
      const active = tab.dataset.view === view;
      tab.classList.toggle("active", active);
      tab.setAttribute("aria-selected", String(active));
      tab.tabIndex = active ? 0 : -1;
      $(`#view-${tab.dataset.view}`).hidden = !active;
    }
    if (view === "chain") requestAnimationFrame(drawConnections);
  }

  for (const tab of document.querySelectorAll(".view-tab")) {
    tab.addEventListener("click", () => setView(tab.dataset.view));
    tab.addEventListener("keydown", (event) => {
      const tabs = [...document.querySelectorAll(".view-tab")];
      let next;
      if (event.key === "ArrowRight") next = (tabs.indexOf(tab) + 1) % tabs.length;
      if (event.key === "ArrowLeft") next = (tabs.indexOf(tab) + tabs.length - 1) % tabs.length;
      if (event.key === "Home") next = 0;
      if (event.key === "End") next = tabs.length - 1;
      if (next === undefined) return;
      event.preventDefault();
      setView(tabs[next].dataset.view);
      tabs[next].focus();
    });
  }

  function closeSource() {
    sourceRequest?.abort();
    sourceRequest = null;
    if (imageURL) URL.revokeObjectURL(imageURL);
    imageURL = "";
    $("#source-inspector").hidden = true;
    $("#source-content").replaceChildren();
    selectedNode = "";
    for (const node of document.querySelectorAll(".event-card")) node.classList.remove("selected");
  }
  $("#close-inspector").addEventListener("click", closeSource);

  function startSource() {
    closeSource();
    $("#source-inspector").hidden = false;
    const panel = $(".insight-panel");
    panel.scrollTo({ top: 0, behavior: "smooth" });
    if (window.matchMedia("(max-width: 1100px)").matches) $("#source-inspector").scrollIntoView({ block: "start", behavior: "smooth" });
    return $("#source-content");
  }

  function quote(text, match) {
    const box = element("blockquote", "source-quote");
    text = masked(text);
    match = masked(match);
    const index = match ? text.indexOf(match) : -1;
    if (index < 0) box.textContent = text;
    else box.append(document.createTextNode(text.slice(0, index)), element("mark", "", text.slice(index, index + match.length)), document.createTextNode(text.slice(index + match.length)));
    return box;
  }

  function sourceButton(ref, label) {
    return button(label || (ref.type === "evidence" ? "查看原材料" : "查看原话"), () => openSource(ref), "source-ref-button");
  }

  function officialLinks(parent, sources) {
    if (!sources?.length) return;
    const block = element("div", "inspector-official");
    block.append(element("h5", "", "参考官方资料"));
    for (const source of sources) {
      let url;
      try { url = new URL(source.url); } catch { continue; }
      if (!['https:', 'http:'].includes(url.protocol)) continue;
      const link = element("a", "", source.title || url.hostname);
      link.href = url.href;
      link.target = "_blank";
      link.rel = "noopener noreferrer";
      block.append(link);
    }
    parent.append(block);
  }

  function openSource(ref, match = "") {
    if (!detail) return;
    const container = startSource();
    if (ref.type === "user_message") {
      const message = detail.messages?.find(item => item.id === ref.id && item.role === "user");
      if (!message) { container.append(element("p", "section-note", "当前案件中未找到这条原始消息。")); return; }
      container.append(element("span", "source-type", "用户原话 · " + date(message.created_at)), quote(message.content, match), element("p", "section-note", "用户自行陈述，尚未经独立核验。"));
      const jump = button("在对话中定位 ↗", () => {
        if (busy) return;
        setView("conversation");
        let target = [...document.querySelectorAll(".message[data-message-id]")].find(node => node.dataset.messageId === ref.id);
        if (!target) {
          renderMessages(detail.messages, detail.latest_assessment?.next_questions, detail.latest_assessment?.sources);
          target = [...document.querySelectorAll(".message[data-message-id]")].find(node => node.dataset.messageId === ref.id);
        }
        for (const node of document.querySelectorAll(".source-highlight")) node.classList.remove("source-highlight");
        if (target) { target.classList.add("source-highlight"); requestAnimationFrame(() => scrollToMessage(target, "smooth")); }
      });
      jump.disabled = busy;
      container.append(jump);
      return;
    }
    if (ref.type !== "evidence") return;
    const evidence = detail.evidence?.find(item => item.id === ref.id);
    if (!evidence) { container.append(element("p", "section-note", "当前案件中未找到该材料。")); return; }
    container.append(element("span", "source-type", "上传材料 · " + date(evidence.created_at)), element("h5", "source-file-name", evidence.file_name), element("p", "section-note", "材料内容及真实性待核实。"));
    const caseID = detail.case.id;
    const filePath = `/api/cases/${encodeURIComponent(caseID)}/evidence/${encodeURIComponent(evidence.id)}/file`;
    const download = button("下载原文件 ↓", async () => {
      download.disabled = true;
      try {
        const blob = await fetchFile(filePath);
        saveBlob(blob, evidence.file_name);
      } catch (error) { container.append(element("p", "error-item", error.message)); }
      finally { download.disabled = false; }
    });
    container.append(download);
    const contentType = (evidence.content_type || "").split(";")[0].trim().toLowerCase();
    if (/^image\/(png|jpeg|webp|gif)$/.test(contentType)) {
      const image = element("img", "source-image");
      image.alt = evidence.file_name;
      const loading = element("p", "section-note", "正在载入原图……");
      container.append(loading);
      const controller = new AbortController();
      sourceRequest = controller;
      fetchFile(filePath, controller.signal).then(blob => {
        if (controller.signal.aborted || detail?.case.id !== caseID) return;
        imageURL = URL.createObjectURL(blob);
        image.src = imageURL;
        loading.replaceWith(image);
      }).catch(error => { if (!controller.signal.aborted) loading.textContent = error.message; });
    }
    if (evidence.parsed_text) container.append(element("h5", "inspector-subtitle", "解析文字 · 请对照原件"), quote(evidence.parsed_text, match));
    else container.append(element("p", "section-note", evidence.parse_error || "尚未提取文字，可下载原文件核对。"));
  }

  function showRisk(signal) {
    if (!detail) return;
    const assessment = detail.latest_risk_assessment || detail.latest_assessment;
    const container = startSource();
    container.append(element("span", "source-type", "风险提示 · 需要结合上下文核实"), element("h5", "risk-source-title", signal));
    const message = detail.messages?.find(item => item.id === assessment?.source_message_id);
    if (message) {
      container.append(element("p", "section-note", "本轮分析对应的用户原话"), quote(message.content, signal), sourceButton({ type: "user_message", id: message.id }, "查看这条原话 ↗"));
    } else container.append(element("p", "section-note", "这份历史评估未保存原话编号，请结合本案对话核对。"));
    for (const ref of assessment?.evidence_refs || []) container.append(sourceButton({ type: "evidence", id: ref.evidence_id }));
    officialLinks(container, assessment?.sources);
  }

  function renderChain() {
    const events = [...(detail?.events || [])];
    const materials = (detail?.evidence || []).map(item => ({ id: item.id, title: "上传材料", text: item.file_name, created_at: item.created_at, source_ref: { type: "evidence", id: item.id } }));
    const nodes = [...events, ...materials].sort((a, b) => new Date(a.created_at) - new Date(b.created_at));
    $("#chain-count").textContent = nodes.length;
    const stats = $("#chain-stats");
    stats.replaceChildren();
    const assessment = detail?.latest_risk_assessment || detail?.latest_assessment;
    const questions = assessment?.missing_information || [];
    for (const [count, label] of [[events.length, "条用户陈述"], [materials.length, "份原始材料"], [questions.length, "项待核实"]]) {
      const stat = element("div", "chain-stat");
      stat.append(element("strong", "", String(count).padStart(2, "0")), element("span", "", label));
      stats.append(stat);
    }
    const grid = $("#chain-nodes");
    grid.replaceChildren();
    const shown = nodes.slice(-40);
    if (!shown.length) grid.append(emptyState("线索从你的第一句话开始", "描述可疑情况或上传材料后，这里会逐步形成案件链路。", button("去描述情况 ↗", () => setView("conversation"))));
    for (const [index, event] of shown.entries()) {
      const material = event.source_ref.type === "evidence";
      const node = button("", () => {
        openSource(event.source_ref, event.text);
        selectedNode = event.id;
        node.classList.add("selected");
      }, "event-card" + (material ? " material-node" : ""));
      node.dataset.eventId = event.id;
      node.classList.toggle("selected", selectedNode === event.id);
      node.style.setProperty("--node-index", index);
      node.style.gridRow = Math.floor(index / 2) + 1;
      node.style.gridColumn = Math.floor(index / 2) % 2 ? 2 - index % 2 : index % 2 + 1;
      const top = element("div", "event-card-top");
      top.append(element("span", "event-number", String(nodes.length - shown.length + index + 1).padStart(2, "0")), element("span", "event-kind", material ? "材料待核实" : "用户陈述"), element("span", "event-open", "↗"));
      node.append(top, element("h4", "", event.title), element("p", "event-text", event.text), element("time", "", date(event.created_at)));
      grid.append(node);
    }
    if (nodes.length > 40) grid.append(element("p", "section-note chain-overflow-note", "当前展示最近40条节点；完整记录可在对话和报告中查看。"));
    $("#chain-open-questions").hidden = !questions.length;
    const questionList = $("#chain-question-list");
    questionList.replaceChildren();
    for (const question of questions) questionList.append(button(question + " ↗", () => {
      const box = startSource();
      box.append(element("span", "source-type", "待核实信息"), element("h5", "risk-source-title", question), element("p", "section-note", "这是一项待补充信息，尚不能作为已发生事实。"), button("回到对话补充", () => { setView("conversation"); input.focus(); }));
    }, "question-node"));
    requestAnimationFrame(drawConnections);
  }

  function drawConnections() {
    if ($("#view-chain").hidden) return;
    const svg = $("#chain-connections");
    const canvas = $("#chain-canvas").getBoundingClientRect();
    const nodes = [...document.querySelectorAll(".event-card")];
    svg.replaceChildren();
    svg.setAttribute("viewBox", `0 0 ${canvas.width} ${canvas.height}`);
    for (let index = 0; index < nodes.length - 1; index++) {
      const a = nodes[index].getBoundingClientRect();
      const b = nodes[index + 1].getBoundingClientRect();
      let d;
      if (Math.abs(a.top - b.top) < 3) {
        const right = b.left > a.left;
        const x1 = (right ? a.right : a.left) - canvas.left;
        const x2 = (right ? b.left : b.right) - canvas.left;
        d = `M ${x1} ${a.top + a.height / 2 - canvas.top} L ${x2} ${b.top + b.height / 2 - canvas.top}`;
      } else {
        const x1 = a.left + a.width / 2 - canvas.left;
        const x2 = b.left + b.width / 2 - canvas.left;
        const y1 = a.bottom - canvas.top;
        const y2 = b.top - canvas.top;
        d = `M ${x1} ${y1} C ${x1} ${(y1+y2)/2}, ${x2} ${(y1+y2)/2}, ${x2} ${y2}`;
      }
      const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
      path.setAttribute("d", d);
      if (nodes[index + 1].classList.contains("material-node")) path.setAttribute("stroke-dasharray", "5 5");
      svg.append(path);
    }
  }
  new ResizeObserver(drawConnections).observe($("#chain-nodes"));

  function renderActions() {
    const actions = detail?.action_items || [];
    const completed = actions.filter(item => item.completed).length;
    $("#action-progress-count").textContent = `${completed} / ${actions.length}`;
    $("#action-progress-bar").style.width = actions.length ? `${completed / actions.length * 100}%` : "0%";
    const list = $("#action-checklist");
    list.replaceChildren();
    if (!actions.length) list.append(element("p", "muted-item", "补充情况后，这里会显示可跟进的行动。"));
    for (const action of actions) {
      const label = element("label", "action-check" + (action.completed ? " completed" : ""));
      const checkbox = element("input");
      checkbox.type = "checkbox";
      checkbox.checked = action.completed;
      checkbox.disabled = actionSaving;
      const text = element("span", "", action.title);
      if (action.completed_at) text.append(element("small", "", "你标记完成于 " + date(action.completed_at)));
      label.append(checkbox, text);
      checkbox.addEventListener("change", async () => {
        const caseID = detail.case.id;
        actionSaving = true;
        const checked = checkbox.checked;
        renderActions();
        $("#action-status").textContent = "正在保存进度……";
        try {
          const result = await request(`/api/cases/${encodeURIComponent(caseID)}/actions`, { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ action_id: action.id, completed: checked }) });
          if (detail?.case.id !== caseID) return;
          detail.case = result.case;
          detail.action_items = result.action_items;
          $("#action-status").textContent = "进度已保存。勾选完成不代表风险已经解除。";
        } catch (error) {
          if (detail?.case.id === caseID) $("#action-status").textContent = "保存失败：" + error.message;
        } finally {
          actionSaving = false;
          renderActions();
        }
      });
      list.append(label);
    }
  }

  function renderReport() {
    const report = reports.find(item => item.id === reportID);
    const preview = $("#report-preview");
    preview.replaceChildren();
    $("#print-report").disabled = !report;
    $("#download-report").disabled = !report;
    if (!report) {
      preview.classList.add("empty-paper");
      preview.append(emptyState("让线索成为一份清楚的记录", "生成报告后，可查看历史版本、追溯来源，并打印或保存为 PDF。"));
      return;
    }
    preview.classList.remove("empty-paper");
    const header = element("header", "report-paper-header");
    header.append(element("span", "report-brand", "Hergis."), element("span", "report-edition", "调查记录 / V" + report.version));
    preview.append(header, element("p", "report-kicker", "CASE INVESTIGATION RECORD"), element("h2", "report-title", detail.case.title), element("p", "report-meta", `案件 ${detail.case.id} · V${report.version} · ${date(report.created_at)}`));
    const sections = report.sections;
    const intro = element("section", "report-section report-summary");
    intro.append(element("h3", "", "01 / 调查摘要"), element("p", "", sections.summary));
    preview.append(intro);
    for (const [title, items] of [["02 / 系统记录时间线", sections.timeline], ["03 / 用户陈述与材料依据", sections.facts]]) {
      const section = element("section", "report-section");
      section.append(element("h3", "", title));
      if (!items?.length) section.append(element("p", "section-note", "暂无可整理记录"));
      for (const item of items || []) {
        const row = element("div", "report-entry");
        row.append(element("p", "", item.text));
        const refs = element("div", "report-refs");
        for (const ref of item.source_refs || []) {
          const link = sourceButton(ref);
          link.append(element("span", "print-source-id", " · " + ref.id));
          refs.append(link);
        }
        row.append(refs);
        section.append(row);
      }
      preview.append(section);
    }
    for (const [title, items] of [["04 / 待核实事项", sections.uncertainties], ["05 / 建议行动", sections.actions]]) {
      const section = element("section", "report-section");
      section.append(element("h3", "", title));
      const list = element("ul");
      for (const item of items || []) list.append(element("li", "", item));
      section.append(list);
      preview.append(section);
    }
    if (report.evidence_refs?.length) {
      const section = element("section", "report-section");
      section.append(element("h3", "", "材料引用"));
      for (const ref of report.evidence_refs) {
        const row = element("div", "report-entry");
        row.append(element("p", "", ref.observation), sourceButton({ type: "evidence", id: ref.evidence_id }, "核对材料 · " + ref.evidence_id));
        section.append(row);
      }
      preview.append(section);
    }
    officialLinks(preview, report.sources);
    preview.append(element("p", "report-disclaimer", sections.disclaimer));
  }

  async function loadReports() {
    if (!detail) return;
    const caseID = detail.case.id;
    const version = ++reportRequest;
    $("#report-status").textContent = "正在读取已保存的报告……";
    try {
      const data = await request(`/api/cases/${encodeURIComponent(caseID)}/reports`);
      if (version !== reportRequest || detail?.case.id !== caseID) return;
      const previousCount = reports.length;
      reports = (data.items || []).slice().sort((a, b) => b.version - a.version);
      if (reports.length !== previousCount || !reports.some(item => item.id === reportID)) reportID = reports[0]?.id || "";
      const select = $("#report-version");
      select.replaceChildren();
      for (const report of reports) { const option = element("option", "", `V${report.version} · ${date(report.created_at)}`); option.value = report.id; select.append(option); }
      if (!reports.length) select.append(element("option", "", "暂无报告"));
      select.disabled = !reports.length;
      if (reportID) select.value = reportID;
      $("#report-status").textContent = reports.length ? `已保存 ${reports.length} 个版本 · 原有版本不会被覆盖` : "根据当前案件记录生成，无需额外模型调用。";
      renderReport();
    } catch (error) {
      if (version !== reportRequest || detail?.case.id !== caseID) return;
      $("#report-status").textContent = "报告读取失败：" + error.message;
      $("#report-preview").replaceChildren(emptyState("暂时无法读取报告", "请重试，已保存的报告不会丢失。", button("重新读取", loadReports)));
    }
  }

  $("#report-version").addEventListener("change", event => { reportID = event.target.value; renderReport(); });
  $("#generate-report").addEventListener("click", async () => {
    if (busy) return;
    const caseID = detail?.case.id;
    $("#report-status").textContent = "正在整理本案记录……";
    const completed = await sendMessage("生成报告");
    if (caseID && detail?.case.id !== caseID) return;
    if (!completed) $("#report-status").textContent = "本次报告未完成，请到对话查看原因后重试；已有版本仍保留。";
    setView("report");
  });
  $("#print-report").addEventListener("click", () => { if (reportID) window.print(); });

  function saveBlob(blob, filename) {
    const url = URL.createObjectURL(blob);
    const link = element("a");
    link.href = url;
    link.download = filename;
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
  }

  async function fetchFile(path, signal) {
    const response = await HergisAuth.request(path, { signal });
    if (!response.ok) throw new Error("原文件暂时无法读取，请稍后重试。");
    return response.blob();
  }

  $("#download-report").addEventListener("click", () => {
    const report = reports.find(item => item.id === reportID);
    if (!report || !detail) return;
    const lines = ["Hergis 调查记录", detail.case.title, `案件：${detail.case.id}`, `版本：V${report.version}`, `生成时间：${report.created_at}`, "", "调查摘要", report.sections.summary];
    for (const [title, items] of [["系统记录时间线", report.sections.timeline], ["用户陈述与材料依据", report.sections.facts]]) {
      lines.push("", title);
      for (const item of items || []) lines.push(item.text, "来源：" + (item.source_refs || []).map(ref => `${ref.type} / ${ref.id}`).join("；"));
    }
    for (const [title, items] of [["待核实事项", report.sections.uncertainties], ["建议行动", report.sections.actions]]) lines.push("", title, ...(items || []));
    lines.push("", "本版本引用的材料目录");
    const citedIDs = new Set((report.evidence_refs || []).map(ref => ref.evidence_id));
    for (const item of detail.evidence || []) if (citedIDs.has(item.id)) lines.push(`${item.file_name} / ${item.id} / ${item.size} 字节`, `SHA256：${item.sha256 || '未记录'}`);
    lines.push("", "官方资料");
    for (const source of report.sources || []) lines.push(`${source.title} / ${source.url}`);
    lines.push("", report.sections.disclaimer);
    saveBlob(new Blob(["\uFEFF" + lines.join("\n")], { type: "text/plain;charset=utf-8" }), `Hergis-${detail.case.id}-V${report.version}.txt`);
  });

  function setBusy(value) {
    busy = value;
    $("#generate-report").disabled = value;
  }

  function update(next) {
    const changed = detail?.case.id !== next.case.id;
    detail = next;
    if (changed) {
      closeSource();
      reports = [];
      reportID = "";
      setView("conversation");
      $("#action-status").textContent = "完成情况由你勾选，不代表风险已经解除。";
      renderReport();
    }
    renderChain();
    renderActions();
    return loadReports();
  }

  renderChain();
  renderReport();
  return { update, setView, setBusy, showRisk, openSource, loadReports };
})();
