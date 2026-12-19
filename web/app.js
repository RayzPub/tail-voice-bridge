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
  const sheet = $("sheet");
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
  let pending, current = {}, notice = "", lastAck = 0;
  let draftTarget = "";
  let review = null;
  function setEditing(value) {
    if (editing === value) return;
    editing = value;
    keyboardShown = false;
    if (editing) {
      closedHeight = viewport?.height || innerHeight;
      if (notice.startsWith("已发送")) notice = "";
    } else {
      draft.blur();
    }
    draft.toggleAttribute("inert", !editing);
    $("collapse").toggleAttribute("inert", !editing);
    trigger.toggleAttribute("inert", editing);
    trigger.setAttribute("aria-expanded", String(editing));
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
    if (review && (paused || !online || current.ID !== review.target)) {
      cancelReview();
      notice = "连接或目标窗口发生变化，已取消发送";
    }
    if (online) statusText(paused ? "电脑已暂停输入" : current.Name || "已连接", !paused);
    $("resume").hidden = !draft.value;
    $("prompt").textContent = draft.value ? "轻触继续编辑" : "轻触打开键盘";
    $("actions").hidden = !online;
    $("commit").hidden = !draft.value || !editing;
    $("enter").disabled = $("commit").disabled = paused || !online || !current.ID || !!pending || !!review;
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
      const changed = !online || current.ID !== a.current.ID || paused !== a.paused;
      paused = a.paused;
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
  setInterval(() => {
    if (ws?.readyState === WebSocket.OPEN && Date.now() - lastAck > 6000) ws.close();
    else if (online) transmit("heartbeat");
  }, 800);
  render();
  connect();
}
