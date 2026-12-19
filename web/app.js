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
  let hint = "", live = false, blocked = false, synced = "";
  let automatic = false, timed = false;
  let streaming = false, editable = false, lastSent = null;
  let starting = 0;
  const shortcut = () => current?.shortcut || "Ctrl + Alt + V";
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
    // Stay inside the trusted click handler for iOS keyboard activation.
    if (editing) draft.focus({preventScroll:true});
    syncDraft(editing && !draft.value);
    render();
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
    $("note").textContent = blocked ? "已停止同步，请核对电脑并清空手机草稿" : notice || (online && !desktop ? "请更新电脑客户端" :
      online && !paused && editing ? hint || (automatic && !draft.value ? "请先点进电脑输入框" : `自动输入未开启 · 按 ${shortcut()} 手动插入`) : "");
  }
  function transmit(type, extra = {}) {
    if (!online || ws.readyState !== WebSocket.OPEN) return;
    const sequence = type === "heartbeat" ? 0 : ++last;
    const packet = {type, sessionId, sequence, ...extra};
    if (type === "approve") pending = packet;
    ws.send(JSON.stringify(packet));
    if (type !== "heartbeat") render();
  }
  function syncDraft(start = false) {
    clearTimeout(timer);
    if (!online || !desktop || paused) {
      lastSent = null;
      revision = "";
      return;
    }
    if (!editing || document.hidden || blocked) {
      composing = false;
      if (revision) transmit("cancel");
      revision = "";
      lastSent = null;
      if (live && !blocked && synced === draft.value) draft.value = "";
      live = false;
      editable = false;
      hint = "";
      render();
      return;
    }
    if (start && automatic && !draft.value && !pending) {
      editable = false;
      starting = last + 1;
      revision = newId();
      lastSent = "";
      transmit("update", {text:"", draftId:revision, inline:true, auto:true, stream:streaming, target:current.ID});
      return;
    }
    // A composition can be rewritten before it commits. Only a verified
    // editable range may receive these provisional characters.
    if (composing && !editable) return;
    if (lastSent === draft.value) return;
    revision = newId();
    lastSent = draft.value;
    transmit("update", {text:lastSent, draftId:revision, inline:true});
  }
  draft.oninput = event => {
    if (event?.isComposing) composing = true;
    if (blocked && !draft.value) {
      blocked = false;
      transmit("cancel");
      hint = "";
    }
    notice = "";
    syncDraft();
    render();
  };
  draft.oncompositionstart = () => { composing = true; clearTimeout(timer); };
  draft.oncompositionend = () => {
    composing = false;
    // Some keyboards deliver the final input event after compositionend.
    timer = setTimeout(() => draft.oninput(), 0);
  };
  document.addEventListener("visibilitychange", () => syncDraft());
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
      const changed = resync || current.ID !== a.current.ID || hint !== a.hint || live !== !!a.inline;
      desktop = !!a.desktop;
      automatic = !!a.automatic;
      streaming = !!a.streaming;
      if (a.sequence === starting) starting = 0;
      editable = !starting && !!a.editable;
      timed = !!a.timed;
      hint = a.hint || "";
      live = !!a.inline;
      if (a.blocked && draft.value) blocked = true;
      if (a.blocked && !draft.value && revision && !blocked) {
        revision = "";
        transmit("cancel");
        syncDraft();
      }
      if (live && a.synced === revision) synced = lastSent;
      if (a.paused && synced && synced === draft.value) draft.value = "";
      if (!live) synced = "";
      paused = a.paused;
      current = a.current;
      current.shortcut = a.shortcut;
      last = Math.max(last, a.last);
      if (!online) {
        online = true;
        code = "";
        storage.sessionId = sessionId;
        $("pairForm").hidden = true;
      }
      if (resync) syncDraft();
      if (editable && composing && lastSent !== draft.value) syncDraft();
      if (pending && pending.sequence === a.sequence) {
        if (!a.error && !live && pending.draftId === revision && !composing) {
          draft.value = "";
          revision = "";
          lastSent = null;
          syncDraft();
        }
        if (!a.error && !live && draft.value && pending.draftId !== revision) {
          blocked = true;
          syncDraft();
        }
        notice = a.error || (blocked || live ? "" : "已插入 · 未发送回车");
        pending = null;
      } else if (a.error) notice = a.error;
      if (a.requestId && a.draftId === revision && !pending && !paused &&
          !composing && editing && !document.hidden && !blocked) {
        transmit("approve", {requestId:a.requestId, draftId:revision, inline:true});
      }
      if (changed || a.sequence || a.error) render();
    };
    ws.onclose = event => {
      starting = 0;
      editable = false;
      online = false;
      if ((live || pending) && draft.value) {
        blocked = true;
        notice = "连接中断，请核对电脑内容并清空草稿";
      }
      live = false;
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
    else if (online && Date.now() - lastPing >= (revision ? 100 : document.hidden ? 800 : 250)) {
      lastPing = Date.now();
      transmit("heartbeat", {draftId:timed && editing && !document.hidden && !blocked && !composing && !pending ? revision : ""});
    }
  }, 100);
  render();
  connect();
}
