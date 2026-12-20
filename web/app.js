"use strict";
const $ = id => document.getElementById(id);
const fragment = location.hash.slice(1);
history.replaceState(null, "", "/");
function statusText(text, online, live = false) {
  const el = $("status");
  el.textContent = text;
  el.classList.toggle("online", online && !live);
  el.classList.toggle("streamingStatus", online && live);
}

app();

function app() {
  const draft = $("draft");
  const trigger = $("trigger");
  const dock = $("dock");
  const modeSwitch = $("modeSwitch");
  const streamPane = $("streamPane");
  const textPane = $("textPane");
  const streamTrigger = $("streamTrigger");
  const streamHalo = $("streamHalo");
  const streamLabel = $("streamLabel");
  const streamMeta = $("streamMeta");
  const meter = $("meter");
  const meterBars = Array.from(meter.children);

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

  const newId = () => Array.from(crypto.getRandomValues(new Uint8Array(32)), x => x.toString(16).padStart(2, "0")).join("");
  let code = /^[a-f0-9]{64}$/.test(fragment) ? fragment : "";
  let sessionId = code ? newId() : storage.sessionId;
  let mode = storage.inputMode === "text" ? "text" : "stream";

  let ws, last = 0, online = false, composing = false, paused = false;
  let pending, review, current = {}, notice = "", lastAck = 0;
  let supported = false, revision = 0;
  let audioInfo = { supported: false, active: false, device: "", deviceId: "", virtual: false, hint: "" };

  // Warm microphone session: authorize once per page visit, then toggle
  // track.enabled & gate WebSocket PCM frames so repeated taps never
  // re-trigger browser permission prompts or hardware cold-start lag.
  let streaming = false, acquiringMic = false, streamStartedAt = 0;
  let mediaStream = null, audioCtx = null, sourceNode = null, workletNode = null, legacyNode = null, muteGain = null;
  let levelSmooth = 0;

  const sheet = $("sheet");
  const textReady = () => mode === "text" && editing && online && supported && !paused && current.ID &&
    !pending && !composing && !document.hidden && ws?.readyState === WebSocket.OPEN;
  const streamReady = () => mode === "stream" && online && supported && !paused &&
    audioInfo.supported && audioInfo.virtual && ws?.readyState === WebSocket.OPEN;
  const hasLiveMic = () => Boolean(
    mediaStream && audioCtx && audioCtx.state !== "closed" &&
    mediaStream.getAudioTracks().some(t => t.readyState === "live")
  );

  function setMicTracksEnabled(enabled) {
    if (!mediaStream) return;
    for (const track of mediaStream.getAudioTracks()) {
      track.enabled = enabled;
    }
  }

  function formatDuration(ms) {
    const sec = Math.max(0, Math.floor(ms / 1000));
    const m = String(Math.floor(sec / 60)).padStart(2, "0");
    const s = String(sec % 60).padStart(2, "0");
    return `${m}:${s}`;
  }

  function updateMeter(rms) {
    levelSmooth = levelSmooth * 0.55 + Math.min(1, rms * 6) * 0.45;
    const weights = [0.45, 0.72, 0.92, 1.0, 0.92, 0.72, 0.45];
    meterBars.forEach((bar, i) => {
      const h = streaming ? Math.round(6 + levelSmooth * 20 * weights[i]) : 6;
      bar.style.height = `${h}px`;
    });
    if (streaming) {
      const scale = 0.95 + levelSmooth * 0.36;
      streamHalo.style.transform = `scale(${scale.toFixed(3)})`;
    } else {
      streamHalo.style.transform = "";
    }
  }

  function setMode(next) {
    if (next !== "stream" && next !== "text") return;
    if (mode === next) return;
    if (next === "text") {
      stopStream(true);
      releaseMic();
    } else {
      collapse();
    }
    mode = next;
    storage.inputMode = next;
    notice = "";
    render();
  }

  $("tabStream").onclick = () => setMode("stream");
  $("tabText").onclick = () => setMode("text");

  function sendPCMFrame(buffer, rms) {
    if (!streaming || ws?.readyState !== WebSocket.OPEN) return;
    updateMeter(rms);
    // Drop frames if network send buffer backs up to keep latency minimal.
    if (ws.bufferedAmount > 65536) return;
    ws.send(buffer);
  }

  function releaseMic() {
    acquiringMic = false;
    if (workletNode) {
      try { workletNode.port.onmessage = null; workletNode.disconnect(); } catch {}
      workletNode = null;
    }
    if (legacyNode) {
      try { legacyNode.onaudioprocess = null; legacyNode.disconnect(); } catch {}
      legacyNode = null;
    }
    if (sourceNode) {
      try { sourceNode.disconnect(); } catch {}
      sourceNode = null;
    }
    if (muteGain) {
      try { muteGain.disconnect(); } catch {}
      muteGain = null;
    }
    if (mediaStream) {
      for (const track of mediaStream.getTracks()) {
        try { track.stop(); } catch {}
      }
      mediaStream = null;
    }
    if (audioCtx) {
      const ctx = audioCtx;
      audioCtx = null;
      ctx.close().catch(() => {});
    }
  }

  async function ensureMic() {
    if (hasLiveMic()) {
      if (audioCtx.state === "suspended") {
        try { await audioCtx.resume(); } catch {}
      }
      return true;
    }
    if (acquiringMic) return false;
    if (!navigator.mediaDevices?.getUserMedia) {
      notice = "当前浏览器不支持麦克风采集，请改用 HTTPS 或「文字中转」";
      render();
      return false;
    }
    releaseMic();
    acquiringMic = true;
    notice = "请在浏览器弹窗中允许麦克风权限";
    render();
    try {
      const AudioCtx = window.AudioContext || window.webkitAudioContext;
      if (!AudioCtx) throw new Error("浏览器不支持 Web Audio API");
      try {
        audioCtx = new AudioCtx({ sampleRate: 48000, latencyHint: "interactive" });
      } catch {
        audioCtx = new AudioCtx();
      }
      if (audioCtx.state === "suspended") {
        await audioCtx.resume();
      }
      mediaStream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: { ideal: 1 },
          sampleRate: { ideal: audioCtx.sampleRate || 48000 },
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
        video: false,
      });
      if (audioCtx.state === "suspended") {
        await audioCtx.resume();
      }
      setMicTracksEnabled(false);

      for (const track of mediaStream.getAudioTracks()) {
        track.onended = () => {
          if (streaming) stopStream(true);
          releaseMic();
          render();
        };
      }

      const sr = audioCtx.sampleRate || 48000;
      sourceNode = audioCtx.createMediaStreamSource(mediaStream);
      muteGain = audioCtx.createGain();
      muteGain.gain.value = 0;

      let workletOK = false;
      if (audioCtx.audioWorklet) {
        try {
          await audioCtx.audioWorklet.addModule("/audio-worklet.js");
          if (!audioCtx || !mediaStream) return false;
          workletNode = new AudioWorkletNode(audioCtx, "pcm-stream-processor", {
            numberOfInputs: 1,
            numberOfOutputs: 1,
            channelCount: 1,
            processorOptions: { sampleRate: sr },
          });
          workletNode.port.onmessage = event => {
            sendPCMFrame(event.data.pcm, event.data.rms);
          };
          sourceNode.connect(workletNode);
          workletNode.connect(muteGain);
          muteGain.connect(audioCtx.destination);
          workletOK = true;
        } catch (err) {
          console.warn("AudioWorklet fallback", err);
        }
      }
      if (!workletOK) {
        legacyNode = audioCtx.createScriptProcessor(1024, 1, 1);
        legacyNode.onaudioprocess = event => {
          if (!streaming) return;
          const input = event.inputBuffer.getChannelData(0);
          const pcm = new Int16Array(input.length);
          let energy = 0;
          for (let i = 0; i < input.length; i++) {
            let s = input[i];
            if (s > 1) s = 1;
            else if (s < -1) s = -1;
            energy += s * s;
            pcm[i] = s < 0 ? Math.round(s * 32768) : Math.round(s * 32767);
          }
          sendPCMFrame(pcm.buffer, Math.sqrt(energy / input.length));
        };
        sourceNode.connect(legacyNode);
        legacyNode.connect(muteGain);
        muteGain.connect(audioCtx.destination);
      }
      acquiringMic = false;
      notice = "";
      render();
      return true;
    } catch (err) {
      releaseMic();
      if (err?.name === "NotAllowedError" || err?.name === "PermissionDeniedError") {
        notice = "麦克风权限被拒绝，请在浏览器地址栏允许访问麦克风";
      } else if (err?.name === "NotFoundError") {
        notice = "未检测到手机麦克风设备";
      } else {
        notice = `无法开启麦克风：${err?.message || err}`;
      }
      render();
      return false;
    }
  }

  function beginStreamingNow() {
    if (streaming || !streamReady() || !hasLiveMic()) return;
    if (audioCtx.state === "suspended") {
      audioCtx.resume().catch(() => {});
    }
    const sr = audioCtx.sampleRate || 48000;
    setMicTracksEnabled(true);
    ws.send(JSON.stringify({ type: "audio_start", sessionId, sampleRate: sr, channels: 1 }));
    streaming = true;
    streamStartedAt = Date.now();
    notice = "";
    render();
  }

  async function startStream() {
    if (streaming || acquiringMic || !streamReady()) return;
    if (hasLiveMic()) {
      beginStreamingNow();
      return;
    }
    const ok = await ensureMic();
    if (ok && streamReady() && mode === "stream") {
      beginStreamingNow();
    }
  }

  function stopStream(notifyServer = true) {
    const wasActive = streaming;
    streaming = false;
    setMicTracksEnabled(false);
    levelSmooth = 0;
    updateMeter(0);
    if (wasActive && notifyServer && online && ws?.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: "audio_stop", sessionId }));
    }
    render();
  }

  streamTrigger.onclick = () => {
    if (streamTrigger.disabled) return;
    if (streaming) stopStream(true);
    else startStream();
  };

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
    if (editing) draft.focus({ preventScroll: true });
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
    document.body.classList.toggle("isStreaming", streaming);
    if (online) {
      if (paused) statusText("电脑已暂停输入", false);
      else if (streaming) statusText(`语音串流中 · ${formatDuration(Date.now() - streamStartedAt)}`, true, true);
      else statusText(current.Name || "已连接", true);
    }

    modeSwitch.hidden = editing || !$("pairForm").hidden;
    $("tabStream").setAttribute("aria-selected", String(mode === "stream"));
    $("tabText").setAttribute("aria-selected", String(mode === "text"));

    streamPane.hidden = mode !== "stream" || !$("pairForm").hidden;
    textPane.hidden = mode !== "text" || !$("pairForm").hidden;

    const micAuthorized = hasLiveMic();
    streamTrigger.disabled = (!streamReady() && !streaming) || acquiringMic;
    streamTrigger.classList.toggle("live", streaming);
    streamTrigger.setAttribute("aria-pressed", String(streaming));
    meter.classList.toggle("live", streaming);

    if (streaming) {
      streamLabel.textContent = "轻触停止";
      streamMeta.textContent = `正在直传 · ${formatDuration(Date.now() - streamStartedAt)}`;
    } else if (acquiringMic) {
      streamLabel.textContent = "等待麦克风授权…";
      streamMeta.textContent = "授权一次即可持续使用";
    } else if (!audioInfo.supported && online) {
      streamLabel.textContent = "暂不支持语音直传";
      streamMeta.textContent = "请切换至「文字中转」";
    } else if (online && !audioInfo.virtual) {
      streamLabel.textContent = "未检测到虚拟麦克风";
      streamMeta.textContent = (audioInfo.hint || "请安装虚拟声卡或改用文字中转").replace(/^未检测到虚拟麦克风[，,\s]*/, "");
    } else {
      streamLabel.textContent = "轻触开始说话";
      streamMeta.textContent = micAuthorized ? "麦克风已就绪" : "直通电脑虚拟麦克风";
    }

    // Text relay mode UI
    $("resume").hidden = !draft.value;
    $("prompt").textContent = draft.value ? "轻触继续编辑" : "轻触打开键盘";
    $("actions").hidden = mode !== "text" || !editing || !$("pairForm").hidden;
    $("commit").disabled = !textReady() || !draft.value;
    $("enter").disabled = !textReady();
    $("commit").textContent = pending?.type === "commit" ? "发送中…" : "确认发送";

    if (mode === "stream") {
      $("note").textContent = online && !supported ? "请更新电脑客户端" : notice;
    } else {
      $("note").textContent = pending ? "等待电脑确认…" :
        online && !supported ? "请更新电脑客户端" :
        online && !paused && !current.ID ? "请先点进电脑输入框" :
        notice || (editing && online && !paused ? "草稿仅在手机上 · 发送文字不按回车" : "");
    }
  }

  function send(action) {
    if (!textReady() || current.ID !== action.target || action.revision !== revision) return;
    const payload = action.type === "key" ? { key: "Enter" } : { text: draft.value };
    pending = { ...action, sequence: ++last };
    ws.send(JSON.stringify({
      type: action.type, target: action.target, sessionId,
      sequence: last, confirm: true, ...payload,
    }));
    render();
  }
  function request(type) {
    const enter = type === "key";
    if (!textReady() || review || (!enter && !draft.value)) return;
    const action = { type, target: current.ID, revision };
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
    if (document.hidden) {
      if (review) dismiss();
      if (streaming) {
        stopStream(true);
        notice = "页面切到后台，已停止串流";
      }
    }
    render();
  });
  window.addEventListener("pagehide", () => {
    stopStream(true);
    releaseMic();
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
      ws.send(JSON.stringify({ type: "pair", code, sessionId }));
    };
    ws.onmessage = event => {
      if (typeof event.data !== "string") return;
      const a = JSON.parse(event.data);
      lastAck = Date.now();
      const nextAudio = a.audio || audioInfo;
      const audioChanged = nextAudio.supported !== audioInfo.supported ||
        nextAudio.virtual !== audioInfo.virtual ||
        nextAudio.active !== audioInfo.active ||
        nextAudio.device !== audioInfo.device;
      const changed = !online || paused !== a.paused || current.ID !== a.current.ID || audioChanged;
      supported = !!a.phoneConfirm;
      paused = a.paused;
      current = a.current;
      audioInfo = nextAudio;
      if (paused && streaming) {
        stopStream(false);
        notice = "电脑已暂停输入，语音串流已停止";
      }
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
        if (!audioInfo.supported && mode === "stream") {
          mode = "text";
        }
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
      } else if (a.error) {
        notice = a.error;
        if (streaming) stopStream(false);
      }
      if (changed || a.sequence || a.error) render();
    };
    ws.onclose = event => {
      online = false;
      if (streaming) stopStream(false);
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
      ws.send(JSON.stringify({ type: "heartbeat", sessionId }));
    }
    if (streaming) render();
  }, 100);
  render();
  connect();
}
