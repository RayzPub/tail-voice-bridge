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
          if (!draft.value && !composing && !sheet.open) collapse();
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
  let pending, review, current = {}, notice = "", lastAck = 0;
  let supported = false, revision = 0;
  const sheet = $("sheet");
  const ready = () => editing && online && supported && !paused && current.ID &&
    !pending && !composing && !document.hidden && ws.readyState === WebSocket.OPEN;
  function setEditing(value) {
    if (editing === value) return;
    editing = value;
    keyboardShown = false;
    if (editing) {
      closedHeight = viewport?.height || innerHeight;
    } else {
      draft.blur();
    }
    draft.toggleAttribute("inert", !editing);
    $("collapse").toggleAttribute("inert", !editing);
    trigger.toggleAttribute("inert", editing);
    trigger.setAttribute("aria-expanded", String(editing));
    // Stay inside the trusted click handler for iOS keyboard activation.
    if (editing) draft.focus({preventScroll:true});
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
    $("actions").hidden = !editing || !$("pairForm").hidden;
    $("commit").disabled = !ready() || !draft.value;
    $("enter").disabled = !ready();
    $("commit").textContent = pending?.type === "commit" ? "发送中…" : "确认发送";
    $("note").textContent = pending ? "等待电脑确认…" :
      online && !supported ? "请更新电脑客户端" :
      online && !paused && !current.ID ? "请先点进电脑输入框" :
      notice || (editing && online && !paused ? "草稿仅在手机上 · 发送文字不按回车" : "");
  }
  function send(action) {
    if (!ready() || current.ID !== action.target || action.revision !== revision) return;
    const payload = action.type === "key" ? {key:"Enter"} : {text:draft.value};
    pending = {...action, sequence:++last};
    ws.send(JSON.stringify({type:action.type, target:action.target, sessionId,
      sequence:last, confirm:true, ...payload}));
    render();
  }
  function request(type) {
    const enter = type === "key";
    if (!ready() || review || (!enter && !draft.value)) return;
    const action = {type, target:current.ID, revision};
    if (!enter && !/[\n\t]/.test(draft.value)) return send(action);
    review = action;
    $("destination").textContent = current.Name || "电脑当前窗口";
    $("sheetTitle").textContent = enter ? "在电脑上按 Enter？" : "发送含换行或制表符的文字？";
    $("excerpt").hidden = enter;
    $("excerpt").textContent = enter ? "" : draft.value;
    $("risk").textContent = enter ? "仅按一次回车，可能发送消息或执行命令。手机草稿不会发送。" :
      "换行可能直接执行终端命令，制表符可能切换焦点。请核对内容和电脑光标。";
    $("confirm").textContent = enter ? "确认回车" : "确认发送";
    sheet.showModal();
  }
  function dismiss() {
    review = null;
    sheet.close();
    $("excerpt").textContent = "";
  }
  $("actions").onpointerdown = event => event.preventDefault();
  $("commit").onclick = () => request("commit");
  $("enter").onclick = () => request("key");
  $("dismiss").onclick = sheet.oncancel = dismiss;
  $("confirm").onclick = () => {
    const action = review;
    dismiss();
    if (action) send(action);
  };
  draft.oninput = event => {
    revision++;
    if (event.isComposing) composing = true;
    if (review) dismiss();
    notice = "";
    render();
  };
  draft.oncompositionstart = () => { composing = true; render(); };
  draft.oncompositionend = () => { composing = false; render(); };
  document.addEventListener("visibilitychange", () => {
    if (document.hidden && review) dismiss();
    render();
  });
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
      const changed = !online || paused !== a.paused || current.ID !== a.current.ID;
      supported = !!a.phoneConfirm;
      paused = a.paused;
      current = a.current;
      if (review && (paused || current.ID !== review.target)) {
        dismiss();
        notice = "目标已变化，请重新确认";
      }
      last = Math.max(last, a.last);
      if (!online) {
        online = true;
        code = "";
        storage.sessionId = sessionId;
        $("pairForm").hidden = true;
      }
      if (pending && pending.sequence === a.sequence) {
        notice = a.error || "已发送 Enter";
        if (!a.error && pending.type === "commit") {
          if (pending.revision === revision && !composing) {
            draft.value = "";
            notice = "文字已发送 · 未按回车";
          } else notice = "上一版已发送，请核对当前草稿";
        }
        pending = null;
      } else if (a.error) notice = a.error;
      if (changed || a.sequence || a.error) render();
    };
    ws.onclose = event => {
      online = false;
      if (review) dismiss();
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
    else if (online && ws.readyState === WebSocket.OPEN && Date.now() - lastPing >= (document.hidden ? 800 : 250)) {
      lastPing = Date.now();
      ws.send(JSON.stringify({type:"heartbeat", sessionId}));
    }
  }, 100);
  render();
  connect();
}
