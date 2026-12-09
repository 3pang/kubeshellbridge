// 网页入口。
// boot 先请求 /api/me。未登录时显示登录表单，已登录时显示终端和审计。
// 终端连接 /api/terminal。二进制帧是键盘输入，文本帧是窗口尺寸。
// 审计数据来自 /api/audit/commands 和 /api/audit/sessions。
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import "./main.css";

const app = document.getElementById("app");

let me = null;
let ws = null;
let term = null;
let fit = null;
let resizeObserver = null;
let exitSeen = false;
let auditTimer = null;
let auditOffset = 0;
let auditMode = "commands";
let selectedCommand = null;

async function api(path, options = {}) {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });
  const text = await res.text();
  let body = null;
  if (text) {
    try { body = JSON.parse(text); } catch { body = text; }
  }
  if (!res.ok) {
    const err = new Error(body && body.error ? body.error : "请求失败");
    err.status = res.status;
    throw err;
  }
  return body;
}

function el(tag, attrs, children) {
  const node = document.createElement(tag);
  Object.entries(attrs || {}).forEach(([key, value]) => {
    if (key === "class") node.className = value;
    else if (key === "text") node.textContent = value;
    else if (key.startsWith("on") && typeof value === "function") node.addEventListener(key.slice(2).toLowerCase(), value);
    else if (value != null) node.setAttribute(key, String(value));
  });
  (children || []).forEach((child) => node.append(child));
  return node;
}

async function boot() {
  try {
    me = await api("/api/me");
    renderApp();
  } catch {
    me = null;
    renderLogin();
  }
}

function renderLogin(message) {
  stopAudit();
  closeSocket();
  app.replaceChildren(el("div", { class: "login-wrap" }, [
    el("form", { class: "login-card", onsubmit: onLogin }, [
      el("div", { class: "brand-mark" }, [el("i", { text: ">_" }), document.createTextNode("KubeShellGate")]),
      el("h1", { text: "登录" }),
      el("p", { class: "sub", text: "使用管理员账号进入集群终端。命令、输出和退出码会记到审计。" }),
      el("label", { for: "username", text: "用户名" }),
      el("input", { id: "username", type: "text", name: "username", autocomplete: "username", required: "true" }),
      el("label", { for: "password", text: "密码" }),
      el("input", { id: "password", type: "password", name: "password", autocomplete: "current-password", required: "true" }),
      el("p", { class: "error", id: "login-error", text: message || "" }),
      el("button", { class: "btn primary block", type: "submit", text: "进入" }),
    ]),
  ]));
  const user = document.getElementById("username");
  if (user) user.focus();
}

async function onLogin(event) {
  event.preventDefault();
  const username = document.getElementById("username").value.trim();
  const password = document.getElementById("password").value;
  const err = document.getElementById("login-error");
  err.textContent = "";
  try {
    await api("/api/login", { method: "POST", body: JSON.stringify({ username, password }) });
    me = await api("/api/me");
    renderApp();
  } catch (e) {
    err.textContent = e.message || "登录失败";
  }
}

function renderApp() {
  const cluster = me.cluster || "";
  app.replaceChildren(el("div", { class: "app" }, [
    el("header", { class: "topbar" }, [
      el("div", { class: "brand-mark" }, [el("i", { text: ">_" }), document.createTextNode("KubeShellGate")]),
      el("nav", { class: "tabs" }, [
        el("button", { class: "tab active", id: "tab-terminal", type: "button", text: "终端", onclick: () => showView("terminal") }),
        el("button", { class: "tab", id: "tab-audit", type: "button", text: "审计", onclick: () => showView("audit") }),
      ]),
      el("div", { class: "spacer" }),
      el("span", { class: "meta", text: me.username + " · " + cluster }),
      el("button", { class: "btn", type: "button", text: "退出", onclick: logout }),
    ]),
    el("main", { class: "main" }, [
      el("section", { class: "terminal-view", id: "view-terminal" }, [
        el("div", { class: "toolbar" }, [
          el("span", { class: "dot off", id: "conn-dot" }),
          el("span", { id: "conn-label", text: "未连接" }),
          el("span", { class: "spacer" }),
          el("span", { text: "以集群管理员权限执行 kubectl / helm" }),
          el("button", { class: "btn", type: "button", text: "新会话", onclick: newSession }),
        ]),
        el("div", { class: "terminal-host", id: "terminal" }),
      ]),
      el("section", { class: "audit-view hidden", id: "view-audit" }, [
        el("div", { class: "filters" }, [
          el("button", { class: "btn", id: "mode-commands", type: "button", text: "命令", onclick: () => setAuditMode("commands") }),
          el("button", { class: "btn", id: "mode-sessions", type: "button", text: "会话", onclick: () => setAuditMode("sessions") }),
          el("input", { id: "f-user", type: "text", placeholder: "用户" }),
          el("input", { id: "f-ns", type: "text", placeholder: "命名空间" }),
          el("input", { id: "f-q", type: "text", placeholder: "命令包含" }),
          el("button", { class: "btn primary", type: "button", text: "查询", onclick: () => loadAudit(true) }),
        ]),
        el("div", { class: "table-wrap", id: "audit-table" }),
        el("div", { class: "output-pane", id: "output-pane" }, [
          el("div", { class: "output-head" }, [
            el("span", { id: "output-title", text: "输出" }),
            el("a", { id: "output-download", href: "#", class: "hidden", text: "下载完整输出" }),
          ]),
          el("pre", { class: "output", id: "output-body", text: "选择一条命令查看完整输出。" }),
        ]),
      ]),
    ]),
  ]));
  const q = document.getElementById("f-q");
  q.addEventListener("keydown", (event) => {
    if (event.key === "Enter") loadAudit(true);
  });
  ensureTerm();
  connect();
  showView("terminal");
}

function showView(name) {
  const audit = document.getElementById("view-audit");
  const enteringAudit = name === "audit" && audit.classList.contains("hidden");
  document.getElementById("view-terminal").classList.toggle("hidden", name !== "terminal");
  audit.classList.toggle("hidden", name !== "audit");
  document.getElementById("tab-terminal").classList.toggle("active", name === "terminal");
  document.getElementById("tab-audit").classList.toggle("active", name === "audit");
  if (name === "terminal") {
    stopAudit();
    if (fit) {
      fit.fit();
      sendResize();
    }
    if (term) term.focus();
    return;
  }
  if (enteringAudit) {
    loadAudit(true);
    stopAudit();
    auditTimer = setInterval(() => loadAudit(false), 5000);
  }
}

function setStatus(text, on) {
  const label = document.getElementById("conn-label");
  const dot = document.getElementById("conn-dot");
  if (label) label.textContent = text;
  if (dot) dot.className = "dot " + (on ? "on" : "off");
}

function ensureTerm() {
  const host = document.getElementById("terminal");
  if (!host || term) return;
  term = new Terminal({
    cursorBlink: true,
    fontFamily: 'Consolas, "Cascadia Mono", "Sarasa Mono SC", ui-monospace, monospace',
    fontSize: 14,
    lineHeight: 1.2,
    scrollback: 10000,
    theme: {
      background: "#0e1116",
      foreground: "#e6edf3",
      cursor: "#3dd68c",
      selectionBackground: "#264f78",
    },
  });
  fit = new FitAddon();
  term.loadAddon(fit);
  term.open(host);
  fit.fit();
  term.onData((data) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(new TextEncoder().encode(data));
    }
  });
  resizeObserver = new ResizeObserver(() => {
    if (!document.getElementById("view-terminal") || document.getElementById("view-terminal").classList.contains("hidden")) return;
    fit.fit();
    sendResize();
  });
  resizeObserver.observe(host);
}

function sendResize() {
  if (!ws || ws.readyState !== WebSocket.OPEN || !term) return;
  ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
}

// connect 建立终端 WebSocket。服务端的 exit 文本帧表示会话已经结束。
function connect() {
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return;
  exitSeen = false;
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  ws = new WebSocket(proto + "//" + location.host + "/api/terminal");
  ws.binaryType = "arraybuffer";
  setStatus("连接中", false);
  ws.onopen = () => {
    setStatus("已连接", true);
    sendResize();
    term.focus();
  };
  ws.onmessage = (event) => {
    if (typeof event.data === "string") {
      try {
        const msg = JSON.parse(event.data);
        if (msg.type === "exit" && term) {
          exitSeen = true;
          term.write("\r\n\x1b[33m" + (msg.reason || "会话已结束") + "\x1b[0m\r\n");
        }
      } catch { /* ignore */ }
      return;
    }
    if (term) term.write(new Uint8Array(event.data));
  };
  ws.onclose = () => {
    setStatus("已断开", false);
    if (!exitSeen && term) term.write("\r\n\x1b[33m连接已断开\x1b[0m\r\n");
  };
}

function closeSocket() {
  if (ws) {
    const current = ws;
    ws = null;
    current.onclose = null;
    current.close();
  }
}

function newSession() {
  closeSocket();
  if (term) term.reset();
  connect();
}

async function logout() {
  stopAudit();
  closeSocket();
  try { await api("/api/logout", { method: "POST", body: "{}" }); } catch { /* already logged out */ }
  me = null;
  if (term) {
    term.dispose();
    term = null;
    fit = null;
  }
  if (resizeObserver) {
    resizeObserver.disconnect();
    resizeObserver = null;
  }
  renderLogin();
}

function stopAudit() {
  if (auditTimer) {
    clearInterval(auditTimer);
    auditTimer = null;
  }
}

function setAuditMode(mode) {
  auditMode = mode;
  auditOffset = 0;
  document.getElementById("f-user").classList.toggle("hidden", mode !== "commands");
  document.getElementById("f-ns").classList.toggle("hidden", mode !== "commands");
  document.getElementById("f-q").classList.toggle("hidden", mode !== "commands");
  document.getElementById("output-pane").classList.toggle("hidden", mode !== "commands");
  loadAudit(true);
}

// loadAudit 拉取当前页的命令或会话。reset 为 true 时从最新一条开始。
async function loadAudit(reset) {
  if (reset) auditOffset = 0;
  const table = document.getElementById("audit-table");
  if (!table) return;
  try {
    if (auditMode === "sessions") {
      const data = await api("/api/audit/sessions?limit=100&offset=" + auditOffset);
      renderSessions(data.sessions || [], data.has_more);
    } else {
      const params = new URLSearchParams({
        username: document.getElementById("f-user").value.trim(),
        namespace: document.getElementById("f-ns").value.trim(),
        q: document.getElementById("f-q").value.trim(),
        limit: "100",
        offset: String(auditOffset),
      });
      const data = await api("/api/audit/commands?" + params.toString());
      renderCommands(data.commands || [], data.has_more);
    }
  } catch (e) {
    if (e.status === 401) renderLogin("登录已过期");
    else table.replaceChildren(el("div", { class: "empty", text: e.message || "查询失败" }));
  }
}

function renderCommands(rows, hasMore) {
  const table = document.getElementById("audit-table");
  const wrap = document.createElement("table");
  wrap.append(el("thead", {}, [el("tr", {}, [
    el("th", { text: "时间" }),
    el("th", { text: "用户" }),
    el("th", { text: "集群" }),
    el("th", { text: "命名空间" }),
    el("th", { text: "命令" }),
    el("th", { text: "退出码" }),
  ])]));
  const body = document.createElement("tbody");
  if (rows.length === 0) {
    body.append(el("tr", {}, [el("td", { colspan: "6", text: "没有记录" })]));
  }
  rows.forEach((row) => {
    const tr = el("tr", { class: "clickable" + (selectedCommand === row.id ? " selected" : ""), onclick: () => openCommand(row) }, [
      el("td", { text: formatTime(row.started_at) }),
      el("td", { text: row.username }),
      el("td", { text: row.cluster }),
      el("td", { text: row.namespace }),
      el("td", { class: "cmd", text: row.command || (row.ended_at ? "（空）" : "（等待命令文本）") }),
      el("td", {}, [exitBadge(row)]),
    ]);
    body.append(tr);
  });
  wrap.append(body);
  table.replaceChildren(wrap);
  const paging = document.createElement("div");
  paging.className = "filters";
  if (auditOffset > 0) {
    paging.append(el("button", { class: "btn", type: "button", text: "最新", onclick: () => { auditOffset = 0; loadAudit(false); } }));
  }
  if (hasMore) {
    paging.append(el("button", { class: "btn", type: "button", text: "更早的记录", onclick: () => { auditOffset += 100; loadAudit(false); } }));
  }
  if (paging.childNodes.length) table.append(paging);
}

function renderSessions(rows) {
  const table = document.getElementById("audit-table");
  const wrap = document.createElement("table");
  wrap.append(el("thead", {}, [el("tr", {}, [
    el("th", { text: "开始" }),
    el("th", { text: "结束" }),
    el("th", { text: "用户" }),
    el("th", { text: "集群" }),
    el("th", { text: "命名空间" }),
    el("th", { text: "结束原因" }),
    el("th", { text: "" }),
  ])]));
  const body = document.createElement("tbody");
  if (rows.length === 0) body.append(el("tr", {}, [el("td", { colspan: "7", text: "没有会话" })]));
  rows.forEach((row) => {
    body.append(el("tr", {}, [
      el("td", { text: formatTime(row.started_at) }),
      el("td", { text: row.ended_at ? formatTime(row.ended_at) : "进行中" }),
      el("td", { text: row.username }),
      el("td", { text: row.cluster }),
      el("td", { text: row.namespace }),
      el("td", { text: reasonLabel(row.end_reason) }),
      el("td", {}, [el("a", { href: "/api/audit/sessions/" + row.id + "/output?download=1", text: "全程输出" })]),
    ]));
  });
  wrap.append(body);
  table.replaceChildren(wrap);
}

function exitBadge(row) {
  if (!row.ended_at) return el("span", { class: "badge run", text: "运行中" });
  if (row.exit_code == null) return el("span", { class: "badge", text: "中断" });
  if (row.exit_code === 0) return el("span", { class: "badge ok", text: "0" });
  return el("span", { class: "badge bad", text: String(row.exit_code) });
}

async function openCommand(row) {
  selectedCommand = row.id;
  document.querySelectorAll("#audit-table tr").forEach((tr) => tr.classList.remove("selected"));
  const title = document.getElementById("output-title");
  const body = document.getElementById("output-body");
  const link = document.getElementById("output-download");
  title.textContent = row.command || "输出";
  body.textContent = "加载中…";
  link.classList.add("hidden");
  try {
    const res = await fetch("/api/audit/commands/" + row.id + "/output?max=2000000", { credentials: "same-origin" });
    if (res.status === 401) {
      renderLogin("登录已过期");
      return;
    }
    const text = await res.text();
    body.textContent = text || "（无输出）";
    if (res.headers.get("X-Output-Truncated") === "1") {
      link.href = "/api/audit/commands/" + row.id + "/output?download=1";
      link.classList.remove("hidden");
      link.textContent = "下载完整输出（" + res.headers.get("X-Output-Bytes") + " 字节）";
    }
  } catch (e) {
    body.textContent = e.message || "读取失败";
  }
}

function formatTime(value) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString();
}

function reasonLabel(reason) {
  const labels = {
    idle: "空闲超时",
    max_lifetime: "达到最长时限",
    client_disconnect: "连接断开",
    shutdown: "服务关闭",
    process_exit: "进程退出",
    audit_error: "审计写入失败",
    start_failed: "启动失败",
  };
  if (!reason) return "进行中";
  return labels[reason] || reason;
}

boot();
