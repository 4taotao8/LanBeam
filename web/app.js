"use strict";
const $ = (id) => document.getElementById(id);
const paths = {
  folder: "M3 6a2 2 0 0 1 2-2h5l2.5 3H20a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6Zm0 4h18",
  settings:
    "M9.5 4.2 10.4 2h3.2l.9 2.2 2.1.9 2.3-.9 2.2 2.3-.9 2.3.9 2.1L23 11.9l-.3 2.7-2.2.8-1 2 .5 2.2-2.6 1.8-2-1.2-2.2.5L12 23l-3-.6-.5-2.3-2-1.2-2.3.4-1.6-2.8 1.4-2-.4-2.2L1.5 11l.7-3 2.4-.4 1.4-1.9V3.5L9 3z M15.45 12a3.45 3.45 0 1 1-6.9 0 3.45 3.45 0 1 1 6.9 0",
  refresh: "M20 10a8 8 0 0 0-13.7-4L3 9m0-5v5h5m-4 5a8 8 0 0 0 13.7 4l3.3-3m0 5v-5h-5",
  monitor: "M4 3h16a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM12 18v3m-4 0h8",
  plus: "M12 5v14M5 12h14",
  x: "M6 6l12 12M18 6 6 18",
  check: "m5 12 4 4L19 6",
  edit: "m4 15 12-12a1.6 1.6 0 0 1 2.3 0L21 5.7a1.6 1.6 0 0 1 0 2.3L9 20l-6 1Zm10-10 5 5",
  shield: "m12 2 8 3v6c0 5-3.1 8.5-8 11-4.9-2.5-8-6-8-11V5ZM8.5 11.5 11 14l4.5-5",
  send: "M21 3 3 10.5l7.5 3L14 21ZM10.5 13.5 21 3",
  trash: "M3 6h18M9 6V3h6v3M5 6l1 14a1 1 0 0 0 1 1h10a1 1 0 0 0 1-1l1-14m-9 4v7m4-7v7",
  swap: "M3 7h17l-4-4m5 14H4l4 4",
  copy: "M10 9h9a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-9a2 2 0 0 1-2-2v-9a2 2 0 0 1 2-2ZM15 5V4a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2",
  file: "M5 4a2 2 0 0 1 2-2h7l5 5v13a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2ZM14 2v6h5M9 13h6m-6 4h4",
  up: "M5 12 12 5l7 7m-7-7v15",
  tray: "M12 3v11m-4-4 4 4 4-4M4 16v4h16v-4",
  download: "M12 3v12m-5-5 5 5 5-5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4",
  down: "M5 12l7 7 7-7m-7 7V4",
};
const icon = (name) => `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${paths[name]}"/></svg>`;
document.querySelectorAll("[data-icon]").forEach((i) => (i.outerHTML = icon(i.dataset.icon)));
const esc = (value) =>
  String(value).replace(
    /[&<>"']/g,
    (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c],
  );
const token = location.hash.slice(1);
const headers = { "X-LanBeam": token };
let state,
  selected = "",
  staged = [],
  filter = "all",
  pendingID = "",
  detailID = "",
  timer,
  toastTimer;
let refreshing = false,
  again = false,
  failures = 0;
const terminal = (t) => ["failed", "cancelled", "done", "rejected"].includes(t.state);
const device = () => state?.peers.find((p) => p.id === selected);

function html(el, markup) {
  if (el._last !== markup) {
    el.innerHTML = markup;
    el._last = markup;
  }
}
function toast(message) {
  $("toast").textContent = message;
  $("toast").hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => ($("toast").hidden = true), 3200);
}
async function api(name, data) {
  const body = data instanceof FormData ? data : JSON.stringify(data);
  const response = await fetch("/api/" + name, { method: "POST", headers, body });
  if (response.status === 403) throw Error("本次会话已结束，请重新打开轻传");
  const value = await response.json();
  if (!response.ok) throw Error(value.error || "操作失败");
  return value;
}
function size(bytes) {
  if (bytes < 1024) return bytes + " B";
  const u = Math.min(4, Math.floor(Math.log(bytes) / Math.log(1024)));
  const n = bytes / 1024 ** u;
  return Number(n.toFixed(n >= 100 ? 0 : n >= 10 ? 1 : 2)) + " " + ["B", "KB", "MB", "GB", "TB"][u];
}
function eta(left, speed) {
  if (!speed || left <= 0) return "";
  const n = Math.ceil(left / speed);
  if (n < 60) return "剩余约 " + n + " 秒";
  if (n < 3600) return "剩余约 " + Math.ceil(n / 60) + " 分钟";
  return "剩余约 " + (n / 3600).toFixed(1) + " 小时";
}
function setStatus(online, text) {
  $("status").classList.toggle("online", online);
  $("status").lastElementChild.textContent = text;
}
function showDevices() {
  const peers = state.peers;
  peers.sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
  // A pending selection must never silently switch to a different device.
  if (!device() && !staged.length) selected = "";
  if (peers.length === 1 && !selected && !staged.length) selected = peers[0].id;
  $("count").textContent = peers.length;
  $("myname").textContent = state.name;
  $("search").hidden = !!peers.length;
  $("searchTitle").textContent = state.discovery ? "正在搜索附近设备" : "未启用自动发现";
  $("searchTip").innerHTML = state.discovery
    ? "请在另一台电脑上打开轻传<br>并连接到同一局域网"
    : state.addresses.length
      ? "请手动添加对方的设备地址"
      : "请先连接 Wi-Fi 或有线网络";
  setStatus(state.addresses.length > 0, state.addresses.length ? "局域网在线" : "网络未连接");
  html(
    $("addresses"),
    state.addresses
      .map(
        (ip) =>
          `<button class="address" data-copy="${esc(ip)}" title="复制本机地址">${esc(ip)}${icon("copy")}</button>`,
      )
      .join(""),
  );
  html(
    $("peers"),
    peers
      .map(
        (
          p,
        ) => `<button class="peer ${state.trusted[p.id] ? "has-trust" : ""} ${selected === p.id ? "selected" : ""}" data-peer="${p.id}" aria-pressed="${selected === p.id}" title="${esc(p.name)} · ${p.os === "windows" ? "Windows" : "Linux"} · ${esc(p.addr)}">
  <span class="device-icon">${icon(state.trusted[p.id] ? "shield" : "monitor")}</span>
  <span class="name"><strong class="ellipsis">${esc(p.name)}</strong><small>${esc(p.addr)}</small></span>
  <span class="indicator">${selected === p.id ? icon("check") : ""}</span>
 </button>`,
      )
      .join(""),
  );
  $("target").textContent = device() ? "→  " + device().name : staged.length ? "请选择接收设备" : "";
  syncAccess();
  $("send").disabled = !device();
  $("send").title = device() ? "发送给 " + device().name : "请先选择接收设备";
}
function fileRow(f, index = -1) {
  const remove = index >= 0;
  const folder = f.dir || f.name.endsWith("/");
  const caption = folder ? (remove ? f.count + " 项 · " + size(f.size) : "文件夹") : size(f.size);
  return `<div class="file"><div class="file-icon ${folder ? "folderGlyph" : ""}">${icon(folder ? "folder" : "file")}</div>
  <span class="file-info"><span class="${remove ? "ellipsis" : ""}" title="${esc(f.name)}">${esc(f.name)}</span><small>${caption}</small></span>
  ${remove ? `<button class="square small" data-remove="${index}" title="移除" aria-label="移除">${icon("x")}</button>` : ""}</div>`;
}
function showStaged() {
  if (state) showDevices();
  $("drop").hidden = !!staged.length;
  $("selection").hidden = !staged.length;
  $("staged").innerHTML = staged.map((f, i) => fileRow(f, i)).join("");
  $("total").textContent = staged.length + " 项 · " + size(staged.reduce((a, b) => a + b.size, 0));
}
function addFiles(list) {
  if ([...list, ...staged].reduce((n, f) => n + (f.count || 1), 0) > 10000) {
    releaseFiles(list);
    return toast("每批最多 10000 个文件和目录");
  }
  if ([...list].some((f) => f.skipped)) toast("已跳过符号链接或特殊文件");
  staged.push(...list);
  showStaged();
  if (!device()) toast("请在附近设备中选择接收方");
}
function jobRow(t) {
  const incoming = t.direction === "receive",
    active = !terminal(t);
  const running = ["running", "checking"].includes(t.state);
  const percent = t.total ? Math.min(100, (t.done / t.total) * 100) : t.state === "checking" ? 100 : 0;
  const f = t.files[t.index];
  const first = t.saved[0] || t.files[0].name;
  const caption =
    terminal(t) && t.files.length > 1
      ? first + " 等 " + t.files.length + " 项"
      : t.files.length > 1
        ? `${f.name}（${t.index + 1}/${t.files.length}）`
        : t.saved[0] || f.name;
  const status = {
    connecting: "连接中",
    pending: incoming ? "等待接收" : "等待对方接收",
    accepting: "确认中",
    ready: "准备发送",
    done: "已完成",
    failed: "传输失败",
    rejected: "已拒绝",
    cancelled: "已取消",
    checking: "校验中",
    running: percent.toFixed(1) + "%",
  }[t.state];
  const sub = `${incoming ? "来自" : "发往"} ${esc(t.name)} · ${size(t.total)}${t.pull ? (incoming ? " · 主动下载" : " · 对方下载") : t.direct ? " · 直接发送" : ""}`;
  const duration =
    t.duration < 0.01
      ? "不到 0.01 秒"
      : t.duration < 60
        ? Number(t.duration.toFixed(2)) + " 秒"
        : Math.floor(t.duration / 60) + " 分 " + Math.floor(t.duration % 60) + " 秒";
  let extra =
    t.state === "pending"
      ? "核对码  " + t.code
      : t.state === "done" && t.total
        ? "平均 " + size(t.average) + "/s · 用时 " + duration
        : t.message;
  if (t.state === "done" && t.skipped) extra += (extra ? " · " : "") + "已跳过 " + t.skipped + " 个隐藏项或链接";
  return `<div class="row">
  <div class="dir-icon ${t.direction}">${icon(incoming ? "down" : "up")}</div>
  <div class="job-title"><button class="ellipsis" data-detail="${t.id}" title="查看详情">${esc(caption)}</button><span class="meta ellipsis">${sub}</span></div>
  <span class="job-state ${t.state}">${status}</span>
  ${
    active
      ? `<button class="square small" data-cancel="${t.id}" title="取消传输" aria-label="取消传输">${icon("x")}</button>`
      : t.saved.length
        ? `<button class="square small" data-open="${t.id}" title="打开所在文件夹">${icon("folder")}</button>`
        : ""
  }
 </div>
 ${
   running
     ? `<div class="progress"><div style="width:${percent}%"></div></div>
 <div class="stats"><span>${size(t.done)} / ${size(t.total)}</span><div class="spacer"></div><span>${eta(t.total - t.done, t.speed)}</span><b>${size(t.speed)}/s</b></div>`
     : ""
 }
 ${extra ? `<p class="reason ${t.state}">${esc(extra)}</p>` : ""}`;
}
function showJobs() {
  const list = state.jobs.filter((t) => filter === "all" || filter === t.direction);
  $("empty").hidden = list.length > 0;
  $("clear").disabled = !state.jobs.some(terminal);
  html($("jobs"), list.map((t) => `<article class="job">${jobRow(t)}</article>`).join(""));
  if ($("detail").open) showDetail(detailID);
  const req = state.jobs.filter((t) => t.direction === "receive" && t.state === "pending").pop();
  if (req && req.id !== pendingID) {
    pendingID = req.id;
    $("match").textContent = req.code;
    $("from").textContent =
      req.name + "（" + req.addr + "）想发送 " + req.files.length + " 项，共 " + size(req.total);
    $("offered").innerHTML = req.files.map((f) => fileRow(f)).join("");
    $("saveTo").textContent = "保存到 " + req.folder;
    $("accept").textContent = "接收 " + size(req.total);
    $("offered").scrollTop = 0;
    if (!$("incoming").open) $("incoming").showModal();
    document.title = "收到来自 " + req.name + " 的文件 · 轻传";
  } else if (!req && pendingID) {
    pendingID = "";
    $("incoming").close();
    document.title = "轻传 · LanBeam";
  }
}
function showDetail(id) {
  const t = state.jobs.find((t) => t.id === id);
  if (!t) return $("detail").close();
  detailID = id;
  const d = new Date(t.started).toLocaleTimeString("zh-CN", { hour12: false });
  html(
    $("detailBody"),
    `<p>${t.direction === "receive" ? "来自" : "发往"} ${esc(t.name)}（${esc(t.addr)}）</p>
 <p class="subtle">${d} · ${t.files.length} 项 · ${size(t.total)}</p>
 ${t.destination ? "<p class='note'>目标目录 " + esc(t.destination) + "</p>" : ""}
 <div class="detail-files">${t.files.map((f, i) => fileRow({ name: t.saved[i] || f.name, size: f.size })).join("")}</div>
 ${t.saved.length ? `<p class="note">已保存 ${t.saved.length} 项到 ${esc(t.folder)}</p>` : ""}
 ${t.message ? `<p class="note">${esc(t.message)}</p>` : ""}`,
  );
  if (!$("detail").open) $("detail").showModal();
}
async function update() {
  if (refreshing) {
    again = true;
    return;
  }
  clearTimeout(timer);
  refreshing = true;
  try {
    const previous = new Map((state?.jobs || []).map((j) => [j.id, j]));
    const known = {};
    for (const [id, t] of previous) known[id] = t.saved.length;
    const next = await api("state", { known });
    for (const t of next.jobs) {
      if (t.files === null) {
        const last = previous.get(t.id);
        t.files = last.files;
        t.saved = t.saved.length ? last.saved.concat(t.saved) : last.saved;
      }
    }
    if (
      state &&
      next.jobs.some(
        (t) =>
          t.direction === "receive" &&
          t.state === "running" &&
          !state.jobs.some((j) => j.id === t.id && j.state === "running"),
      )
    )
      setFilter("all");
    state = next;
    $("toTray").hidden = !state.trayReady;
    if (state.drops?.length) {
      if (document.querySelector("dialog[open]")) {
        releaseFiles(state.drops);
        toast("请先关闭对话框，再拖入文件");
      } else addFiles(state.drops);
    }
    if (state.dropError) toast(state.dropError);
    failures = 0;
    showDevices();
    showJobs();
    syncPair();
  } catch (err) {
    console.error(err);
    if (++failures >= 3) setStatus(false, "服务已断开，请重新打开轻传");
  } finally {
    refreshing = false;
    // File transfer continues in Go while the window is in the tray.
    const delay = document.hidden ? 5000 : state?.jobs.some((t) => !terminal(t)) ? 360 : 800;
    timer = setTimeout(update, again ? 0 : delay);
    again = false;
  }
}
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) update();
});
function setFilter(value) {
  filter = value;
  $("tabs")
    .querySelectorAll("button")
    .forEach((b) => b.classList.toggle("chosen", b.dataset.filter === filter));
}
async function action(action, id) {
  try {
    await api("action", { action, id });
    update();
  } catch (e) {
    toast(e.message);
  }
}
function openDialog(id) {
  const d = $(id);
  d.querySelector(".error").textContent = "";
  d.showModal();
}
$("credits").ontoggle = async () => {
  const pre = $("credits").querySelector("pre");
  if ($("credits").open && !pre.textContent)
    pre.textContent = await (await fetch("/notices.txt")).text();
};
$("toTray").onclick = async () => {
  try {
    await api("minimize");
  } catch (e) {
    toast(e.message);
  }
};
let prefRequest = 0;
async function preferences() {
  if (!state) return;
  const os = state.os === "windows" ? "Windows" : "Linux";
  const arch = state.arch === "arm64" ? "ARM64" : "x64";
  $("platform").textContent = " · " + os + " " + arch;
  $("rename").value = state.name;
  $("dir").value = state.folder;
  const request = ++prefRequest;
  const startup = $("startup");
  startup.checked = startup.defaultChecked = false;
  startup.disabled = true;
  openDialog("prefs");
  try {
    const result = await api("startup");
    if (request !== prefRequest) return;
    startup.checked = startup.defaultChecked = result.enabled;
    startup.disabled = false;
  } catch (e) {
    if (request === prefRequest) errorIn("prefs", "无法读取开机启动设置，其他设置仍可保存。");
  }
}
async function openFolder(id) {
  try {
    await api("open", { id });
  } catch (e) {
    toast(e.message);
  }
}
$("peers").onclick = (e) => {
  const p = e.target.closest("[data-peer]");
  if (!p) return;
  selected = p.dataset.peer;
  showDevices();
};
$("addresses").onclick = async (e) => {
  const b = e.target.closest("[data-copy]");
  if (!b) return;
  const ip = b.dataset.copy;
  try {
    await navigator.clipboard.writeText(ip);
    toast("已复制 " + ip);
  } catch {
    const tmp = document.createElement("input");
    tmp.value = ip;
    document.body.append(tmp);
    tmp.select();
    const ok = document.execCommand("copy");
    tmp.remove();
    toast(ok ? "已复制 " + ip : ip);
  }
};
$("refresh").onclick = async () => {
  $("refresh").classList.add("spinning");
  setTimeout(() => $("refresh").classList.remove("spinning"), 760);
  try {
    await api("refresh");
    setTimeout(update, 450);
  } catch (e) {
    toast(e.message);
  }
};
$("settings").onclick = $("edit").onclick = preferences;
$("open").onclick = () => openFolder("");
$("manual").onclick = () => {
  $("ip").value = "";
  openDialog("addDevice");
  $("ip").focus();
};
$("pair").onsubmit = async (e) => {
  e.preventDefault();
  $("connect").disabled = true;
  $("connect").textContent = "连接中…";
  try {
    const p = await api("manual", { address: $("ip").value.trim() });
    selected = p.id;
    $("addDevice").close();
    update();
    toast("已连接设备");
  } catch (e) {
    $("pair").querySelector(".error").textContent = e.message;
  } finally {
    $("connect").disabled = false;
    $("connect").textContent = "连接设备";
  }
};
$("browse").onclick = async () => {
  $("browse").disabled = true;
  try {
    const { folder } = await api("browse");
    if (folder) $("dir").value = folder;
  } catch (e) {
    $("prefs").querySelector(".error").textContent = e.message;
  } finally {
    $("browse").disabled = false;
  }
};
$("savePrefs").onsubmit = async (e) => {
  e.preventDefault();
  try {
    const settings = { name: $("rename").value, folder: $("dir").value };
    const startup = $("startup");
    if (!startup.disabled && startup.checked !== startup.defaultChecked) settings.startup = startup.checked;
    await api("settings", settings);
    $("prefs").close();
    update();
    toast("设置已保存");
  } catch (e) {
    $("prefs").querySelector(".error").textContent = e.message;
  }
};
document
  .querySelectorAll("[data-close]")
  .forEach((b) => (b.onclick = () => b.closest("dialog").close()));
$("picker").onchange = (e) => {
  addFiles(e.target.files);
  e.target.value = "";
};
$("drop").onclick = (e) => {
  if (e.target.closest("#pickFolder")) return;
  $("picker").click();
};
$("more").onclick = () => $("picker").click();
$("pickFolder").onclick = $("moreFolder").onclick = async () => {
  $("pickFolder").disabled = $("moreFolder").disabled = true;
  try {
    const f = await api("pick-folder");
    if (f.native) addFiles([f]);
  } catch (e) {
    toast(e.message);
  } finally {
    $("pickFolder").disabled = $("moreFolder").disabled = false;
  }
};
function releaseFiles(files) {
  const tokens = Array.from(files)
    .map((f) => f.native)
    .filter(Boolean);
  if (tokens.length) api("release", { tokens }).catch(() => {});
}
$("reset").onclick = () => {
  releaseFiles(staged);
  staged = [];
  showStaged();
};
$("staged").onclick = (e) => {
  const b = e.target.closest("[data-remove]");
  if (b) {
    releaseFiles(staged.splice(Number(b.dataset.remove), 1));
    showStaged();
  }
};
let dragDepth = 0;
document.addEventListener("dragover", (e) => {
  e.preventDefault();
  if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
});
document.addEventListener("dragenter", (e) => {
  e.preventDefault();
  dragDepth++;
  document.body.classList.add("drag");
});
document.addEventListener("dragleave", () => {
  if (--dragDepth <= 0) {
    dragDepth = 0;
    document.body.classList.remove("drag");
  }
});

// Keep browser-provided File objects locally until the recipient accepts.
async function readTree(entry, budget) {
  const entries = [];
  let size = 0;
  async function walk(current, prefix) {
    if (--budget.left < 0) throw Error("每批最多 10000 个文件和目录");
    const path = prefix + current.name;
    if (current.isFile) {
      const blob = await new Promise((resolve, reject) => current.file(resolve, reject));
      entries.push({ name: path, size: blob.size, blob });
      size += blob.size;
    } else if (current.isDirectory) {
      entries.push({ name: path + "/", size: 0 });
      const reader = current.createReader();
      while (true) {
        const children = await new Promise((resolve, reject) => reader.readEntries(resolve, reject));
        if (!children.length) break;
        for (const child of children) await walk(child, path + "/");
      }
    }
  }
  await walk(entry, "");
  return { name: entry.name, size, dir: entry.isDirectory, count: entries.length, entries };
}
document.addEventListener("drop", async (e) => {
  e.preventDefault();
  dragDepth = 0;
  document.body.classList.remove("drag");
  if (document.querySelector("dialog[open]")) return;
  try {
    const files = Array.from(e.dataTransfer.files || []);
    const items = Array.from(e.dataTransfer.items || []).filter((i) => i.kind === "file");
    const roots = items.map((item) => item.webkitGetAsEntry?.());
    if (roots.some((r) => r?.isDirectory)) {
      if (roots.some((r) => !r)) throw Error("部分文件无法读取，请使用选择按钮添加");
      const out = [],
        budget = { left: 10000 };
      for (const entry of roots) out.push(await readTree(entry, budget));
      addFiles(out);
    } else if (files.length) addFiles(files);
    else toast("无法读取拖放内容，请点击选择文件或文件夹");
  } catch (e) {
    toast(e.message || "无法读取拖入的文件夹");
  }
});
$("send").onclick = () => {
  if (!device() || !staged.length) return;
  if (maySend()) chooseTarget();
  else sendFiles(null, "");
};
async function sendFiles(target, label) {
  if (!device() || !staged.length) return;
  if (state.jobs.filter((t) => t.direction === "send" && !terminal(t)).length >= 3)
    return toast("最多同时发送 3 批文件");
  const files = staged;
  const native = files.map((f) => f.native).filter(Boolean);
  const entries = files
    .filter((f) => !f.native)
    .flatMap((f) => f.entries || [{ name: f.name, size: f.size, blob: f }]);
  const manifest = {
    peer: selected,
    target,
    label,
    native,
    files: entries.map((f) => ({ name: f.name, size: f.size })),
  };
  staged = [];
  showStaged();
  setFilter("all");
  $("jobs").scrollTop = 0;
  setTimeout(update, 80);
  try {
    const offer = await api("offer", manifest);
    if (!offer.id) return;
    const data = new FormData();
    for (const entry of entries) if (entry.blob) data.append("file", entry.blob, "payload");
    if (!entries.some((f) => f.blob)) data.append("start", "1");
    await api("send?id=" + offer.id, data);
  } catch (e) {
    toast(e instanceof TypeError ? "发送已中断，请查看传输记录" : e.message);
    if (!(e instanceof TypeError) && !staged.length) {
      staged = files;
      showStaged();
    }
  } finally {
    if (staged !== files) releaseFiles(files);
    update();
  }
}
$("tabs").onclick = (e) => {
  if (e.target.dataset.filter && state) {
    setFilter(e.target.dataset.filter);
    showJobs();
  }
};
$("clear").onclick = () => action("clear");
$("jobs").onclick = (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  if (b.dataset.open) openFolder(b.dataset.open);
  if (b.dataset.cancel) action("cancel", b.dataset.cancel);
  if (b.dataset.detail) showDetail(b.dataset.detail);
};
$("incoming").oncancel = (e) => e.preventDefault();
$("accept").onclick = () => {
  setFilter("all");
  action("accept", pendingID);
};
$("reject").onclick = () => action("reject", pendingID);
window.addEventListener("pagehide", () =>
  fetch("/api/leave", { method: "POST", headers, keepalive: true }).catch(() => {}),
);
