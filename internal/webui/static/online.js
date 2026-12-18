"use strict";

const online = {
  config: {}, preview: null, devices: 0, captions: null, watch: null, watchEnabled: null,
  showEcho: false, echoes: 0, mark: null, speakerTimer: 0, speakerCheck: 0
};
const desktopBridge = window.chrome?.webview;
let quickLiveCheck = 0, quickLiveTimer;

// refreshLiveModel polls the library's existing downloader without replacing the normal ASR selection.
async function refreshLiveModel(download = false) {
  clearTimeout(quickLiveTimer);
  const check = ++quickLiveCheck;
  const button = $("quick-live-download");
  const status = $("quick-live-status");
  button.disabled = true;
  try {
    const model = await api("/api/asr/models/sensevoice", download ? "POST" : "GET");
    if (check !== quickLiveCheck || !$("quick-live-dialog").open) return;
    const ready = model.state === "ready";
    const busy = model.state === "downloading";
    button.hidden = ready;
    button.disabled = busy;
    $("quick-live-ready").hidden = !ready;
    if (busy) {
      const percent = model.total ? " " + Math.min(100, Math.floor(100 * (model.received || 0) / model.total)) + "%" : "";
      status.textContent = (model.stage === "installing" ? "正在安装" : "正在下载" + percent) + "，关闭窗口后仍会继续。";
      quickLiveTimer = setTimeout(refreshLiveModel, 1000);
    } else if (ready) {
      status.textContent = "模型已就绪。收音方式为「" + $("quick-source").selectedOptions[0].text + "」。";
      $("quick-live-ready").focus();
    } else {
      status.textContent = model.error || "下载完成后，点击「开始实时转录」即可录音。";
    }
  } catch (error) {
    if (check === quickLiveCheck) {
      status.textContent = error.message;
      button.disabled = false;
    }
  }
}

// quickLive starts a fresh local session or returns to the existing recorder, never stopping it.
async function quickLive() {
  if (state.recording.meeting_id) {
    await returnToRecording();
    showPanel("transcript");
    return;
  }
  stopAudioCheck();
  dismissWatch();
  $("audio-player").pause();
  let result;
  try {
    result = await api("/api/audio/live", "POST", captureOptions());
  } catch (error) {
    if (error.code !== "sensevoice_required") throw error;
    $("quick-live-download").hidden = false;
    $("quick-live-ready").hidden = true;
    $("quick-live-status").textContent = "正在检查本机模型…";
    $("quick-live-dialog").showModal();
    await refreshLiveModel();
    return;
  }
  state.group = "";
  state.query = $("search").value = "";
  setLibraryOpen(false);
  await selectMeeting(result.meeting_id);
  showPanel("transcript");
  $("title").focus({preventScroll:true});
  await refreshList();
}

// triggerQuickLive is shared by the top bar, keyboard and native tray. A modal always retains focus.
function triggerQuickLive() {
  if (isCompanion || !state.initialized || state.busy || document.querySelector("dialog[open]")) return;
  if (!state.online) return notify("正在重新连接本机录音服务，请稍后再试。");
  return run(quickLive);
}

// wireQuickLive keeps the fast path and the detailed recording setup on the same input devices.
function wireQuickLive() {
  $("quick-live-start").onclick = triggerQuickLive;
  $("quick-source").onchange = () => {
    const selected = document.querySelector('input[name="source"][value="' + $("quick-source").value + '"]');
    selected.checked = true;
    stopAudioCheck();
    describeSources();
  };
  $("quick-live-dialog").onclose = () => {
    ++quickLiveCheck;
    clearTimeout(quickLiveTimer);
  };
  $("quick-live-download").onclick = () => refreshLiveModel(true);
  $("quick-live-ready").onclick = () => {
    $("quick-live-dialog").close();
    triggerQuickLive();
  };
  wireShortcuts();
}

// captureOptions limits device IDs to the selected recording sources.
function captureOptions() {
  const mode = document.querySelector('input[name="source"]:checked').value;
  return {
    system_audio: mode !== "mic", system_only: mode === "system", auto_gain: $("auto-gain").checked,
    mic_device: mode === "system" ? "" : $("mic-device").value,
    system_device: mode === "mic" ? "" : $("system-device").value,
  };
}

// describeSources distinguishes application audio from a dedicated remote participant feed.
function describeSources() {
  const opts = captureOptions();
  const source = $("quick-source");
  source.value = opts.system_only ? "system" : opts.system_audio ? "both" : "mic";
  source.title = "实时转录收音方式 · " + source.selectedOptions[0].text;
  const button = $("quick-live-start");
  button.title = "按「" + source.selectedOptions[0].text + "」新建记录，开始录音并保存字幕，" +
    processingLabel(online.config.after_recording) +
    (button.hasAttribute("aria-keyshortcuts") ? "（" + button.querySelector("kbd").textContent + "）" : "");
  $("mic-field").hidden = opts.system_only;
  $("system-field").hidden = !opts.system_audio;
  const dual = opts.system_audio && !opts.system_only;
  $("source-note").textContent = (dual ? "麦克风与系统声音分轨保存，约 330 MiB/小时。" : "单轨录音约 110 MiB/小时。") +
    (opts.system_audio ? "系统声音可能包含通知和其他应用。" : "") +
    ($("live-enabled").checked ? "SenseVoice 实时初稿自动保存在本机。" : "") +
    (online.config.after_recording ? processingLabel(online.config.after_recording, state.meeting?.mode) + "。" : "");
}

// processingLabel describes the frozen action without promising a summary for plain transcripts.
function processingLabel(action, mode) {
  if (!action) return "会后仅保存";
  return action === "summary" && mode !== "transcript" ? "会后自动转录并生成纪要" : "会后自动转录";
}

// describeProcessing explains which data the selected services will receive after stopping.
function describeProcessing() {
  const field = $("after-recording");
  const local = $("asr-provider").value === "sherpa";
  const note = field.value ? (local ? "正式原文在本机生成。" : "录音将自动发送给所选在线转录服务。") +
    (field.value === "summary" ? "原文会发送给所选摘要服务，纯转录记录除外。" : "") : "开启实时字幕后，初稿会随录音保存在本机。";
  $("after-recording-hint").textContent = note + (field.disabled ? "请在本机更改此项。" : "从下次录音起生效。");
}

// renderDraftStatus distinguishes the editable draft, original archive and final transcript.
function renderDraftStatus(meeting) {
  const status = $("draft-status");
  const active = ["recording", "paused"].includes(meeting.recording);
  const draft = meeting.live_count && !meeting.transcription_source;
  $("transcript").classList.toggle("live-draft", Boolean(draft));
  const details = [];
  if (draft) details.push("实时初稿 · 已保存 " + meeting.live_count + " 段");
  if (meeting.live_incomplete && !meeting.transcription_source) details.push("字幕可能不完整，可用录音重新转录");
  if (meeting.recording === "error" && !meeting.has_audio) details.push("没有可恢复的音频" + (draft ? "，如需录音请新建记录" : ""));
  status.textContent = details.join(" · ");
  status.hidden = active || !details.length;
  $("draft-review").hidden = active || !meeting.live_count || !meeting.transcription_source;
  $("recording-plan").textContent = processingLabel(meeting.after_recording, meeting.mode);
}

// reviewDraft loads history on demand so meter events remain small even in long meetings.
async function reviewDraft() {
  const id = state.id;
  const lines = await api(pathFor(id) + "/live-draft");
  if (state.id !== id || !state.meeting) return;
  const playable = state.meeting.has_audio;
  const dialog = $("draft-dialog");
  $("draft-hint").textContent = (state.meeting.live_incomplete ? "部分字幕可能缺失。 " : "") +
    (playable ? "SenseVoice 原始识别结果 · 点击时间回听" : "本机已保存 " + lines.length + " 段，刷新可查看最新内容。");
  $("refresh-draft").hidden = playable;
  const list = $("draft-lines");
  list.replaceChildren(...lines.map(line => {
    const row = elem("p");
    const stamp = elem(playable ? "button" : "span", formatClock(line.start), "quiet clock");
    if (playable) stamp.onclick = () => {
      dialog.close();
      if (state.id === id) seek(line.start);
    };
    row.append(stamp, elem("span", (line.speaker ? line.speaker + "　" : "") + line.text));
    return row;
  }));
  if (!lines.length) list.append(elem("p", "还没有识别到语音。"));
  if (!dialog.open) dialog.showModal();
  list.scrollTop = playable ? 0 : list.scrollHeight;
}

// loadDevices lists active endpoints without opening a microphone for capture.
async function loadDevices() {
  const request = ++online.devices;
  try {
    const devices = await api("/api/audio/devices");
    if (request !== online.devices) return;
    for (const [kind, entries] of [["mic", devices.microphones], ["system", devices.speakers]]) {
      const select = $(kind + "-device");
      const preferred = select.value;
      const list = entries || [];
      const active = list.find(entry => entry.default);
      select.replaceChildren(new Option(active ? "默认 · " + active.name : "跟随系统默认设备", ""),
        ...list.map(entry => new Option(entry.name, entry.id)));
      if (list.some(entry => entry.id === preferred)) select.value = preferred;
      select.title = select.selectedOptions[0].text;
    }
  } catch (error) {
    if (request === online.devices && !online.preview) $("check-message").textContent = error.message;
  }
}

// stopAudioCheck closes the stream when a user leaves the meeting or changes an endpoint.
function stopAudioCheck(message = "") {
  online.preview?.abort();
  online.preview = null;
  $("test-audio").querySelector("span").textContent = "检查声音";
  $("preview-mic").hidden = $("preview-system").hidden = true;
  $("check-message").textContent = message;
}

// checkAudio reads line-delimited levels only, discarding results from an earlier preview.
async function checkAudio() {
  if (online.preview) return stopAudioCheck();
  const check = new AbortController();
  online.preview = check;
  $("test-audio").querySelector("span").textContent = "停止检查";
  $("preview-mic").hidden = $("preview-system").hidden = false;
  $("preview-mic").value = $("preview-system").value = 0;
  const tip = "请说话或播放声音，30 秒后结束检查。试音不会保存。";
  $("check-message").textContent = tip;
  let message = "检查已结束。";
  try {
    const response = await fetch("/api/audio/check", {
      method:"POST", signal:check.signal, headers:{"Content-Type":"application/json"}, body:JSON.stringify(captureOptions())
    });
    if (!response.ok) throw new Error((await response.json()).error);
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let buffer = "";
    while (online.preview === check) {
      const {value, done} = await reader.read();
      if (done || online.preview !== check) break;
      const rows = (buffer + value).split("\n");
      buffer = rows.pop();
      for (const row of rows) {
        const levels = JSON.parse(row);
        if (levels.error) throw new Error(levels.error);
        $("preview-mic").value = levels.mic;
        $("preview-system").value = levels.system;
        $("check-message").textContent = levels.warning || tip;
      }
    }
  } catch (error) { message = error.message; }
  finally { if (online.preview === check) stopAudioCheck(message); }
}

// applyOnlineSettings synchronizes desktop monitoring and local model readiness across windows.
function applyOnlineSettings(config) {
  const changed = online.config.diarize !== config.diarize || online.config.campplus_ready !== config.campplus_ready;
  online.config = config;
  if (changed) $("diarize").checked = Boolean(config.diarize && config.campplus_ready);
  $("live-enabled").disabled = !config.sensevoice_ready;
  if (!config.sensevoice_ready) $("live-enabled").checked = false;
  $("live-setup").hidden = Boolean(config.sensevoice_ready);
  const enabled = Boolean(config.meeting_watch);
  $("meeting-watch").checked = enabled;
  if (desktopBridge && online.watchEnabled !== enabled) {
    online.watchEnabled = enabled;
    desktopBridge.postMessage("shengji:watch:" + (enabled ? "on" : "off"));
    if (!enabled) dismissWatch();
  }
  describeSources();
}

// prepareRecording resets playback and transient controls on a library selection change.
function prepareRecording(meeting) {
  const changed = meeting?.id !== state.meeting?.id;
  if (changed || meeting?.has_audio) stopAudioCheck();
  if (changed || !meeting?.dual_track) $("play-track").value = "";
  $("play-track").hidden = !meeting?.dual_track;
  $("download-audio").textContent = $("play-track").value ? "下载" + $("play-track").selectedOptions[0].text + "音轨" : "下载音频";
  if (changed) {
    online.showEcho = false;
    $("diarize").checked = Boolean(online.config.diarize && online.config.campplus_ready);
    if (meeting && !meeting.has_audio && !state.recording.meeting_id) void loadDevices();
  }
  online.echoes = meeting?.segments?.filter(s => s.echo).length || 0;
}

// playbackURL preserves track selection across websocket refreshes without reloading the player.
function playbackURL() {
  const track = $("play-track").value;
  return pathFor() + "/audio" + (track ? "?track=" + track : "");
}

// switchPlayback keeps the same instant and playing state when isolating an audio source.
function switchPlayback() {
  const player = $("audio-player");
  const seconds = player.currentTime;
  const playing = !player.paused;
  const url = playbackURL();
  player.src = url;
  $("download-audio").textContent = $("play-track").value ? "下载" + $("play-track").selectedOptions[0].text + "音轨" : "下载音频";
  $("download-audio").href = url + ($("play-track").value ? "&" : "?") + "download=1";
  player.addEventListener("loadedmetadata", () => {
    if (player.getAttribute("src") !== url) return;
    player.currentTime = seconds;
    if (playing) player.play().catch(() => {});
  }, {once:true});
}

// renderOnlineControls updates lightweight controls without rebuilding the transcript on meter ticks.
function renderOnlineControls(meeting, current, active, owns, pending) {
  if (active && online.preview) stopAudioCheck();
  if (online.watch && (online.watch.phase === "start" ? active : current.meeting_id !== online.watch.id)) dismissWatch();
  $("test-audio").disabled = active;
  $("record-tools").hidden = !owns || ["error", "stopping"].includes(current.state);
  $("mic-toggle").hidden = current.system_only || !current.system_audio;
  const micLabel = current.mic_muted ? "恢复本地收音" : "关闭本地收音";
  if ($("mic-toggle").textContent !== micLabel) $("mic-toggle").textContent = micLabel;
  $("mic-meter").parentNode.hidden = Boolean(current.system_only);
  $("system-meter").parentNode.hidden = !current.system_audio;
  const captions = owns && Boolean(online.captions);
  if ($("captions").hidden === captions) {
    $("captions").hidden = !captions;
    $("transcript-label").textContent = captions ? "实时字幕" : "转录";
    $("live-review").hidden = !captions;
    updateReadingContext();
  }
  $("transcript").hidden = owns && Boolean(online.captions);
  const local = online.config.asr_provider === "sherpa";
  const canIdentify = meeting?.has_audio && meeting.mode !== "transcript" && local && !state.asrNeedsModel;
  $("diarize-option").hidden = !canIdentify || !online.config.campplus_ready;
  $("diarize").disabled = pending;
  $("speaker-setup").hidden = !canIdentify || Boolean(online.config.campplus_ready);
  $("undo-edit").hidden = !meeting?.can_undo_edit || pending;
  $("show-echo").hidden = !online.echoes;
  if (online.echoes) $("show-echo").textContent = (online.showEcho ? "收起" : "查看") + "疑似回声 (" + online.echoes + ")";
  const hint = $("transcribe-speaker-hint");
  hint.hidden = !meeting?.has_audio || meeting.mode === "transcript" || pending || (!meeting.dual_track && !local);
  if (!hint.hidden) {
    const message = meeting.dual_track ? (local ? "本地和远端分轨转录，CAM++ 可进一步区分远端发言人。" :
      "当前在线服务只接收混音。如需按本地和远端分轨转录，请选择本机模型。") :
      (online.config.campplus_ready ? "CAM++ 已就绪。每场会议独立编号，重叠发言可手动校正。" : localSpeakerHelp);
    if (hint.textContent !== message) hint.textContent = message;
  }
}

// updateCaptions renders immutable revisions and forgets previews from an ended meeting.
function updateCaptions(event) {
  if (online.captions?.meeting_id !== event.recording.meeting_id) {
    online.captions = null;
    $("caption-lines").replaceChildren();
    $("caption-status").textContent = "";
  }
  if (!event.live) return;
  online.captions = event.live;
  $("caption-lines").replaceChildren(...(event.live.lines || []).map(line => {
    const row = elem("p", "", line.draft ? "draft" : "");
    row.append(elem("strong", line.source === "mic" ? "本地" : "系统"), elem("span", line.text), elem("small", line.draft ? "识别中" : ""));
    return row;
  }));
  $("caption-status").textContent = event.live.message || (event.live.lines?.length ? "" : "等待说话…");
}

// updateSpeakerModel monitors CAM++ independently of the primary recognition model.
async function updateSpeakerModel(start = false) {
  clearTimeout(online.speakerTimer);
  const generation = ++online.speakerCheck;
  const button = $("speaker-download");
  const status = $("speaker-status");
  button.disabled = true;
  try {
    const model = await api("/api/asr/models/campplus", start ? "POST" : "GET");
    if (online.speakerCheck !== generation) return;
    const ready = model.state === "ready";
    const busy = model.state === "downloading";
    button.hidden = ready;
    button.disabled = busy;
    $("speaker-remove").hidden = !model.can_uninstall || busy;
    $("default-diarize").disabled = !ready;
    if (!ready) $("default-diarize").checked = false;
    status.textContent = ready ? "已就绪 · 全库共用" : busy ? "正在下载 " + ((model.received || 0) / 1048576).toFixed(1) + " MiB" :
      model.error || "未安装";
    if (busy) online.speakerTimer = setTimeout(updateSpeakerModel, 1000);
    else if (Boolean(online.config.campplus_ready) !== ready) await refreshASRStatus();
  } catch (error) { status.textContent = error.message; button.disabled = false; }
}

// configureOffline opens the relevant independent component in the settings form.
async function configureOffline(speaker) {
  await openSettings(true);
  if ($("asr-provider").value !== "sherpa") {
    $("asr-provider").value = "sherpa";
    updateASRSettings(true);
    $("settings-form").dataset.modelChanged = "true";
  }
  if (speaker) {
    $("speaker-settings").scrollIntoView({block:"nearest"});
    $("speaker-download").focus({preventScroll:true});
  } else {
    $("asr-local-model").value = "sensevoice";
    $("settings-form").dataset.modelChanged = "true";
    updateLocalModelHelp();
  }
}

// addMark snapshots recording time on the server or the current offset on the local player.
async function addMark(playback = false) {
  const id = state.id;
  const result = await api(pathFor(id) + "/marks", "POST", playback ? {seconds:$("audio-player").currentTime} : {});
  if (state.id === id) {
    renderMeeting(await api(pathFor(id)));
    notify("已标记 " + formatClock(result.seconds), "success");
  }
}

// playMark jumps to the closest visible utterance while playing from the exact bookmark.
function playMark(seconds) {
  const segments = state.meeting.segments || [];
  let index = -1, best = Infinity;
  segments.forEach((segment, i) => {
    if (segment.echo && !online.showEcho) return;
    if ($("play-track").value && segment.source && segment.source !== $("play-track").value) return;
    const distance = Math.max(segment.start - seconds, seconds - segment.end, 0);
    if (distance < best) {index = i; best = distance;}
  });
  if (index >= 0) {
    showPanel("transcript");
    $("transcript").children[index]?.scrollIntoView({block:"center"});
  }
  seek(seconds);
}

// renderMarks retains the original audio clock across edits, new ASR runs and display changes.
function renderMarks(meeting) {
  $("markers").hidden = !meeting.marks?.length;
  $("mark-play").hidden = !meeting.has_audio;
  $("mark-list").replaceChildren(elem("strong","重点"), ...(meeting.marks || []).map(mark => {
    const item = elem("div", "", "mark-item");
    const time = formatClock(mark.seconds);
    const jump = elem("button", "", "quiet");
    jump.append(elem("time", time));
    if (mark.note) jump.append(" " + mark.note);
    jump.title = jump.textContent;
    jump.disabled = !meeting.has_audio;
    jump.onclick = () => playMark(mark.seconds);
    const edit = elem("button", "···", "quiet");
    edit.setAttribute("aria-label","编辑重点 " + time);
    edit.onclick = () => {
      online.mark = pathFor(meeting.id) + "/marks/" + mark.id;
      $("mark-note").value = mark.note;
      $("mark-heading").textContent = "编辑重点 · " + time;
      $("mark-dialog").showModal();
      $("mark-note").focus();
    };
    item.append(jump, edit);
    return item;
  }));
}

// wireOnline binds the preflight, live recording and post-meeting controls once.
function wireOnline() {
  for (const id of ["draft-review", "live-review", "refresh-draft"]) $(id).onclick = () => run(reviewDraft);
  for (const id of ["after-recording", "asr-provider"]) $(id).addEventListener("change", describeProcessing);
  wireTemplates();
  wireCompanion();
  wireQuickLive();
  describeSources();
  window.addEventListener("pagehide", () => stopAudioCheck());
  for (const field of document.querySelectorAll('[name="source"], #mic-device, #system-device')) {
    field.onchange = () => {
      stopAudioCheck();
      describeSources();
      if (field.selectedOptions) field.title = field.selectedOptions[0].text;
    };
  }
  $("test-audio").onclick = checkAudio;
  $("refresh-devices").onclick = async () => {
    stopAudioCheck();
    $("refresh-devices").disabled = true;
    try { await loadDevices(); }
    finally { $("refresh-devices").disabled = false; }
  };
  $("live-enabled").onchange = describeSources;
  $("mic-toggle").onclick = () => run(() => record(state.recording.mic_muted ? "unmute" : "mute"));
  $("play-track").onchange = switchPlayback;
  $("mark-now").onclick = () => run(() => addMark());
  $("mark-play").onclick = () => run(() => addMark(true));
  $("remove-mark").onclick = () => {
    const target = online.mark;
    confirmRemoval("删除重点", "将移除此处标记和说明，录音会保留。", async () => {
      await api(target, "DELETE");
      $("mark-dialog").close();
    });
  };
  onSubmit("mark-form", async () => {
    await api(online.mark, "PATCH", {note:$("mark-note").value});
    $("mark-dialog").close();
  });
  $("show-echo").onclick = () => {
    online.showEcho = !online.showEcho;
    renderSegments(state.meeting.segments);
    renderControls();
  };
  $("undo-edit").onclick = () => run(async () => renderMeeting(await api(pathFor() + "/undo-edit", "POST")));
  $("live-setup").onclick = () => run(() => configureOffline(false));
  $("speaker-setup").onclick = () => {
    if ($("confirm-dialog").open) $("confirm-dialog").close();
    run(() => configureOffline(true));
  };
  $("speaker-download").onclick = () => updateSpeakerModel(true);
  $("speaker-remove").onclick = () => confirmRemoval("卸载模型", "将删除本机 CAM++ 和配套语音检测文件，已生成的原文会保留。", async () => {
    await api("/api/asr/models/campplus", "DELETE");
    await updateSpeakerModel();
  });
  $("settings-dialog").addEventListener("close", () => {
    clearTimeout(online.speakerTimer);
    online.speakerCheck++;
    void refreshASRStatus().catch(() => {});
  });
}
