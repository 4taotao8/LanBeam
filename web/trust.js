"use strict";

let editing = "",
  pairingID = "",
  reversePeer = "",
  pairingBusy = false,
  targetDevice,
  targetRoot,
  targetPath = [],
  targetReady = false,
  listRequest = 0;
const keyLabel = (id) => id.slice(0, 16).toUpperCase().match(/.{4}/g).join(" ");
const maySend = () => Boolean(device()?.version >= 2 && state.trusted[selected]?.canSend);

function syncAccess() {
  const supported = device()?.version >= 2;
  const direct = maySend();
  const peer = device();
  $("getFiles").disabled = !direct || peer.version < 4;
  const hint = !peer ? "选择已配对的设备，下载对方共享的文件"
    : peer.version < 4 ? "请将对方的轻传升级至 2.2 后再下载"
    : !direct ? "请先配对，由对方选择共享目录"
    : "从 " + peer.name + " 的授权目录下载文件或文件夹";
  $("receiveHint").textContent = $("receiveHint").title = hint;
  $("askPair").hidden = !supported || direct;
  $("lock").hidden = supported;
  $("directFlag").hidden = !direct;
  $("send").querySelector("span").textContent = direct ? "选择目录" : "发送";
  const upgrade = direct && device().version >= 3 && !state.trusted[selected]?.roots?.length;
  $("newPair").disabled = !supported || (direct && !upgrade);
  $("newPair").textContent = upgrade ? "设置双向配对" : "配对当前设备";
  if ($("book").open) showBook();
}

function showBook() {
  $("selfKey").textContent = "本机标识  " + keyLabel(state.myID);
  const entries = Object.values(state.trusted);
  html(
    $("knownList"),
    entries
      .map((d) => {
        const p = state.peers.find((v) => v.id === d.id);
        const grants = [];
        if (d.canSend) grants.push("对方已授权");
        if (d.roots?.length) grants.push("开放了 " + d.roots.length + " 个目录");
        return (
          '<button class="known" data-known="' +
          d.id +
          '"><span class="device-icon">' +
          icon("shield") +
          '</span><span class="stack"><strong>' +
          esc(p?.name || d.name) +
          "</strong><small>" +
          esc(grants.join(" · ")) +
          " · " +
          (p ? "在线" : "离线") +
          "</small><small>" +
          keyLabel(d.id) +
          "</small></span><span>›</span></button>"
        );
      })
      .join("") || '<div class="blank">尚无配对设备<br>先选择附近设备，再点击「配对设备」</div>',
  );
}
function errorIn(id, msg) {
  $(id).querySelector(".error").textContent = msg;
}

function folderFields(box, initial, useDefault = false) {
  box.replaceChildren();
  const paths = document.createElement("div");
  paths.className = "paths";
  const add = document.createElement("button");
  add.className = "text";
  add.innerHTML = icon("plus") + "添加共享目录";
  function insert(value) {
    if (paths.children.length >= 16) return;
    const row = document.createElement("div");
    row.className = "row";
    row.innerHTML =
      '<input placeholder="填写本机的完整目录路径" aria-label="接收目录"><button class="square" title="浏览">' +
      icon("folder") +
      '</button><button class="square" title="移除">' +
      icon("x") +
      "</button>";
    const input = row.querySelector("input");
    input.value = value;
    row.children[1].onclick = async () => {
      try {
        const result = await api("browse");
        if (result.folder) input.value = result.folder;
      } catch (e) {
        errorIn(box.closest("dialog").id, e.message);
      }
    };
    row.children[2].onclick = () => {
      row.remove();
      add.disabled = false;
    };
    paths.append(row);
    paths.scrollTop = paths.scrollHeight;
    add.disabled = paths.children.length >= 16;
  }
  box.append(paths, add);
  initial.forEach(insert);
  add.onclick = () => insert("");
  function selectPath(path) {
    const fields = Array.from(paths.querySelectorAll("input"));
    let field = fields.find((i) => {
      const value = i.value.trim();
      return state.os === "windows"
        ? value.toUpperCase().replace(/[\\/]+$/, "") === path.slice(0, 2)
        : value === "~" || value === "~/" || value.replace(/\/+$/, "") === path;
    });
    if (!field) field = fields.find((i) => !i.value.trim());
    if (!field && useDefault && fields.length === 1 && fields[0].value === state.folder)
      field = fields[0];
    if (field) field.value = path;
    else if (add.disabled) return errorIn(box.closest("dialog").id, "最多开放 16 个目录");
    else insert(path);
    useDefault = false;
    errorIn(box.closest("dialog").id, "");
    (field || paths.lastElementChild.querySelector("input")).focus();
  }
  if (state.os === "linux") {
    const home = document.createElement("button");
    home.className = "text homeShortcut";
    home.innerHTML = icon("folder") + "主目录";
    home.onclick = async () => {
      try {
        const { folder } = await api("browse", { action: "home" });
        selectPath(folder);
      } catch (e) {
        errorIn(box.closest("dialog").id, e.message);
      }
    };
    const hint = document.createElement("p");
    hint.className = "driveHint";
    hint.textContent = "主目录授权包含文件下载和直接接收，隐藏项除外。";
    box.append(home, hint);
    return;
  }
  if (state.os !== "windows") return;
  const drives = document.createElement("div");
  drives.className = "drives";
  drives.textContent = "选择整盘";
  drives.hidden = true;
  const hint = document.createElement("p");
  hint.className = "driveHint";
  hint.textContent = "也可输入 D:\\ 等盘符。整盘授权允许对方下载盘内文件，请谨慎选择。";
  box.append(drives, hint);
  api("drives").then(({ drives: options }) => {
    for (const path of options || []) {
      const button = document.createElement("button");
      button.textContent = path;
      button.onclick = () => selectPath(path);
      drives.append(button);
      drives.hidden = false;
    }
  }).catch(() => {});
}
function pathsIn(id) {
  return Array.from($(id).querySelectorAll("input"))
    .map((i) => i.value.trim())
    .filter(Boolean);
}

function pairOptions() {
  const p = state.pair;
  if (!p || p.id !== pairingID) return;
  const choosing = !p.waiting && (p.incoming || (p.duplex && $("reverseAccess").checked));
  const existing = state.trusted[p.peer]?.roots;
  $("reverseWrap").hidden = p.incoming || !p.duplex || p.waiting;
  $("reverseLabel").textContent = existing?.length
    ? "同时修改我向对方开放的接收目录"
    : "同时允许对方向我发送和下载";
  $("pairFolders").hidden = !choosing;
  if (choosing && !$("pairFolders").children.length) {
    const paths = existing?.length ? existing.map((r) => r.path) : [state.folder];
    folderFields($("pairFolders"), paths, !existing?.length);
  }
  $("pairHelp").textContent = p.waiting
    ? "双方确认后授权才会生效。"
    : choosing
      ? "选择本机共享目录。对方可直接下载其中的文件和文件夹，也可写入新文件。已有文件不会被覆盖。"
      : !p.duplex
        ? "对方使用旧版，需在对方设备上授权。两端升级至 2.1 后可一次完成双向配对。"
        : existing?.length
          ? "保留已向对方开放的目录。你也可以在这次配对中修改它们。"
          : "不勾选时，仅你能在对方开放的目录中发送和下载文件。";
  $("allowPair").textContent = choosing ? "信任并授权" : "确认配对";
  $("allowPair").hidden = p.waiting || (!p.incoming && !p.duplex);
  $("denyPair").textContent = p.incoming && !p.waiting ? "拒绝" : "取消配对";
  errorIn("pairWindow", "");
}
$("reverseAccess").onchange = pairOptions;

function syncPair() {
  if (state.pairNotice) toast(state.pairNotice);
  const p = state.pair;
  if (!p) {
    if (pairingID) {
      $("pairWindow").close();
      pairingID = "";
    }
    return;
  }
  if (p.id === pairingID && !p.waiting) return;
  if (p.id !== pairingID) {
    pairingID = p.id;
    $("pairFolders").replaceChildren();
    $("reverseAccess").checked = !p.incoming && p.duplex && p.peer === reversePeer;
    $("pairCode").textContent = p.code;
  }
  $("pairTitle").textContent = p.waiting ? "等待对方确认" : p.incoming ? "收到配对请求" : "配对设备";
  $("pairText").textContent = p.waiting
    ? "本机已确认，正在等待 " + p.name + " 确认。"
    : p.incoming
      ? p.name + " 请求访问本机的共享目录。"
      : "正在与 " + p.name + " 配对，请确认两端数字一致。";
  pairOptions();
  if (!$("pairWindow").open) $("pairWindow").showModal();
}

async function requestPair(both = false) {
  if (!device() || pairingBusy) return;
  const id = selected;
  reversePeer = both ? id : "";
  pairingBusy = true;
  $("askPair").disabled = true;
  setTimeout(update, 100);
  try {
    const { both } = await api("pair", { id });
    toast(both ? "双向配对完成，双方均可发送和下载" : "配对完成，发送时可以选择对方的目录");
  } catch (e) {
    toast(e.message);
  } finally {
    reversePeer = "";
    pairingBusy = false;
    $("askPair").disabled = false;
    update();
  }
}
async function answer(allow) {
  const id = pairingID;
  const paths = allow && !$("pairFolders").hidden ? pathsIn("pairFolders") : [];
  if (allow && !$("pairFolders").hidden && !paths.length)
    return errorIn("pairWindow", "至少选择一个接收目录");
  const legacy = !state.pair?.duplex;
  $("allowPair").disabled = $("denyPair").disabled = true;
  try {
    await api("answer", {
      id,
      action: allow ? "allow" : "deny",
      paths,
    });
    if (allow && legacy) toast("已开放目录，可直接发送和下载");
    update();
  } catch (e) {
    errorIn("pairWindow", e.message);
  } finally {
    $("allowPair").disabled = $("denyPair").disabled = false;
  }
}
$("trusted").onclick = () => {
  if (state) {
    showBook();
    $("book").showModal();
  }
};
$("newPair").onclick = () => {
  $("book").close();
  requestPair(maySend());
};
$("askPair").onclick = () => requestPair();
$("allowPair").onclick = () => answer(true);
$("denyPair").onclick = () => answer(false);
$("pairWindow").oncancel = (e) => e.preventDefault();
$("knownList").onclick = (e) => {
  const id = e.target.closest("[data-known]")?.dataset.known;
  if (!id) return;
  const d = state.trusted[id];
  if (!d) return;
  editing = id;
  $("editTitle").textContent = d.name;
  $("editHelp").textContent =
    "设备标识 " +
    keyLabel(id) +
    "。" +
    (d.roots?.length
      ? "此设备可直接下载以下目录的内容和写入新文件。修改会停止相关传输，清空并保存可撤销授权。"
      : "本机未向此设备开放目录。选中对方后，可从「信任设备」设置双向配对，需两端都升级至 2.1。");
  $("editFolders").hidden = $("saveAccess").hidden = !d.roots?.length;
  folderFields($("editFolders"), d.roots?.map((r) => r.path) || []);
  $("forget").textContent = "移除设备";
  openDialog("editDevice");
};
async function saveAccess(forget) {
  try {
    await api("access", {
      id: editing,
      action: forget ? "forget" : "save",
      paths: pathsIn("editFolders"),
    });
    $("editDevice").close();
    update();
  } catch (e) {
    errorIn("editDevice", e.message);
  }
}
$("saveAccess").onclick = () => saveAccess(false);
$("forget").onclick = () => {
  if ($("forget").textContent === "移除设备") {
    $("forget").textContent = "确认移除";
    return;
  }
  saveAccess(true);
};

function remoteRow(name, click) {
  const row = document.createElement("button");
  row.className = "chooseDir";
  row.innerHTML = icon("folder") + '<span class="stack"></span><span>›</span>';
  row.querySelector(".stack").textContent = name;
  row.onclick = click;
  $("subfolders").append(row);
}
function crumb(text, click) {
  const b = document.createElement("button");
  b.textContent = text;
  b.onclick = click;
  if ($("crumbs").childNodes.length) {
    const sep = document.createElement("span");
    sep.textContent = "›";
    $("crumbs").append(sep);
  }
  $("crumbs").append(b);
}
function chosenTarget() {
  return targetRoot ? { root: targetRoot.id, path: targetPath.join("/") } : null;
}
async function browseTarget(root, path = []) {
  const req = ++listRequest;
  targetRoot = root;
  targetPath = path;
  targetReady = false;
  $("sendHere").disabled = true;
  errorIn("destination", "");
  $("crumbs").replaceChildren();
  crumb("已开放目录", () => browseTarget(null));
  if (root) crumb(root.name, () => browseTarget(root));
  path.forEach((name, i) => crumb(name, () => browseTarget(root, path.slice(0, i + 1))));
  $("subfolders").innerHTML = '<div class="blank">正在读取目录…</div>';
  $("destHint").textContent = "仅显示对方开放的文件夹。";
  try {
    const result = await api("folders", { id: targetDevice.id, target: chosenTarget() });
    if (req !== listRequest) return;
    $("subfolders").replaceChildren();
    if (!root) {
      for (const item of result.roots) remoteRow(item.name, () => browseTarget(item));
      $("destHint").textContent = "先打开一个目录，选择好位置后再发送。";
    } else {
      for (const name of result.dirs) remoteRow(name, () => browseTarget(root, [...path, name]));
      if (!result.dirs.length)
        $("subfolders").innerHTML = '<div class="blank">没有子文件夹，可直接发送到这里</div>';
      $("destHint").textContent = "对方已授权，此次发送无需对方确认。";
      targetReady = true;
      $("sendHere").disabled = false;
    }
  } catch (e) {
    if (req !== listRequest) return;
    $("subfolders").innerHTML = '<div class="blank">无法打开文件夹</div>';
    errorIn("destination", e.message);
    update();
  }
}
function chooseTarget() {
  targetDevice = device();
  $("remoteSummary").innerHTML =
    '<div class="device-icon">' +
    icon("monitor") +
    '</div><span class="stack"><strong>' +
    esc(targetDevice.name) +
    "</strong><small>" +
    esc($("total").textContent) +
    '</small></span><span class="tag">已配对</span>';
  $("destination").showModal();
  browseTarget(null);
}
$("destination").onclose = () => {
  listRequest++;
  targetReady = false;
};
$("sendHere").onclick = () => {
  if (!targetReady || !targetRoot) return;
  if (!maySend() || device().id !== targetDevice.id)
    return errorIn("destination", "对方已离线或授权发生变化，请重新选择");
  targetReady = false;
  $("destination").close();
  sendFiles(chosenTarget(), [targetRoot.name, ...targetPath].join("/"));
};
update();
