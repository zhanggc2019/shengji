"use strict";

// dismissWatch discards stale reminders when users decline or a call reconnects.
function dismissWatch() {
  online.watch = null;
  $("watch-prompt").hidden = true;
}

// receiveMeetingWatch verifies recorder state before showing a native detection event.
window.receiveMeetingWatch = function receiveMeetingWatch(event) {
  if (!online.watchEnabled || !event) return;
  if (event.phase === "cancel") return dismissWatch();
  if (event.phase === "error") return notify(event.error || "会议提醒暂时不可用");
  const id = state.recording.meeting_id;
  if (event.phase === "start" ? id : event.phase !== "end" || !id || !state.recording.system_audio) return;
  const name = event.app || "会议软件";
  online.watch = {...event, id};
  $("watch-label").textContent = event.phase === "start" ? name + " 正在使用麦克风，要录制这场会议吗？" :
    name + " 可能已结束，是否停止并保存当前录音？";
  $("watch-action").textContent = event.phase === "start" ? "准备录音" : "停止并保存";
  $("watch-prompt").hidden = false;
  desktopBridge?.postMessage("shengji:watch:attention");
};

// handleWatch opens preflight for a new meeting or stops only the recording named in the prompt.
async function handleWatch() {
  const watch = online.watch;
  if (!watch) return;
  dismissWatch();
  if (watch.phase === "start" && !state.recording.meeting_id) {
    $("system-audio").checked = true;
    describeSources();
    openMeetingDialog();
    $("meeting-title").value = (watch.app || "线上会议") + " · " + new Date().toLocaleString("zh-CN", {month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit"});
  } else if (watch.phase === "end" && state.recording.meeting_id === watch.id) {
    await api(pathFor(watch.id) + "/record/stop", "POST");
    await selectMeeting(watch.id);
  }
}

// wireCompanion requests an always-on-top desktop surface or a normal browser popup.
function wireCompanion() {
  $("watch-option").hidden = $("desktop-options").hidden = !desktopBridge;
  $("meeting-watch").onchange = async () => {
    const toggle = $("meeting-watch");
    toggle.disabled = true;
    try {
      await api("/api/settings/meeting-watch", "PATCH", {enabled:toggle.checked});
      await refreshASRStatus();
    } catch (error) { toggle.checked = Boolean(online.watchEnabled); notify(error.message); }
    finally { toggle.disabled = false; }
  };
  $("watch-action").onclick = () => run(handleWatch);
  $("watch-dismiss").onclick = dismissWatch;
  $("float-button").onclick = () => {
    if (desktopBridge) desktopBridge.postMessage("shengji:captions:open");
    else {
      const popup = window.open("/?overlay=1", "shengji-controls", "popup,width=560,height=150");
      if (popup) popup.focus();
      else notify("请允许此页面打开悬浮窗口。");
    }
  };
}

// startCompanion deliberately skips main workspace loading, model settings and call monitoring.
function startCompanion() {
  let folded = false, active = false, recording, live, feedback, timer;
  document.title = "声记 · 悬浮控制";
  const message = text => { $("float-text").textContent = text; };
  // closeWindow only closes the companion, keeping the recording alive.
  function closeWindow() {
    if (desktopBridge) desktopBridge.postMessage("shengji:captions:close");
    else window.close();
  }
  // showFeedback keeps action results visible between frequent meter updates.
  function showFeedback(text) {
    clearTimeout(timer);
    feedback = text;
    timer = setTimeout(() => {feedback = ""; renderText();}, 2400);
    renderText();
  }
  // renderText limits the overlay to a compact view of the newest draft or confirmed speech.
  function renderText() {
    const last = live?.lines?.at(-1);
    const text = last ? (last.source === "mic" ? "本地" : "系统") + "  " + last.text : "等待说话…";
    message(feedback || recording?.warning || recording?.error ||
      (recording?.state === "stopping" ? "正在保存录音…" : recording?.state === "paused" ? "已暂停录音" : !live ? "录音中 · 未开启实时字幕" :
        live.state === "ready" && last ? text : live.message || text));
  }
  // action uses the current server-side recording ID instead of a library selection.
  async function action(mark) {
    if (!recording?.meeting_id) return;
    const path = pathFor(recording.meeting_id);
    try {
      if (mark) {
        const saved = await api(path + "/marks", "POST", {});
        showFeedback("已标记 " + formatClock(saved.seconds));
        $("float-mark").textContent = "已标记";
        setTimeout(() => {$("float-mark").textContent = "标重点";}, 1200);
      } else {
        await api(path + "/record/" + (recording.state === "paused" ? "resume" : "pause"), "POST");
      }
    } catch (error) { showFeedback(error.message); }
  }
  // listen reconnects independently and receives a current caption snapshot immediately.
  function listen() {
    const ws = new WebSocket((location.protocol === "https:" ? "wss:" : "ws:") + "//" + location.host + "/ws");
    ws.onmessage = event => {
      const update = JSON.parse(event.data);
      const previous = recording;
      recording = update.recording;
      if (!recording.meeting_id) {
        $("float-mark").disabled = $("float-pause").disabled = true;
        message("当前无录音");
        if (active) closeWindow();
        return;
      }
      active = true;
      if (update.live || previous?.meeting_id !== recording.meeting_id) live = update.live;
      $("float-clock").textContent = formatClock(recording.seconds);
      $("float-mic").hidden = Boolean(recording.system_only);
      $("float-system").hidden = !recording.system_audio;
      $("float-mic").value = recording.mic_peak || 0;
      $("float-system").value = recording.system_peak || 0;
      $("float-pause").textContent = recording.state === "paused" ? "继续" : "暂停";
      $("float-mark").disabled = $("float-pause").disabled = ["error", "stopping"].includes(recording.state);
      if (update.live || previous?.state !== recording.state || previous?.warning !== recording.warning) renderText();
    };
    ws.onclose = () => {
      $("float-mark").disabled = $("float-pause").disabled = true;
      recording = null;
      message("正在重新连接…");
      window.setTimeout(listen, 1500);
    };
  }
  $("float-pause").onclick = () => action(false);
  $("float-mark").onclick = () => action(true);
  $("float-main").onclick = () => {
    if (desktopBridge) desktopBridge.postMessage("shengji:captions:main");
    else window.opener?.focus();
  };
  $("float-close").onclick = closeWindow;
  $("float-size").hidden = !desktopBridge;
  $("float-size").onclick = () => {
    folded = !folded;
    $("float-text").hidden = folded;
    $("float-size").textContent = folded ? "+" : "−";
    $("float-size").title = folded ? "展开字幕" : "收起字幕";
    $("float-size").setAttribute("aria-label", $("float-size").title);
    desktopBridge.postMessage("shengji:captions:" + (folded ? "collapse" : "expand"));
  };
  $("drag-area").onmousedown = event => {
    if (event.button === 0) desktopBridge?.postMessage("wails:drag");
  };
  desktopBridge?.postMessage("wails:runtime:ready");
  listen();
}
