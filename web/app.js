"use strict";
const $ = id => document.getElementById(id);
const fragment = location.hash.slice(1);
history.replaceState(null, "", "/");
function statusText(text, online) {
  $("status").textContent = text;
  $("status").classList.toggle("online", online);
}

if ($("host")) dashboard();
else keyboard();

function dashboard() {
  if (fragment) sessionStorage.admin = fragment;
  let busy = false, paired = false, refresh = true, revoke = false;
  $("host").onchange = () => { refresh = true; poll(); };
  $("reset").onclick = () => {
    if (paired && !confirm("撤销当前手机的输入权限并生成新二维码？")) return;
    revoke = true;
    poll();
  };
  async function poll() {
    if (busy) return;
    busy = true;
    const host = $("host").value;
    const reset = revoke;
    const query = new URLSearchParams();
    if (refresh || reset) query.set("qr", host);
    if (reset) query.set("reset", "1");
    refresh = revoke = false;
    try {
      const res = await fetch("/manage?" + query, {
        method:"POST", headers:{Authorization:"Bearer " + sessionStorage.admin}
      });
      if (!res.ok) throw Error();
      const data = await res.json();
      paired = data.paired;
      if (!$("host").length) {
        for (const ip of data.hosts) $("host").add(new Option(`${ip}:${data.port}`, ip));
      }
      $("host").disabled = paired;
      $("finger").closest("details").hidden = !!data.serve;
      $("finger").textContent = data.fingerprint || "";
      $("pairPin").hidden = !data.serve || paired;
      $("pairPin").textContent = data.pin ? `配对码 ${data.pin}` : "请刷新二维码";
      statusText(data.online ? "手机已连接" : paired ? "手机离线" : "等待配对", data.online);
      $("headline").textContent = paired ? "手机语音键盘" : "连接你的手机";
      $("step").textContent = paired ? "已配对 1 台手机" : "扫码配对";
      $("guide").textContent = paired ? "点进电脑上的输入框。轻触手机页面打开键盘，用输入法的麦克风说话，再点「输入到电脑」。" :
        data.serve ? "手机连接 Tailscale 后扫码。也可先安装到桌面，再打开应用输入配对码。" :
        "连接同一 Wi-Fi 或 Tailscale，用系统相机扫码。若浏览器提示证书不受信任，请先核对下方指纹。";
      $("reset").textContent = paired ? "撤销授权并重新配对" : "刷新二维码";
      if (data.qr) $("qr").src = "data:image/png;base64," + data.qr;
      $("qr").hidden = paired || data.expires <= 0;
      $("placeholder").hidden = !$("qr").hidden;
      $("placeholder").textContent = paired ? (data.online ? "✓  已安全连接" : "等待手机重连") : "二维码已过期";
      $("timer").textContent = $("qr").hidden ? "" : `有效期 ${Math.floor(data.expires/60)}:${String(data.expires%60).padStart(2,"0")}`;
    } catch {
      statusText("服务不可用，请检查控制台", false);
      $("qr").hidden = true;
      refresh = true;
    } finally { busy = false; }
  }
  poll();
  setInterval(poll, 500);
}

function keyboard() {
  const draft = $("draft");
  const main = document.querySelector("main");
  const sheet = $("sheet");
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(error => console.warn("PWA", error));
  }
  const tailnet = location.hostname.endsWith(".ts.net");
  const storage = tailnet ? localStorage : sessionStorage;
  // 部分手机浏览器弹出软键盘时只缩小可视区域。
  const viewport = window.visualViewport;
  let closedHeight = 0, keyboardShown = false, frame = 0;
  if (viewport) {
    const resize = () => {
      frame = 0;
      if (viewport.scale !== 1) return;
      const height = Math.round(viewport.height);
      if (main.style.height !== `${height}px`) main.style.height = `${height}px`;
      if (draft.hidden) return;
      if (closedHeight - height > 130) keyboardShown = true;
      if (keyboardShown && height >= closedHeight - 60) {
        keyboardShown = false;
        if (!draft.value && !composing && !sheet.open) collapse();
      }
    };
    viewport.addEventListener("resize", () => {
      if (!frame) frame = requestAnimationFrame(resize);
    });
    resize();
  }
  const newId = () => Array.from(crypto.getRandomValues(new Uint8Array(32)), x => x.toString(16).padStart(2,"0")).join("");
  let code = /^[a-f0-9]{64}$/.test(fragment) ? fragment : "";
  let sessionId = code ? newId() : storage.sessionId;
  let ws, last = 0, online = false, composing = false;
  let pending, current = {}, notice = "", lastAck = 0;
  let draftTarget = "";
  let review = null;
  function collapse() {
    if (draft.hidden) return;
    if (keyboardShown && closedHeight) main.style.height = `${closedHeight}px`;
    draft.blur();
    keyboardShown = false;
    draft.hidden = true;
    $("collapse").hidden = true;
    $("trigger").hidden = false;
    $("trigger").setAttribute("aria-expanded","false");
    render();
  }
  $("trigger").onclick = () => {
    closedHeight = viewport?.height || innerHeight;
    $("trigger").hidden = true;
    $("trigger").setAttribute("aria-expanded","true");
    $("collapse").hidden = false;
    draft.hidden = false;
    draft.focus({preventScroll:true});
    render();
  };
  $("collapse").onclick = collapse;
  draft.onkeydown = event => {
    if (event.key === "Escape" && !event.isComposing) collapse();
  };
  document.querySelector(".topline").onclick = event => {
    if (!draft.hidden && !event.target.closest("button")) collapse();
  };
  $("pairForm").onsubmit = event => {
    event.preventDefault();
    if (!$("pin").checkValidity() || $("pairForm").hidden) return;
    code = $("pin").value;
    $("pin").value = "";
    $("pairForm").hidden = true;
    sessionId = newId();
    notice = "";
    statusText("正在配对", false);
    connect();
  };
  function render() {
    if (review && (!online || current.ID !== review.target)) {
      cancelReview();
      notice = "连接或目标窗口发生变化，已取消发送";
    }
    if (online) statusText(current.Name || "已连接", true);
    $("resume").hidden = !draft.value;
    $("prompt").textContent = draft.value ? "轻触继续编辑" : "轻触打开键盘";
    $("actions").hidden = !online;
    $("commit").hidden = !draft.value || draft.hidden;
    $("enter").disabled = $("commit").disabled = !online || !current.ID || !!pending || !!review;
    $("commit").textContent = pending?.type === "commit" ? "正在输入…" : "输入到电脑";
    $("note").textContent = notice || (online && !current.ID ? "请点进电脑上的输入框" : "");
  }
  function transmit(type, extra = {}) {
    if (!online || ws.readyState !== WebSocket.OPEN) return;
    const sequence = type === "heartbeat" ? 0 : ++last;
    const packet = {type, sessionId, sequence, ...extra};
    if (type === "commit" || type === "key") pending = packet;
    ws.send(JSON.stringify(packet));
    if (type !== "heartbeat") render();
  }
  draft.onfocus = () => {
    if (notice.startsWith("已发送")) notice = "";
    render();
  };
  draft.oninput = () => {
    draftTarget = draft.value ? draftTarget || current.ID : "";
    if (online) notice = "";
    render();
  };
  draft.oncompositionstart = () => { composing = true; render(); };
  draft.oncompositionend = () => { composing = false; draft.oninput(); };
  function cancelReview() {
    review = null;
    sheet.close();
    $("excerpt").textContent = "";
  }
  function showReview(action, warning) {
    if (review || pending || !online || !current.ID) return;
    const isKey = action.type === "key";
    review = {...action, target:current.ID};
    $("destination").textContent = current.Name;
    $("sheetTitle").textContent = isKey ? "发送回车键？" : "确认输入这段文字？";
    $("accept").textContent = isKey ? "发送 Enter ↵" : "确认输入";
    $("risk").textContent = warning;
    $("excerpt").hidden = isKey;
    $("excerpt").textContent = action.text || "";
    draft.blur();
    sheet.showModal();
    $("excerpt").scrollTop = 0;
    render();
  }
  $("dismiss").onclick = () => { cancelReview(); render(); };
  sheet.oncancel = event => { event.preventDefault(); $("dismiss").click(); };
  sheet.onclick = event => {
    if (event.target === sheet) $("dismiss").click();
  };
  $("accept").onclick = () => {
    if (!review) return;
    const {type, ...packet} = review;
    cancelReview();
    if (!online || ws.readyState !== WebSocket.OPEN || packet.target !== current.ID ||
        (type === "commit" && packet.text !== draft.value)) {
      notice = "连接、窗口或草稿已变化，请重新确认";
      render();
      return;
    }
    transmit(type, {...packet, confirm:true});
  };
  $("enter").onclick = () => {
    showReview({type:"key", key:"Enter"},
      "回车可能执行电脑上的命令。" + (draft.value ? "手机草稿会保留，不会一起发送。" : ""));
  };
  $("commit").onclick = () => {
    if (composing) draft.blur();
    const text = draft.value;
    if (pending || !text) return;
    if (composing) {
      notice = "请先在手机输入法确认文字，再点输入";
      render();
      return;
    }
    const warnings = [];
    if (draftTarget !== current.ID) warnings.push("编辑期间目标窗口发生变化，请核对光标位置。");
    if (/[\n\t]/.test(text)) warnings.push("换行或制表符可能在终端执行命令。");
    if (warnings.length) return showReview({type:"commit", text, pressEnter:false}, warnings.join("\n"));
    transmit("commit", {text, target:current.ID, pressEnter:false, confirm:true});
  };
  function connect() {
    if (!sessionId) {
      statusText("未配对", false);
      $("pairForm").hidden = !tailnet;
      notice = tailnet ? "" : "请扫描电脑管理页的二维码";
      render();
      return;
    }
    ws = new WebSocket(`wss://${location.host}/ws`);
    ws.onopen = () => {
      lastAck = Date.now();
      ws.send(JSON.stringify({type:"pair", code, sessionId}));
    };
    ws.onmessage = event => {
      const a = JSON.parse(event.data);
      lastAck = Date.now();
      const changed = !online || current.ID !== a.current.ID;
      current = a.current;
      last = Math.max(last, a.last);
      if (!online) {
        online = true;
        code = "";
        storage.sessionId = sessionId;
        $("pairForm").hidden = true;
      }
      if (pending && pending.sequence === a.sequence) {
        if (!a.error && pending.type === "commit" && draft.value === pending.text) {
          draft.value = "";
          draftTarget = "";
          collapse();
        }
        notice = a.error || (pending.type === "key" ? "已发送 Enter" : "已发送");
        pending = null;
      } else if (a.error) notice = a.error;
      if (changed || a.sequence || a.error) render();
    };
    ws.onclose = event => {
      online = false;
      if (pending) notice = "提交结果未知，请先核对电脑内容";
      pending = null;
      if (event.code === 4004) {
        statusText("已暂停", false);
        notice = "另一页面已接管连接";
      } else if (event.code === 4003) {
        if (storage.sessionId === sessionId) storage.removeItem("sessionId");
        $("pairForm").hidden = !tailnet;
        statusText("配对失效", false);
        notice = tailnet ? "请在电脑管理页刷新配对码" : "请在电脑刷新二维码后重新扫码";
      } else {
        statusText("重连中", false);
        setTimeout(connect, 1600);
      }
      render();
    };
  }
  setInterval(() => {
    if (ws?.readyState === WebSocket.OPEN && Date.now() - lastAck > 6000) ws.close();
    else if (online) transmit("heartbeat");
  }, 800);
  render();
  connect();
}
