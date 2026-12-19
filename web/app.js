"use strict";
const $ = id => document.getElementById(id);
const fragment = location.hash.slice(1);
history.replaceState(null, "", "/");
function statusText(text, online) {
  $("status").textContent = text;
  $("status").classList.toggle("online", online);
}

keyboard();

function keyboard() {
  const draft = $("draft");
  const trigger = $("trigger");
  const dock = $("dock");
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(error => console.warn("PWA", error));
  }
  const tailnet = location.hostname.endsWith(".ts.net");
  const storage = localStorage;
  // Keep the layout viewport and microphone fixed. Only the dock follows
  // intermediate keyboard frames; reflow the text once the viewport settles.
  const viewport = window.visualViewport;
  let editing = false, keyboardShown = false, frame = 0, settle = 0;
  let closedHeight = 0, inset = 0;
  if (viewport) {
    const resize = () => {
      frame = 0;
      if (viewport.scale !== 1) return;
      const bottom = Math.max(0, Math.round(innerHeight - viewport.height - viewport.offsetTop));
      if (inset !== bottom) {
        if (!inset || !bottom) dock.classList.toggle("raised", bottom > 0);
        inset = bottom;
        dock.style.transform = bottom ? `translate3d(0,-${bottom}px,0)` : "";
      }
      if (editing && closedHeight - viewport.height > 130) keyboardShown = true;
      clearTimeout(settle);
      settle = setTimeout(() => {
        draft.style.height = inset ? `max(64px, calc(100% - ${inset}px))` : "";
        if (editing && keyboardShown && viewport.height >= closedHeight - 60) {
          keyboardShown = false;
          if (!draft.value && !composing) collapse();
        }
      }, 75);
    };
    const schedule = () => { if (!frame) frame = requestAnimationFrame(resize); };
    viewport.addEventListener("resize", schedule);
    viewport.addEventListener("scroll", schedule);
    window.addEventListener("resize", schedule);
    schedule();
  }
  const newId = () => Array.from(crypto.getRandomValues(new Uint8Array(32)), x => x.toString(16).padStart(2,"0")).join("");
  let code = /^[a-f0-9]{64}$/.test(fragment) ? fragment : "";
  let sessionId = code ? newId() : storage.sessionId;
  let ws, last = 0, online = false, composing = false, paused = false;
  let pending, current = {}, notice = "", lastAck = 0;
  let revision = "", timer, desktop = false;
  function setEditing(value) {
    if (editing === value) return;
    editing = value;
    keyboardShown = false;
    if (editing) {
      closedHeight = viewport?.height || innerHeight;
      notice = "";
    } else {
      draft.blur();
    }
    draft.toggleAttribute("inert", !editing);
    $("collapse").toggleAttribute("inert", !editing);
    trigger.toggleAttribute("inert", editing);
    trigger.setAttribute("aria-expanded", String(editing));
    syncDraft();
    render();
    // Stay inside the trusted click handler for iOS keyboard activation.
    if (editing) draft.focus({preventScroll:true});
  }
  function collapse() { setEditing(false); }
  trigger.onclick = () => setEditing(true);
  $("collapse").onpointerdown = event => event.preventDefault();
  $("collapse").onclick = collapse;
  draft.onkeydown = event => {
    if (event.key === "Escape" && !event.isComposing) collapse();
  };
  document.querySelector(".topline").onclick = event => {
    if (editing && !event.target.closest("button")) collapse();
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
    if (online) statusText(paused ? "电脑已暂停输入" : current.Name || "已连接", !paused);
    $("resume").hidden = !draft.value;
    $("prompt").textContent = draft.value ? "轻触继续编辑" : "轻触打开键盘";
    $("note").textContent = notice || (online && !desktop ? "请更新电脑客户端" :
      online && !paused && editing ? "草稿实时同步 · 在电脑浮窗插入" : "");
  }
  function transmit(type, extra = {}) {
    if (!online || ws.readyState !== WebSocket.OPEN) return;
    const sequence = type === "heartbeat" ? 0 : ++last;
    const packet = {type, sessionId, sequence, ...extra};
    if (type === "approve") pending = packet;
    ws.send(JSON.stringify(packet));
    if (type !== "heartbeat") render();
  }
  function syncDraft() {
    clearTimeout(timer);
    const previous = revision;
    revision = "";
    if (!online || !desktop || paused) return;
    if (!editing || document.hidden || !draft.value) {
      if (previous) transmit("cancel");
      return;
    }
    revision = newId();
    timer = setTimeout(() => transmit("update", {text:draft.value, draftId:revision}), 60);
  }
  draft.oninput = () => { notice = ""; syncDraft(); render(); };
  draft.oncompositionstart = () => { composing = true; };
  draft.oncompositionend = () => { composing = false; draft.oninput(); };
  document.addEventListener("visibilitychange", syncDraft);
  function connect() {
    if (!sessionId) {
      statusText("未配对", false);
      $("pairForm").hidden = !tailnet;
      notice = tailnet ? "" : "请扫描电脑客户端的二维码";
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
      const resync = !online || paused !== a.paused;
      const changed = resync || current.ID !== a.current.ID;
      desktop = !!a.desktop;
      paused = a.paused;
      current = a.current;
      last = Math.max(last, a.last);
      if (!online) {
        online = true;
        code = "";
        storage.sessionId = sessionId;
        $("pairForm").hidden = true;
      }
      if (resync) syncDraft();
      if (pending && pending.sequence === a.sequence) {
        if (!a.error && pending.draftId === revision && !composing) {
          draft.value = "";
          revision = "";
        }
        notice = a.error || "已插入";
        pending = null;
      } else if (a.error) notice = a.error;
      if (a.requestId && a.draftId === revision && !pending && !paused &&
          !composing && editing && !document.hidden && draft.value) {
        transmit("approve", {requestId:a.requestId, draftId:revision});
      }
      if (changed || a.sequence || a.error) render();
    };
    ws.onclose = event => {
      online = false;
      syncDraft();
      if (pending) notice = "提交结果未知，请先核对电脑内容";
      pending = null;
      if (event.code === 4004) {
        statusText("已暂停", false);
        notice = "另一页面已接管连接";
      } else if (event.code === 4003) {
        if (storage.sessionId === sessionId) storage.removeItem("sessionId");
        $("pairForm").hidden = !tailnet;
        statusText("配对失效", false);
        notice = tailnet ? "请在电脑客户端查看配对码" : "请在电脑刷新二维码后重新扫码";
      } else if (event.code === 4010) {
        statusText("授权保存失败", false);
        notice = "请检查电脑本地存储后重试";
        $("pairForm").hidden = !tailnet;
      } else {
        statusText("重连中", false);
        setTimeout(connect, 1600);
      }
      render();
    };
  }
  let lastPing = 0;
  setInterval(() => {
    if (ws?.readyState === WebSocket.OPEN && Date.now() - lastAck > 6000) ws.close();
    else if (online && Date.now() - lastPing >= (revision ? 100 : 800)) {
      lastPing = Date.now();
      transmit("heartbeat");
    }
  }, 100);
  render();
  connect();
}
