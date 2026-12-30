"use strict";

(() => {
  const dialog = $("pullDialog");
  const list = $("pullList");
  const all = $("pullAll");
  const start = $("pullStart");
  let peer, root, parts, chosenFolder, generation = 0, busy = false;
  let entries = [];
  const checked = new Set();

  function saveTo(folder) {
    chosenFolder = folder;
    $("pullFolder").textContent = $("pullFolder").title = folder;
  }
  function summary() {
    const n = checked.size;
    all.checked = n > 0 && n === entries.length;
    all.indeterminate = n > 0 && n < entries.length;
    start.disabled = !n || busy;
    $("pullTotal").textContent = n ? "已选 " + n + " 项" : "";
    start.querySelector("span").textContent = busy ? "准备中…" : "下载";
  }
  function renderRow(name, directory, action, index) {
    const row = document.createElement("div");
    row.className = directory ? "pull-row folder" : "pull-row";
    let box;
    if (index !== undefined) {
      box = document.createElement("input");
      box.type = "checkbox";
      box.setAttribute("aria-label", "选择 " + name);
      box.onchange = () => {
        if (box.checked) checked.add(index);
        else checked.delete(index);
        row.classList.toggle("checked", box.checked);
        summary();
      };
      row.append(box);
    }
    const button = document.createElement("button");
    button.innerHTML = icon(directory ? "folder" : "file") + "<span></span><small></small>";
    button.querySelector("span").textContent = name;
    button.querySelector("small").textContent = directory ? "›" : size(entries[index].size);
    button.onclick = directory ? action : () => box.click();
    row.append(button);
    list.append(row);
  }
  function crumb(name, go) {
    const b = document.createElement("button");
    b.textContent = name;
    b.onclick = go;
    const path = $("pullPath");
    if (path.childNodes.length) {
      const sep = document.createElement("span");
      sep.textContent = "›";
      path.append(sep);
    }
    path.append(b);
  }
  function target() {
    return root ? { root: root.id, path: parts.join("/") } : null;
  }
  function empty(text) {
    list.innerHTML = '<div class="blank"></div>';
    list.firstChild.textContent = text;
  }

  async function load(next, path = []) {
    if (busy) return;
    const request = ++generation;
    root = next;
    parts = path;
    checked.clear();
    entries = [];
    summary();
    errorIn("pullDialog", "");
    $("pullPath").replaceChildren();
    crumb("共享目录", () => load(null));
    if (root) crumb(root.name, () => load(root));
    parts.forEach((name, i) => crumb(name, () => load(root, parts.slice(0, i + 1))));
    $("pullTools").hidden = true;
    $("pullHint").textContent = "";
    empty("正在读取目录…");
    try {
      const result = await api("shared", { id: peer.id, target: target() });
      if (request !== generation) return;
      list.replaceChildren();
      list.scrollTop = 0;
      if (!root) {
        for (const item of result.roots || []) renderRow(item.name, true, () => load(item));
        if (!list.childNodes.length) empty("对方还没有开放目录");
        $("pullHint").textContent = "打开对方授权的目录，选择要下载的文件或文件夹。";
        return;
      }
      entries = result.files || [];
      $("pullTools").hidden = !entries.length;
      $("pullCount").textContent = entries.length + " 项";
      entries.forEach((item, index) => {
        const directory = item.name.endsWith("/");
        const name = directory ? item.name.slice(0, -1) : item.name;
        renderRow(name, directory, () => load(root, [...parts, name]), index);
      });
      if (!entries.length) empty("这里没有可下载的项目");
      $("pullHint").textContent = "点名称进入子目录，勾选文件夹可下载整个文件夹。隐藏项和链接会跳过。";
    } catch (e) {
      if (request !== generation) return;
      empty("无法打开目录");
      errorIn("pullDialog", e.message);
      update();
    }
  }
  all.onchange = () => {
    checked.clear();
    list.querySelectorAll("input").forEach((box, i) => {
      box.checked = all.checked;
      box.closest(".pull-row").classList.toggle("checked", all.checked);
      if (all.checked) checked.add(i);
    });
    summary();
  };
  $("getFiles").onclick = () => {
    if (!maySend() || device().version < 4) return;
    peer = device();
    $("pullPeer").textContent = peer.name;
    saveTo(state.folder);
    openDialog("pullDialog");
    load(null);
  };
  $("pullBrowse").onclick = async () => {
    const request = generation;
    try {
      const { folder } = await api("browse");
      if (folder && request === generation) saveTo(folder);
    } catch (e) {
      errorIn("pullDialog", e.message);
    }
  };
  $("pullRefresh").onclick = () => load(root, parts);
  dialog.onclose = () => { generation++; };
  dialog.oncancel = (e) => { if (busy) e.preventDefault(); };
  start.onclick = async () => {
    if (busy || !checked.size || !root) return;
    if (!state.trusted[peer.id]?.canSend || !state.peers.some((p) => p.id === peer.id))
      return errorIn("pullDialog", "对方已离线或授权已更改");
    const files = entries.filter((_, i) => checked.has(i));
    errorIn("pullDialog", "");
    busy = true;
    const controls = dialog.querySelectorAll("button,input");
    controls.forEach((el) => el.disabled = true);
    summary();
    try {
      await api("download", { id: peer.id, target: target(), files, folder: chosenFolder });
      setFilter("all");
      dialog.close();
      toast("已开始下载，可在传输记录中查看进度");
    } catch (e) {
      errorIn("pullDialog", e.message);
    } finally {
      busy = false;
      controls.forEach((el) => el.disabled = false);
      summary();
      update();
    }
  };
})();
