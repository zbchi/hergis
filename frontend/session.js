const API_BASE_URL = window.location.hostname === "localhost" && window.location.port === "5173"
  ? "http://localhost:8082" : "";

// The browser keeps only a CSRF token in memory. The session itself is an
// HttpOnly Cookie issued and verified by the backend.
const HergisAuth = (() => {
  let csrfToken = "";
  async function request(path, options = {}) {
    const headers = new Headers(options.headers);
    if (csrfToken && !["GET", "HEAD"].includes((options.method || "GET").toUpperCase())) headers.set("X-CSRF-Token", csrfToken);
    const response = await fetch(`${API_BASE_URL}${path}`, { ...options, headers, credentials: "include" });
    if (response.status === 401 && !path.startsWith("/api/auth/")) {
      window.location.replace("./login.html");
    }
    return response;
  }
  async function restore() {
    const response = await request("/api/auth/me");
    if (response.status === 401) return null;
    const data = await response.json();
    if (!response.ok) throw new Error(data.error?.message || "暂时无法读取登录状态，请重试。");
    csrfToken = data.csrf_token;
    return data.user;
  }
  async function signIn(mode, username, password) {
    const response = await request(`/api/auth/${mode}`, {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ username, password }),
    });
    const data = await response.json();
    if (!response.ok) throw new Error(data.error?.message || "暂时无法登录，请稍后重试。");
    csrfToken = data.csrf_token;
    return data.user;
  }
  async function logout() {
    const response = await request("/api/auth/logout", { method: "POST" });
    if (!response.ok && response.status !== 401) throw new Error("退出失败，请稍后重试。");
    csrfToken = "";
    clearCaseSelection();
  }
  function clearCaseSelection() {
    for (const key of ["shieldagent-active-case-id", "shieldagent-case-session-ids", "hergis-user-id"]) localStorage.removeItem(key);
  }
  function selectUser(user) {
    if (localStorage.getItem("hergis-user-id") !== user.id) clearCaseSelection();
    localStorage.setItem("hergis-user-id", user.id);
  }
  // XMLHttpRequest is used only for uploads so the browser can report real
  // progress; regular API calls stay on fetch.
  function upload(path, formData, onProgress) {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open("POST", `${API_BASE_URL}${path}`);
      xhr.withCredentials = true;
      if (csrfToken) xhr.setRequestHeader("X-CSRF-Token", csrfToken);
      xhr.upload.addEventListener("progress", (event) => {
        if (event.lengthComputable && onProgress) onProgress(event.loaded / event.total);
      });
      xhr.addEventListener("load", () => {
        if (xhr.status === 401) {
          window.location.replace("./login.html");
          reject(new Error("登录已过期，请重新登录。"));
          return;
        }
        let data = {};
        try { data = JSON.parse(xhr.responseText || "{}"); } catch { /* non-JSON error body */ }
        if (xhr.status < 200 || xhr.status >= 300) {
          const error = new Error(data?.error?.message || "上传失败，请稍后重试。");
          error.code = data?.error?.code;
          reject(error);
          return;
        }
        resolve(data);
      });
      xhr.addEventListener("error", () => reject(new Error("网络中断，上传失败，请重试。")));
      xhr.addEventListener("abort", () => reject(new Error("上传已取消。")));
      xhr.send(formData);
    });
  }
  return { request, restore, signIn, logout, selectUser, upload };
})();
