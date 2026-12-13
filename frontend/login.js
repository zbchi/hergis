const authForm = document.querySelector("#auth-form");
const usernameField = document.querySelector("#username");
const passwordField = document.querySelector("#password");
const confirmField = document.querySelector("#confirm-password");
const errorBox = document.querySelector("#auth-error");
let mode = "login";
let submitting = false;

function showError(message) { errorBox.textContent = message; errorBox.hidden = !message; }
function setMode(next) {
  mode = next;
  const register = mode === "register";
  document.title = `${register ? "创建账号" : "登录"} · Hergis`;
  document.querySelector("#auth-title").innerHTML = `${register ? "从这里，安心开始" : "欢迎回来"}<span>。</span>`;
  document.querySelector("#auth-eyebrow").textContent = register ? "A SAFER START" : "WELCOME BACK";
  document.querySelector("#auth-description").textContent = register ? "创建你的账号，让每一次调查都有记录。" : "登录后，继续你的调查与核实。";
  document.querySelector("#confirm-field").hidden = !register;
  document.querySelector("#password-hint").hidden = !register;
  confirmField.required = register;
  passwordField.minLength = register ? 8 : 1;
  passwordField.autocomplete = register ? "new-password" : "current-password";
  document.querySelector("#submit-label").textContent = register ? "创建账号并开始" : "登录工作台";
  document.querySelector("#switch-description").textContent = register ? "已经有账号了？" : "第一次使用 Hergis？";
  document.querySelector("#switch-mode").innerHTML = `${register ? "返回登录" : "创建账号"} <span aria-hidden="true">↗</span>`;
  passwordField.value = "";
  confirmField.value = "";
  confirmField.setCustomValidity("");
  showError("");
}

document.querySelector("#switch-mode").addEventListener("click", () => { if (!submitting) setMode(mode === "login" ? "register" : "login"); });
document.querySelector("#toggle-password").addEventListener("click", event => {
  const show = passwordField.type === "password";
  passwordField.type = show ? "text" : "password";
  event.currentTarget.setAttribute("aria-label", show ? "隐藏密码" : "显示密码");
  event.currentTarget.setAttribute("aria-pressed", String(show));
});
for (const field of [usernameField, passwordField, confirmField]) field.addEventListener("input", () => { confirmField.setCustomValidity(""); showError(""); });

authForm.addEventListener("submit", async event => {
  event.preventDefault();
  if (submitting) return;
  showError("");
  if (mode === "register" && passwordField.value !== confirmField.value) { showError("两次输入的密码不一致，请重新确认。"); confirmField.focus(); return; }
  submitting = true;
  const controls = [...document.querySelectorAll("button, input")];
  controls.forEach(control => { control.disabled = true; });
  document.querySelector("#submit-label").textContent = mode === "register" ? "正在创建账号…" : "正在登录…";
  authForm.setAttribute("aria-busy", "true");
  try {
    const user = await HergisAuth.signIn(mode, usernameField.value.trim(), passwordField.value);
    HergisAuth.selectUser(user);
    window.location.replace("./");
  } catch (error) { showError(error.message); }
  finally {
    submitting = false;
    controls.forEach(control => { control.disabled = false; });
    authForm.removeAttribute("aria-busy");
    document.querySelector("#submit-label").textContent = mode === "register" ? "创建账号并开始" : "登录工作台";
  }
});

void HergisAuth.restore().then(user => { if (user && !submitting) { HergisAuth.selectUser(user); window.location.replace("./"); } }).catch(() => showError("暂时无法连接服务，请稍后再试。"));
window.addEventListener("pageshow", event => { if (event.persisted) window.location.reload(); });
