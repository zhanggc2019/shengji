"use strict";

const $ = (id) => document.getElementById(id);
const panelNames = ["transcript", "summary", "notes"];
const meetingPreference = "shengji.meeting";
const maxImportFiles = 20;
const maxAudioImportBytes = 2 * 1024 ** 3;
const maxVideoImportBytes = 4 * 1024 ** 3;
const videoExtension = /\.(?:mp4|mov|m4v|mkv|avi)$/i;
const importFFmpegMessages = {
  checking: "正在检测 FFmpeg…",
  ready: "已检测到 FFmpeg，可以导入视频。",
  missing: "运行声记的电脑尚未安装 FFmpeg。请按安装指引配置，再点击「重新检测」。",
  unusable: "FFmpeg 无法启动。请按安装指引检查路径和版本，再点击「重新检测」。",
  unknown: "暂时无法检测 FFmpeg。请确认声记仍在运行，再点击「重新检测」。",
};
const localSpeakerHelp = "可搭配 CAM++ 离线区分发言人。未开启时，单轨发言人需手动标注。";
const localModelHelp = new Map([
  ["sensevoice", {
    name: "SenseVoice",
    scenario: "粤语、日语或韩语录音优先选 SenseVoice。它也支持普通话和英语。",
  }],
  ["paraformer", {
    name: "Paraformer",
    scenario: "以普通话、河南话、天津话或四川话为主的录音优先选 Paraformer。它也支持英语。",
  }],
  ["qwen3-asr", {
    name: "Qwen3-ASR 0.6B",
    scenario: "支持普通话、粤语、英语和多种方言。INT8 模型包约 838 MiB，下载后可离线转录。",
    capabilities: "支持按片段定位回听。",
  }],
]);
let noticeTimeout;
let importQueue = [];
let importFFmpeg = "checking";
let ffmpegCheck;
let appInfoRequest;
let updateTimer;
const appUpdate = {supported: false, checked: false, checking: false, release: null, currentNotes: null, error: "", native: null, pending: false, restart: false};
let modelStatusTimer;
let modelStatusRequest = 0;
let summaryModelsRequest = 0;
const state = {
  id: "", meeting: null, list: [], query: "", page: 0, revision: -1, listVersion: 0,
  hasMeetings: false,
  groups: [], group: "", total: 0,
  recording: {state: "idle"}, busy: false, rename: false, segment: -1, online: false,
  refreshing: null, refreshPending: false, transcriptionTasks: new Map(), transcriptionSnapshotAt: 0,
  lastLine: null, lastWord: null, asrProfiles: [], summaryProfiles: [], savedModelSettings: null,
  initialized: false, noteDrafts: new Map(),
};

// api keeps the same origin and error semantics in the desktop window and the browser.
async function api(path, method = "GET", body) {
  const options = {method};
  if (body instanceof FormData) options.body = body;
  else if (body !== undefined) {
    options.headers = {"Content-Type": "application/json"};
    options.body = JSON.stringify(body);
  }
  const response = await fetch(path, options);
  if (response.status === 204) return null;
  const result = await response.json().catch(() => ({}));
  if (!response.ok) {
    const error = new Error(result.error || "请求失败（" + response.status + "）");
    error.code = result.code;
    throw error;
  }
  return result;
}

// pathFor constructs a stable meeting URL only from IDs returned by Go.
function pathFor(id = state.id) {
  return "/api/meetings/" + encodeURIComponent(id);
}

// notify shows errors inside the active dialog or at the top of the workspace.
function notify(message, tone = "warning") {
  window.clearTimeout(noticeTimeout);
  const dialog = document.querySelector("#confirm-dialog[open]") || document.querySelector("dialog[open]");
  const banner = $("notice");
  banner.textContent = dialog ? "" : message;
  banner.hidden = Boolean(dialog) || !message;
  banner.dataset.tone = tone;
  if (!dialog) {
    if (message && tone === "success") noticeTimeout = window.setTimeout(() => notify(""), 3200);
    return;
  }
  let slot = dialog.querySelector(".dialog-error");
  if (!slot) {
    slot = document.createElement("p");
    slot.className = "dialog-error danger";
    slot.setAttribute("role", "alert");
    dialog.querySelector("h2").after(slot);
  }
  slot.textContent = message;
  slot.hidden = !message;
}

// run prevents overlapping commands and reports any failure to the current view.
async function run(action, background = false) {
  if (state.busy) return;
  state.busy = true;
  renderControls();
  const submitButtons = background ? [] : document.querySelectorAll("dialog[open] button:not([data-close]):enabled");
  if (!background) {
    submitButtons.forEach((button) => { button.disabled = true; });
    notify("");
  }
  try {
    if (state.refreshing) {
      const meeting = state.id;
      await state.refreshing;
      // A meeting deleted by another client must not redirect this action to its replacement.
      if (meeting && meeting !== state.id) return;
    }
    await action();
  } catch (error) { notify(error.message); }
  finally {
    state.busy = false;
    submitButtons.forEach((button) => { button.disabled = false; });
    renderControls();
    if (state.refreshPending) requestRefresh();
  }
}

// requestRefresh coalesces socket updates without disabling buttons between pointer down and click.
function requestRefresh() {
  if (state.busy || state.refreshing) {
    state.refreshPending = true;
    return;
  }
  state.refreshPending = false;
  state.refreshing = refreshCurrent().catch((error) => notify(error.message)).finally(() => {
    state.refreshing = null;
    if (state.refreshPending && !state.busy) requestRefresh();
  });
}

// formatClock formats seconds without losing the hour on long meetings.
function formatClock(seconds) {
  const value = Math.max(0, Math.floor(seconds || 0));
  const parts = [Math.floor(value / 3600), Math.floor(value / 60) % 60, value % 60];
  if (!parts[0]) parts.shift();
  return parts.map((part) => String(part).padStart(2, "0")).join(":");
}

// elem builds text nodes so imported transcripts and model output cannot inject HTML.
function elem(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

// formatDate shows the local time of the current library entry.
function formatDate(value) {
  return new Date(value).toLocaleString("zh-CN", {dateStyle: "medium", timeStyle: "short"});
}

// setLibraryOpen controls the narrow-screen library disclosure.
function setLibraryOpen(open) {
  document.querySelector(".workspace").toggleAttribute("data-library-open", open);
  $("library-toggle").setAttribute("aria-expanded", String(open));
}

// recentMeeting reads the remembered workspace selection, if storage is available.
function recentMeeting() {
  try { return localStorage.getItem(meetingPreference) || ""; }
  catch { return ""; }
}

// rememberMeeting keeps the most recent selection across restarts.
function rememberMeeting(id) {
  try {
    if (id) localStorage.setItem(meetingPreference, id);
    else localStorage.removeItem(meetingPreference);
  } catch {}
}

// renderList presents search results without overwriting the current selection.
function renderList() {
  const list = $("meeting-list");
  if (skipLibraryRender(list, [state.id, state.query, state.group, state.list, state.groups])) return;
  const rows = document.createDocumentFragment();
  if (!state.list.length && state.query && state.hasMeetings) rows.append(elem("p", "没有匹配的会议"));
  else if (!state.list.length && state.group) rows.append(elem("p", "此分组暂无记录，可从全部记录拖入。"));
  for (const meeting of state.list) {
    const button = elem("button", undefined, "meeting-item");
    button.dataset.meeting = meeting.id;
    button.classList.toggle("selected", meeting.id === state.id);
    if (meeting.id === state.id) button.setAttribute("aria-current", "true");
    const time = elem("small", undefined, "meeting-time");
    const date = new Date(meeting.created_at);
    const dateLabel = date.toLocaleString("zh-CN", {dateStyle: "short", timeStyle: "short"});
    time.append(elem("time", dateLabel));
    if (meeting.duration) time.append(elem("time", formatClock(meeting.duration)));
    button.append(elem("span", meeting.title), time, elem("small", undefined, "meeting-task"));
    renderMeetingTaskBadge(button);
    button.addEventListener("click", () => run(async () => {
      await selectMeeting(meeting.id);
      if (matchMedia("(max-width: 720px)").matches) {
        setLibraryOpen(false);
        $("title").focus();
      }
    }));
    rows.append(libraryRow(button, meeting, false));
  }
  replaceLibraryRows(list, rows);
}

// refreshList drops stale results if the user changed the search while a request was pending.
async function refreshList(append = false) {
  const version = ++state.listVersion;
  const query = state.query;
  const group = state.group;
  if (!append) state.page = 0;
  const params = new URLSearchParams({q: query, page: state.page, group});
  const [result, folders] = await Promise.all([api("/api/meetings?" + params), api("/api/groups")]);
  if (version !== state.listVersion) return;
  state.groups = folders.groups;
  state.total = folders.total;
  state.hasMeetings = folders.total > 0;
  if (group && (!state.groups.length || (group !== "ungrouped" && !state.groups.some(item => item.id === group)))) {
    state.group = "";
    return refreshList();
  }
  state.list = append ? state.list.concat(result) : result;
  $("more-button").hidden = result.length < 50;
  renderGroups();
  renderList();
  renderLibraryState();
}

// selectMeeting preserves the scroll position for updates to the open meeting.
async function selectMeeting(id) {
  const meeting = id ? await api(pathFor(id)) : null;
  const changed = state.id !== id;
  if (changed) showPanel("transcript");
  state.id = id;
  rememberMeeting(id);
  renderMeeting(meeting);
  renderList();
  if (changed) {
    $("workspace-content").scrollTop = 0;
    $("transcription-history").open = false;
    for (const menu of document.querySelectorAll(".meeting-menu")) menu.open = false;
  }
}

// returnToRecording opens the meeting that owns the recorder without altering the recording.
async function returnToRecording() {
  const id = state.recording.meeting_id;
  if (!id) return;
  if (id !== state.id) await selectMeeting(id);
  setLibraryOpen(false);
  $("workspace-content").scrollTop = 0;
  $("title").focus({preventScroll: true});
}

// refreshCurrent refreshes only on mutations from the WebSocket rather than at the meter frequency.
async function refreshCurrent() {
  if (!state.initialized) {
    $("library-loading").hidden = false;
    notify("");
  }
  try {
    await Promise.all([refreshList(), refreshASRStatus().catch(() => {})]);
  } catch (error) {
    if (!state.initialized) {
      $("library-loading").hidden = true;
      state.revision = -1;
    }
    throw error;
  }
  const fallback = state.list[0]?.id || "";
  const id = state.id || (!state.initialized ? recentMeeting() || fallback : "");
  state.initialized = true;
  try { if (id) await selectMeeting(id); }
  catch (error) {
    if (error.message !== "会议不存在") throw error;
    await selectMeeting(fallback !== id ? fallback : "");
    if (!state.id) await refreshList();
  } finally {
    renderLibraryState();
  }
}

// renderLibraryState keeps the empty message and sidebar shortcuts tied to the current view.
function renderLibraryState() {
  const showIntro = state.initialized && !state.meeting;
  $("library-loading").hidden = state.initialized;
  $("search").disabled = !state.initialized;
  $("empty").hidden = !showIntro;
  $("library-actions").hidden = !state.meeting;
  const quick = $("quick-live");
  const actions = document.querySelector(showIntro ? ".empty-actions" : ".topbar-actions");
  if (quick.parentNode !== actions) actions.prepend(quick);
  const title = state.hasMeetings ? "记录下一场会议" : "开始第一场会议";
  if ($("empty-title").textContent !== title) $("empty-title").textContent = title;
}

// renderASRStatus describes the configured model for the next transcription.
function renderASRStatus(config) {
  const service = state.asrProfiles.find((profile) => profile.id === config.asr_provider);
  const model = service?.local ? localModelHelp.get(config.asr_model)?.name || config.asr_model : config.asr_model;
  const label = service?.local ? "离线" : service?.name || config.asr_provider;
  state.asrNeedsModel = Boolean(service?.local && !config.asr_model_ready);
  applyOnlineSettings(config);
  const status = $("active-asr");
  status.textContent = label + " · " + model;
  status.title = "转录模型：" + status.textContent;
  if (state.asrNeedsModel) status.append(" ", elem("span", "（待下载）", "asr-pending"));
  renderControls();
}

// refreshASRStatus updates the footer after a settings change in either client.
async function refreshASRStatus() {
  const [config, profiles] = await Promise.all([
    api("/api/settings"),
    state.asrProfiles.length ? state.asrProfiles : api("/api/asr/profiles"),
  ]);
  state.asrProfiles = profiles;
  renderASRStatus(config);
}

// connect opens a local event channel and reconnects when a browser resumes.
function connect() {
  const socket = new WebSocket((location.protocol === "https:" ? "wss:" : "ws:") + "//" + location.host + "/ws");
  socket.onopen = () => {
    state.revision = -1;
    state.online = true;
    setConnection("已连接");
  };
  socket.onmessage = (message) => {
    const event = JSON.parse(message.data);
    state.recording = event.recording;
    updateCaptions(event);
    if (event.transcriptions) renderTranscriptionQueue(event.transcriptions);
    renderControls();
    if (event.revision !== state.revision) {
      state.revision = event.revision;
      requestRefresh();
    }
  };
  socket.onclose = () => {
    state.online = false;
    setConnection("正在重新连接");
    window.setTimeout(connect, 1800);
  };
}

// setConnection keeps connection state accessible as text and a colored indicator.
function setConnection(text) {
  const label = $("connection");
  label.querySelector(".connection-label").textContent = text;
  label.querySelector(".connection-short").textContent = state.online ? "" : "重连中";
  label.title = text;
  label.classList.toggle("online", state.online);
  renderControls();
}

// showPanel exposes the selected view while preserving unsaved text.
function showPanel(name) {
  if ($(name + "-panel").hidden) $("workspace-content").scrollTop = 0;
  for (const panel of panelNames) {
    const selected = panel === name;
    const tab = $(panel + "-tab");
    $(panel + "-panel").hidden = !selected;
    $(panel + "-actions").hidden = !selected;
    tab.setAttribute("aria-selected", String(selected));
    tab.tabIndex = selected ? 0 : -1;
  }
  updateReadingContext();
  updateMeetingStatus();
}

// navigatePanels follows standard keyboard navigation for a horizontal tab list.
function navigatePanels(event) {
  const current = panelNames.indexOf(event.target.id.replace("-tab", ""));
  if (current < 0) return;
  const length = panelNames.length;
  const destinations = {ArrowRight: (current + 1) % length, ArrowLeft: (current + length - 1) % length, Home: 0, End: length - 1};
  const next = destinations[event.key];
  if (next === undefined) return;
  event.preventDefault();
  showPanel(panelNames[next]);
  $(panelNames[next] + "-tab").focus();
}

// renderJob reports the latest request without replacing existing results on failure.
function renderJob(kind, target) {
  const node = $(target);
  const job = (state.meeting?.jobs || []).find((entry) => entry.kind === kind);
  const label = kind === "transcription" ? "转录" : "纪要";
  const text = job && {
    queued: label + "已排队",
    running: kind === "transcription" ? "正在转录…" : "正在生成纪要…",
    completed: "",
    cancelled: label + "已取消",
    reverted: "已恢复上一版",
    failed: label + "失败" + (job.error ? "：" + job.error : ""),
  }[job.state] || "";
  if (node.textContent !== text) node.textContent = text;
  node.classList.toggle("danger", job?.state === "failed");
}

// transcriptionPercent keeps the job in progress until the transcript has been saved.
function transcriptionPercent(task) {
  if (!task.audio_seconds || !task.processed_seconds) return null;
  return Math.min(99, Math.floor(100 * task.processed_seconds / task.audio_seconds));
}

// renderMeetingTaskBadge updates one sidebar label without replacing its focusable meeting button.
function renderMeetingTaskBadge(button) {
  const badge = button.querySelector(".meeting-task");
  const task = state.transcriptionTasks.get(button.dataset.meeting);
  badge.hidden = !task;
  if (!task) {
    badge.textContent = "";
    return;
  }
  const percent = transcriptionPercent(task);
  const text = task.state === "queued" ? "排队第 " + task.position + " 位" : "转录中" + (percent === null ? "" : " · " + percent + "%");
  if (badge.textContent !== text) badge.textContent = text;
  badge.dataset.state = task.state;
}

// renderTranscriptionQueue applies live progress without reloading the meeting or interrupting playback.
function renderTranscriptionQueue(queue) {
  state.transcriptionTasks = new Map(queue.tasks.map((task) => [task.meeting_id, task]));
  state.transcriptionSnapshotAt = performance.now();
  const running = queue.tasks.filter((task) => task.state === "running").length;
  const queued = queue.tasks.length - running;
  const summary = $("transcription-queue-status");
  summary.hidden = !queue.tasks.length;
  const text = queue.tasks.length ? running + " 条转录中 · " + queued + " 条排队" : "";
  if (summary.textContent !== text) summary.textContent = text;
  summary.title = "同时最多转录 " + queue.limit + " 条录音";
  document.querySelectorAll(".meeting-item").forEach(renderMeetingTaskBadge);
  renderTranscriptionTask();
}

// renderTranscriptionTask shows the selected recording's progress or its place in the queue.
function renderTranscriptionTask() {
  const latest = state.meeting?.jobs?.find((job) => job.kind === "transcription");
  const fallback = latest && ["queued", "running"].includes(latest.state) ? latest : null;
  const live = state.transcriptionTasks.get(state.id);
  const task = live || fallback;
  const card = $("transcription-task");
  card.hidden = !task;
  $("transcribe-status").hidden = Boolean(task);
  const empty = $("transcript").querySelector(".empty-text");
  if (empty) empty.hidden = Boolean(task);
  if (!task) return;

  const queued = task.state === "queued";
  card.dataset.state = task.state;
  const title = $("transcription-task-title");
  const heading = queued ? "等待转录" : "正在转录";
  if (title.textContent !== heading) title.textContent = heading;
  const bar = $("transcription-task-progress");
  bar.hidden = queued;
  const percent = transcriptionPercent(task);
  $("transcription-task-percent").textContent = percent === null ? "" : percent + "%";
  if (percent === null) bar.removeAttribute("value");
  else bar.value = percent;

  const detail = $("transcription-task-detail");
  if (queued) {
    detail.textContent = task.position ? "队列第 " + task.position + " 位，空闲后自动开始。" : "已加入队列，空闲后自动开始。";
    return;
  }
  const parts = [];
  const duration = task.audio_seconds || state.meeting?.duration;
  if (duration) parts.push(percent === null ? "音频时长 " + formatClock(duration) :
    "已处理 " + formatClock(task.processed_seconds) + " / " + formatClock(duration));
  if (live) {
    const sinceSnapshot = (performance.now() - state.transcriptionSnapshotAt) / 1000;
    parts.push("已用 " + formatClock((task.elapsed_seconds || 0) + sinceSnapshot));
    const remaining = task.remaining_seconds - sinceSnapshot;
    if (remaining > 0) parts.push("预计剩余约 " + Math.ceil(remaining / 60) + " 分钟");
  }
  if (percent === null) parts.push("正在等待识别结果");
  detail.textContent = parts.join(" · ");
}

// renderMeeting updates the view without resetting a playing recording or unsaved notes.
function renderMeeting(meeting) {
  prepareRecording(meeting);
  state.meeting = meeting;
  $("detail").hidden = !meeting;
  renderLibraryState();
  const player = $("audio-player");
  if (!meeting) {
    player.pause();
    player.removeAttribute("src");
    return;
  }
  $("title").textContent = meeting.title;
  const transcriptOnly = meeting.mode === "transcript";
  $("date").textContent = formatDate(meeting.created_at) + (transcriptOnly ? " · 纯转录" : "") +
    (meeting.recording === "recovered" ? " · 已恢复录音" : "");
  document.querySelector(".tabs").hidden = transcriptOnly;
  if (transcriptOnly) showPanel("transcript");
  const audioURL = playbackURL();
  $("player").hidden = !meeting.has_audio;
  $("download-audio").hidden = !meeting.has_audio;
  if (meeting.has_audio) {
    if (player.getAttribute("src") !== audioURL) player.src = audioURL;
    $("download-audio").href = audioURL + ($("play-track").value ? "&" : "?") + "download=1";
  } else if (player.hasAttribute("src")) {
    player.pause();
    player.removeAttribute("src");
    player.load();
  }
  const notes = state.noteDrafts.get(meeting.id) ?? meeting.notes;
  if ($("notes").value !== notes) $("notes").value = notes;
  renderTranscriptionInfo(meeting);
  renderDraftStatus(meeting);
  renderSegments(meeting.segments || []);
  renderMarks(meeting);
  renderSummary(meeting.summary_html, meeting.summary);
  renderReadingContext();
  renderJob("transcription", "transcribe-status");
  renderJob("summary", "summary-status");
  updateMeetingStatus();
  renderJobActions(meeting);
  renderTranscriptionTask();
  renderControls();
}

// renderJobActions binds cancellation and rollback to the result being viewed, even across refreshes.
function renderJobActions(meeting) {
  const job = meeting.jobs?.find(item => ["queued", "running"].includes(item.state));
  $("job-control").hidden = !job;
  if (job) {
    const name = job.kind === "summary" ? "生成纪要" : "转录";
    $("job-hint").textContent = "可以切换会议，后台将继续" + name + "。";
    $("cancel-job").textContent = "取消" + name;
    $("cancel-job").onclick = () => run(async () => {
      await api(pathFor(meeting.id) + "/jobs/" + job.id, "DELETE");
      await refreshCurrent();
      notify("已取消，录音和已有文字已保留。", "success");
    });
  }
  const restore = $("restore-transcript");
  restore.hidden = Boolean(job) || !meeting.restore_job;
  restore.onclick = () => {
    confirmRemoval("恢复上一版", "将换回上次转录前的原文、发言人和纪要。当前版本及后续校对将被替换。", async () => {
      if (state.id !== meeting.id) return;
      await api(pathFor(meeting.id) + "/restore-transcript/" + meeting.restore_job, "POST");
      await refreshCurrent();
    });
    $("confirm-action").textContent = "确认恢复";
  };
}

// transcriptionMeasurements formats one run's timing consistently across the panel and history.
function transcriptionMeasurements(metrics, knownDuration) {
  const duration = metrics?.audio_seconds || knownDuration;
  const parts = duration > 0 ? ["音频时长 " + formatClock(duration)] : [];
  if (metrics) parts.push("转录耗时 " + (metrics.elapsed_ms / 1000).toFixed(2) + " 秒");
  return parts.join(" · ");
}

// renderTranscriptionInfo shows the model and timing of completed runs.
function renderTranscriptionInfo(meeting) {
  const hasTranscript = Boolean(meeting.segments?.length);
  const details = $("transcription-history");
  details.hidden = !hasTranscript;
  if (!hasTranscript) details.open = false;
  $("transcription-source").textContent = hasTranscript ? "转录模型：" +
    (meeting.transcription_source?.label || (meeting.live_count ? "SenseVoice · 实时初稿" : "未记录")) : "";
  $("transcription-metrics").textContent = hasTranscript ? transcriptionMeasurements(meeting.transcription_metrics, meeting.duration) : "";
  const runs = (meeting.jobs || []).filter((job) => job.transcription_metrics);
  const history = $("transcription-runs");
  history.hidden = runs.length < 2;
  history.replaceChildren(...runs.map((job) => elem("li",
    (job.transcription_source?.label || "未记录") + " · " + transcriptionMeasurements(job.transcription_metrics, meeting.duration))));
}

// recordAudioDuration saves browser media metadata when the uploader could not read it.
async function recordAudioDuration() {
  const duration = $("audio-player").duration;
  const meeting = state.meeting;
  if (!meeting?.has_audio || meeting.duration || !Number.isFinite(duration) || duration <= 0) return;
  try {
    const saved = await api(pathFor(meeting.id), "PATCH", {duration});
    if (state.id === meeting.id && !state.meeting.duration) {
      state.meeting.duration = saved.duration;
      renderTranscriptionInfo(state.meeting);
      renderControls();
    }
  } catch {}
}

// renderRecorder keeps the global recording shortcut and the current meeting's audio controls in sync.
function renderRecorder(current, active, owns, hasAudio, pending) {
  const liveText = active ? ({recording: "录音中", paused: "已暂停", stopping: "正在保存", error: "录音中断"}[current.state] || "") : "";
  const badge = $("recording-badge");
  const label = $("recording-label");
  $("quick-live").hidden = !state.online || active;
  $("quick-live-start").disabled = $("quick-source").disabled = state.busy || !state.initialized;
  badge.hidden = !liveText;
  if (badge.dataset.state !== current.state) badge.dataset.state = current.state;
  if (label.textContent !== liveText) {
    label.textContent = liveText;
    badge.setAttribute("aria-label", liveText ? liveText + "，查看录音会议" : "查看录音会议");
    $("recording-announcement").textContent = liveText || "当前无录音任务";
  }
  const liveClock = $("recording-clock");
  const clock = formatClock(current.seconds);
  if (liveClock.textContent !== clock) liveClock.textContent = clock;
  const transport = $("transport");
  const audioState = owns ? current.state : hasAudio ? "saved" : "idle";
  if (transport.dataset.state !== audioState) transport.dataset.state = audioState;
  const audioStatus = $("audio-status");
  const audioText = owns ? (current.state === "error" ? "录音中断，仍可保存" : liveText) : active ? "正在录制另一场会议" : "待录音";
  if (audioStatus.textContent !== audioText) audioStatus.textContent = audioText;
  const error = $("audio-error");
  const message = owns ? current.error || current.warning || "" : "";
  if (error.textContent !== message) error.textContent = message;
  error.hidden = !message;
  const timer = $("duration");
  if (timer.textContent !== (owns ? clock : "00:00")) timer.textContent = owns ? clock : "00:00";
  $("mic-meter").value = current.mic_peak || 0;
  $("system-meter").value = current.system_peak || 0;
  $("meters").hidden = !owns;
  const textOnly = Boolean(state.meeting?.segments?.length && !hasAudio);
  $("audio-options").hidden = owns || hasAudio || textOnly;
  $("start-button").hidden = owns || hasAudio || textOnly;
  $("start-button").disabled = state.busy || active || pending;
  $("pause-button").hidden = !owns || ["error", "stopping"].includes(current.state);
  const pauseText = current.state === "paused" ? "继续录音" : "暂停";
  if ($("pause-button").textContent !== pauseText) $("pause-button").textContent = pauseText;
  $("stop-button").hidden = !owns;
  $("stop-button").disabled = state.busy || current.state === "stopping";
}

// renderControls mirrors the authoritative recorder and job state in all open windows.
function renderControls() {
  if ($("import-dialog").open) updateImportSubmit();
  if (appUpdate.native?.phase === "ready") renderAppUpdate();
  $("settings-button").disabled = state.busy;
  const current = state.recording;
  const meeting = state.meeting;
  const active = Boolean(current.meeting_id);
  const owns = active && current.meeting_id === meeting?.id;
  const pending = state.transcriptionTasks.has(meeting?.id) ||
    (meeting?.jobs || []).some((job) => job.state === "running" || job.state === "queued");
  const hasAudio = Boolean(meeting?.has_audio);
  renderRecorder(current, active, owns, hasAudio, pending);
  renderOnlineControls(meeting, current, active, owns, pending);
  $("save-notes").disabled = !meeting || (state.noteDrafts.get(meeting.id) ?? meeting.notes) === meeting.notes;
  $("delete-button").disabled = owns || pending;
  const hasTranscript = Boolean(meeting?.segments?.length);
  const needsModel = hasAudio && state.asrNeedsModel && !pending;
  const exportMenu = $("export-menu");
  const hasSummary = meeting?.mode !== "transcript" && Boolean(meeting?.summary?.trim());
  const transcriptExport = $("transcript-export");
  const summaryExport = $("summary-export");
  transcriptExport.hidden = !hasTranscript;
  summaryExport.hidden = !hasSummary;
  const hasDocument = Boolean(hasTranscript || meeting?.summary || meeting?.notes);
  exportMenu.hidden = !(hasAudio || hasDocument);
  if (exportMenu.hidden) exportMenu.open = false;
  for (const button of $("full-export").querySelectorAll('[data-export]:not([data-export="json"])')) button.hidden = !hasDocument;
  $("language").hidden = !hasAudio || needsModel;
  $("language-slot").hidden = $("language").hidden || hasTranscript;
  $("speaker-slot").hidden = hasTranscript || !$("speaker-options").querySelector(":scope > :not([hidden])");
  $("transcribe-button").hidden = !hasAudio || needsModel;
  $("transcribe-button").disabled = state.busy || pending || owns;
  $("transcribe-settings").disabled = state.busy;
  const draft = hasTranscript && meeting.live_count && !meeting.transcription_source;
  $("transcribe-button").textContent = draft ? "生成正式原文" : hasTranscript ? "重新转录" : "生成转录";
  $("transcribe-button").classList.toggle("primary", !hasTranscript || Boolean(draft));
  $("transcribe-settings").hidden = !needsModel;
  $("transcribe-setup-hint").hidden = !needsModel || hasTranscript;
  $("transcribe-settings").classList.toggle("primary", !hasTranscript);
  const empty = $("transcript").querySelector(".empty-text");
  if (empty) {
    const text = !hasAudio ? "录制音频后，即可生成带时间戳的转录。" : pending ? "转录结果将在任务完成后显示。" :
      needsModel ? "转录模型配置完成后，即可生成转录。" : "音频已就绪，生成转录后可按时间回听。";
    if (empty.textContent !== text) empty.textContent = text;
  }
  $("summary-button").disabled = state.busy || !meeting?.segments?.length || pending || owns;
  $("summary-button").textContent = hasSummary ? "重新生成纪要" : "生成纪要";
  $("summary-button").classList.toggle("primary", !hasSummary);
}

// appendTimedText keeps the provider's original punctuation and normalization while linking matched tokens.
function appendTimedText(paragraph, segment) {
  const text = segment.text;
  const folded = text.toLocaleLowerCase();
  let cursor = 0;
  for (const [index, word] of (segment.words || []).entries()) {
    const label = word.word.trim();
    if (!label) continue;
    const offset = folded.indexOf(label.toLocaleLowerCase(), cursor);
    if (offset < cursor) continue;
    paragraph.append(document.createTextNode(text.slice(cursor, offset)));
    const token = elem("button", text.slice(offset, offset + label.length), "token");
    token.tabIndex = paragraph.firstElementChild ? -1 : 0;
    token.dataset.word = String(index);
    token.addEventListener("click", () => seek(word.start));
    paragraph.append(token);
    cursor = offset + label.length;
  }
  paragraph.append(document.createTextNode(text.slice(cursor)));
  if (paragraph.firstElementChild) {
    paragraph.addEventListener("keydown", navigateWords);
    paragraph.addEventListener("focusin", rememberWord);
  }
}

// rememberWord keeps one tab stop per segment, including when a word is chosen with the mouse.
function rememberWord(event) {
  const previous = event.currentTarget.querySelector('.token[tabindex="0"]');
  if (previous !== event.target) {
    if (previous) previous.tabIndex = -1;
    event.target.tabIndex = 0;
  }
}

// navigateWords moves focus without seeking until the user activates the focused button.
function navigateWords(event) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  const word = event.target;
  const destinations = {
    ArrowLeft: word.previousElementSibling, ArrowRight: word.nextElementSibling,
    Home: event.currentTarget.firstElementChild, End: event.currentTarget.lastElementChild,
  };
  if (!Object.hasOwn(destinations, event.key)) return;
  event.preventDefault();
  destinations[event.key]?.focus();
}

// playbackStart skips leading silence in older fixed windows while keeping the initial consonant.
function playbackStart(segment) {
  const first = segment.words?.[0];
  if (state.meeting?.transcription_source?.provider !== "sherpa" || !first || first.start >= segment.end) return segment.start;
  return Math.max(segment.start, first.start - 0.2);
}

// renderSegments builds time links and opens an editor without interpolating user text.
function renderSegments(segments) {
  const transcript = $("transcript");
  transcript.replaceChildren();
  state.lastLine = null;
  state.lastWord = null;
  if (!segments.length) transcript.append(elem("p", "暂无转录。录制或导入音视频后可生成。", "empty-text"));
  for (const [index, segment] of segments.entries()) {
    const row = elem("div", undefined, "segment");
    if (segment.echo) {
      row.classList.add("echo-line");
      row.hidden = !online.showEcho;
    }
    const meta = elem("div", undefined, "segment-meta");
    const start = playbackStart(segment);
    const stamp = elem("button", formatClock(start), "stamp");
    stamp.title = "播放此处";
    stamp.disabled = !(segment.end > segment.start);
    stamp.addEventListener("click", () => seek(start));
    meta.append(stamp);
    if (state.meeting.mode !== "transcript") {
      meta.append(elem("small", segment.speaker || "发言人"));
      const source = {mic:"本地", system:"远端"}[segment.source];
      if (source && !segment.speaker?.startsWith(source)) meta.append(elem("span", source, "field-hint"));
    }
    if (segment.echo) {
      const restore = elem("button", "恢复原文", "quiet");
      restore.onclick = () => run(async () => renderMeeting(await api(pathFor() + "/segments/" + index, "PATCH", {restore_echo:true})));
      meta.append(elem("span", "疑似回声", "field-hint"), restore);
    }
    const paragraph = elem("p");
    appendTimedText(paragraph, segment);
    const edit = elem("button", undefined, "quiet segment-edit");
    edit.title = "编辑转录片段";
    edit.setAttribute("aria-label", "编辑转录片段 " + (index + 1));
    edit.addEventListener("click", () => openSegment(index));
    row.append(meta, paragraph, edit);
    transcript.append(row);
  }
  highlight();
}

// updateTableHint indicates hidden columns, without moving the table while it is scrolled.
function updateTableHint(scroll) {
  const hint = scroll.previousElementSibling;
  const remaining = scroll.scrollWidth - scroll.clientWidth;
  hint.hidden = remaining <= 1;
  hint.style.visibility = remaining - scroll.scrollLeft <= 1 ? "hidden" : "visible";
  scroll.tabIndex = hint.hidden ? -1 : 0;
}

// Observe both the viewport and the table because changing the reading size can resize just the columns.
const summaryTables = new ResizeObserver(entries => {
  for (const entry of entries) updateTableHint(entry.target.closest(".summary-table"));
});

// renderSummary displays the server-rendered Markdown and confines wide tables to their own scroll area.
function renderSummary(html, markdown) {
  const node = $("summary");
  summaryTables.disconnect();
  if (!html) {
    node.replaceChildren(markdown ? elem("p", markdown, "summary-plain") :
      elem("p", "生成转录后可整理会议概要、决策和行动项。", "empty-text"));
    return;
  }
  const template = elem("template");
  template.innerHTML = html;
  for (const table of template.content.querySelectorAll("table")) {
    const wrapper = elem("div", undefined, "summary-table-block");
    const hint = elem("p", "向右滚动查看更多列 →", "table-hint");
    hint.hidden = true;
    const scroll = elem("div", undefined, "summary-table");
    scroll.setAttribute("role", "region");
    scroll.setAttribute("aria-label", "纪要表格");
    table.replaceWith(wrapper);
    wrapper.append(hint, scroll);
    scroll.append(table);
    scroll.addEventListener("scroll", () => updateTableHint(scroll));
    summaryTables.observe(scroll);
    summaryTables.observe(table);
  }
  node.replaceChildren(template.content);
}

// seek plays from a transcription timestamp when a recording is available.
function seek(seconds) {
  const player = $("audio-player");
  if ($("player").hidden || player.readyState === 0) return;
  player.currentTime = seconds;
  player.play().catch(() => {});
}

// highlight follows the media clock, ignoring long inferred token tails stored by older local workers.
function highlight() {
  const player = $("audio-player");
  const segments = state.meeting?.segments || [];
  const now = player.currentTime;
  const track = $("play-track").value;
  const local = state.meeting?.transcription_source?.provider === "sherpa";
  let wordIndex = -1;
  const index = segments.findIndex((segment) => {
    if (now < segment.start || now >= segment.end || (segment.echo && !online.showEcho) ||
        (track && segment.source && segment.source !== track)) return false;
    if (!segment.words?.length) return true;
    wordIndex = segment.words.findIndex((word, i) => {
      if (now < word.start || now >= word.end) return false;
      // Legacy workers used exactly the next onset or the end of the chunk as the inferred end.
      const inferred = word.end === (segment.words[i + 1]?.start ?? segment.end);
      return !local || !inferred || now < word.start + 0.8;
    });
    return !local || wordIndex >= 0;
  });
  const row = index < 0 ? null : $("transcript").children[index];
  if (state.lastLine !== row) {
    state.lastLine?.classList.remove("active");
    row?.classList.add("active");
    state.lastLine = row;
    if (row && !player.paused && !$("transcript-panel").hidden) {
      row.scrollIntoView({block: "nearest", inline: "nearest"});
    }
  } else if ((state.lastWord?.dataset.word ?? "-1") === String(wordIndex)) {
    return;
  }
  const word = wordIndex < 0 ? null : row?.querySelector('[data-word="' + wordIndex + '"]');
  if (state.lastWord !== word) {
    state.lastWord?.classList.remove("active");
    word?.classList.add("active");
    state.lastWord = word;
  }
}

let playbackFrame = 0;

// followPlayback samples currentTime between coarse timeupdate events, including at faster playback speeds.
function followPlayback() {
  const player = $("audio-player");
  cancelAnimationFrame(playbackFrame);
  highlight();
  if (!player.paused && !player.ended && !player.seeking && player.readyState >= 3 && state.meeting?.segments?.length) {
    playbackFrame = requestAnimationFrame(followPlayback);
  }
}

// record sends only control commands over HTTP; status is shared through the event stream.
async function record(action) {
  stopAudioCheck();
  const options = action === "start" ? {...captureOptions(), live: $("live-enabled").checked} : undefined;
  try { renderMeeting(await api(pathFor() + "/record/" + action, "POST", options)); }
  finally { await refreshList(); }
}

// startJob submits background work and refreshes its durable status.
async function startJob(kind) {
  try {
    await api(pathFor() + "/jobs/" + kind, "POST", kind === "transcription" ?
      {language: $("language").value, diarize: !$("diarize-option").hidden && $("diarize").checked} :
      {template: $("summary-template").value});
  } catch (error) {
    if (kind === "transcription") await refreshASRStatus().catch(() => {});
    throw error;
  }
  await selectMeeting(state.id);
}

// openMeetingDialog uses the same title form for creation and renaming.
function openMeetingDialog(rename = false) {
  state.rename = rename;
  $("meeting-dialog-title").textContent = rename ? "重命名记录" : "新建记录";
  $("meeting-mode-field").hidden = rename;
  if (!rename) $("meeting-mode").value = "meeting";
  $("meeting-title").value = rename ? state.meeting.title : "";
  $("meeting-dialog").showModal();
  notify("");
  $("meeting-title").focus();
}

// openSegment loads the selected line into the safe text editor.
function openSegment(index) {
  state.segment = index;
  const segment = state.meeting.segments[index];
  const transcriptOnly = state.meeting.mode === "transcript";
  $("segment-speaker-label").hidden = $("segment-speaker").hidden = $("segment-rename-label").hidden = transcriptOnly;
  $("segment-speaker").value = segment.speaker || "";
  $("speaker-edit-help").hidden = transcriptOnly;
  $("speaker-names").replaceChildren(...Array.from(new Set(state.meeting.segments.map(s => s.speaker).filter(Boolean)), name => new Option(name, name)));
  $("segment-text").value = segment.text;
  $("segment-rename").checked = false;
  $("segment-dialog").showModal();
  notify("");
}

// openSettings retrieves the current model configuration without exposing keys.
async function openSettings(focusModel = false) {
  const [config, profiles, summaries] = await Promise.all([
    api("/api/settings?credentials=1"), api("/api/asr/profiles"), api("/api/summary/profiles"),
  ]);
  state.asrProfiles = profiles;
  state.summaryProfiles = summaries;
  state.savedModelSettings = config;
  $("default-diarize").checked = Boolean(config.diarize);
  $("settings-watch").checked = Boolean(config.meeting_watch);
  void updateSpeakerModel();
  $("asr-provider").replaceChildren(...profiles.map((profile) => {
    const option = elem("option", profile.name);
    option.value = profile.id;
    return option;
  }));
  $("provider").replaceChildren(...summaries.map((profile) => {
    const option = elem("option", profile.name);
    option.value = profile.id;
    return option;
  }));
  const form = $("settings-form");
  for (const [key, value] of Object.entries(config)) {
    const field = form.elements.namedItem(key);
    if (field) field.value = value;
  }
  const legacy = !summaries.some(profile => profile.id === config.provider);
  $("summary-legacy").hidden = !legacy;
  if (legacy) {
    $("provider").value = "ollama";
    $("llm-url").value = "http://127.0.0.1:11434";
    $("llm-model").value = "qwen3:8b";
  }
  updateASRSettings(false);
  updateSummarySettings(false);
  $("credentials-notice").hidden = Boolean(config.credentials?.can_manage);
  $("after-recording").disabled = !config.credentials?.can_manage;
  describeProcessing();
  delete form.dataset.modelChanged;
  delete form.dataset.appearanceChanged;
  loadAppearance();
  showSettingsSection(focusModel ? "transcription-settings" : "appearance", false);
  $("settings-dialog").showModal();
  if (focusModel) ($("asr-local-model").hidden ? $("asr-provider") : $("asr-local-model")).focus();
  notify("");
}

// updateASRSettings switches between HTTP connection fields and the local model directory.
function updateASRSettings(usePreset) {
  const profile = state.asrProfiles.find((entry) => entry.id === $("asr-provider").value);
  if (!profile) return;
  const local = profile.local;
  $("asr-url").hidden = $("asr-url-label").hidden = local;
  $("asr-url").required = !local;
  $("asr-url").disabled = local;
  $("asr-local-settings").hidden = !local;
  $("asr-model").hidden = local;
  $("asr-model").required = !local;
  $("asr-local-model").hidden = $("asr-local-model").disabled = !local;
  $("asr-model-label").htmlFor = local ? "asr-local-model" : "asr-model";
  if (usePreset) {
    $("asr-url").value = profile.url;
    $("asr-model").value = profile.model;
  }
  if (local) {
    const model = $("asr-model").value;
    $("asr-local-model").value = localModelHelp.has(model) ? model : profile.model;
  }
  updateLocalModelHelp();
  updateKeyField("asr");
}

// updateSummarySettings restores the model and address for the selected service.
function updateSummarySettings(changedProvider) {
  const profile = state.summaryProfiles.find((entry) => entry.id === $("provider").value);
  if (!profile) return;
  const url = $("llm-url");
  const model = $("llm-model");
  const saved = state.savedModelSettings;
  url.hidden = url.disabled = $("llm-url-label").hidden = profile.fixed_endpoint;
  url.required = !profile.fixed_endpoint;
  $("bailian-url-hint").hidden = profile.id !== "bailian";
  if (changedProvider) {
    const restore = saved.provider === profile.id;
    url.value = restore ? saved.llm_url : profile.base_url || "";
    model.value = restore ? saved.llm_model : profile.default_model || "";
  }
  model.placeholder = profile.id === "ark" ? "填写模型 ID 或推理接入点 ID" : "填写模型 ID";
  $("llm-model-refresh").hidden = !saved.credentials?.can_manage;
  resetSummaryModels();
  updateKeyField("llm");
}

function resetSummaryModels() {
  summaryModelsRequest++;
  $("llm-model-refresh").disabled = false;
  $("llm-model-choices").hidden = true;
  $("llm-remote-model").replaceChildren();
  $("llm-model-status").textContent = "";
}

async function refreshSummaryModels() {
  const url = $("llm-url");
  if (!url.disabled && !url.reportValidity()) return;
  const request = ++summaryModelsRequest;
  const refresh = $("llm-model-refresh");
  const status = $("llm-model-status");
  const config = {provider: $("provider").value};
  if (!url.disabled) config.llm_url = url.value.trim();
  const key = $("llm-api-key").value.trim();
  if ($("llm-clear-key").checked) config.llm_api_key = "";
  else if (key) config.llm_api_key = key;
  refresh.disabled = true;
  status.textContent = "正在获取模型列表…";
  try {
    const models = await api("/api/summary/models", "POST", config);
    if (request !== summaryModelsRequest) return;
    const picker = $("llm-remote-model");
    picker.replaceChildren(new Option("选择模型", ""), ...models.map(id => new Option(id, id)));
    const selected = $("llm-model").value;
    picker.value = models.includes(selected) ? selected : "";
    $("llm-model-choices").hidden = models.length === 0;
    status.textContent = models.length ? `已获取 ${models.length} 个模型` : "服务未返回模型，可手动填写模型 ID。";
  } catch (error) {
    if (request === summaryModelsRequest) status.textContent = error.message + "。可手动填写模型 ID。";
  } finally {
    if (request === summaryModelsRequest) refresh.disabled = false;
  }
}

// Show saved status for the current service without putting a stored key into the form.
function updateKeyField(kind) {
  const config = state.savedModelSettings;
  if (!config) return;
  const asr = kind === "asr";
  const provider = $(asr ? "asr-provider" : "provider").value;
  const savedProvider = asr ? config.asr_provider : config.provider;
  const url = $(kind + "-url");
  const normalize = (base) => base.trim().replace(/\/+$/, "");
  const endpoint = url.disabled ? "" : normalize(url.value);
  const savedEndpoint = normalize(config[kind + "_url"]);
  const enabled = Boolean(config.credentials?.can_manage) && provider !== "sherpa";
  const saved = enabled && provider === savedProvider && endpoint === savedEndpoint && config.credentials[kind + "_saved"];
  const field = $(kind + "-key-field");
  const input = $(kind + "-api-key");
  const clear = $(kind + "-clear-key");
  const target = provider + "\n" + endpoint;
  if (field.dataset.target !== target) {
    field.dataset.target = target;
    input.value = "";
    clear.checked = false;
  }
  field.hidden = !enabled;
  $(kind + "-clear-key-label").hidden = !saved;
  input.disabled = !enabled || clear.checked;
  $(kind + "-key-help").textContent = saved ? "已保存。留空保留原密钥。" : provider === "ollama" ? "本机 Ollama 通常可留空。" : "";
}

// updateLocalModelHelp shows model capabilities and checks local availability.
function updateLocalModelHelp() {
  clearTimeout(modelStatusTimer);
  modelStatusRequest++;
  if ($("asr-local-settings").hidden) return;
  const model = $("asr-local-model").value;
  const info = localModelHelp.get(model);
  if (!info) return;
  $("asr-model").value = model;
  $("asr-model-use").textContent = info.scenario;
  $("asr-model-capabilities").textContent = (info.capabilities || "支持按字词定位回听。") + localSpeakerHelp;
  const download = $("asr-model-download");
  download.textContent = "下载 " + info.name + " 模型";
  download.hidden = true;
  $("asr-model-remove").hidden = true;
  $("asr-model-dir").value = "";
  $("asr-model-dir").title = "";
  $("asr-download-status").textContent = "正在检查本机模型…";
  $("asr-download-progress-wrap").hidden = true;
  void refreshLocalModel();
}

// refreshLocalModel starts or monitors installation without blocking the settings form.
async function refreshLocalModel(start = false) {
  const request = ++modelStatusRequest;
  const model = $("asr-local-model").value;
  const download = $("asr-model-download");
  const message = $("asr-download-status");
  if (start) download.disabled = true;
  try {
    const status = await api("/api/asr/models/" + encodeURIComponent(model), start ? "POST" : "GET");
    if (request !== modelStatusRequest) return;
    const downloading = status.state === "downloading";
    const ready = status.state === "ready";
    $("asr-model-dir").value = status.directory;
    $("asr-model-dir").title = status.directory;
    download.hidden = ready;
    download.disabled = downloading;
    $("asr-model-remove").hidden = !status.can_uninstall || downloading;
    if (downloading) renderLocalModelProgress(status);
    else {
      message.textContent = ready ? "模型已就绪。" : status.error || "下载后将自动安装到此位置。";
      if (ready && !status.can_uninstall) {
        message.textContent += state.savedModelSettings.credentials?.can_manage
          ? "此目录由外部管理，请手动管理模型文件。" : "请在运行声记的电脑上卸载。";
      }
      $("asr-download-progress-wrap").hidden = true;
    }
    if (downloading) modelStatusTimer = window.setTimeout(refreshLocalModel, 1000);
  } catch (error) {
    if (request !== modelStatusRequest) return;
    download.hidden = false;
    download.disabled = false;
    message.textContent = error.message;
    $("asr-download-progress-wrap").hidden = true;
  }
}

// confirmModelRemoval removes only the model displayed at the time of confirmation.
function confirmModelRemoval() {
  const model = $("asr-local-model").value;
  const name = localModelHelp.get(model).name;
  confirmRemoval("卸载模型", "将从本机删除「" + name + "」的模型文件。已有录音、转录和纪要会保留。再次使用需重新下载。", async () => {
    await api("/api/asr/models/" + encodeURIComponent(model), "DELETE");
    await refreshLocalModel();
    await refreshASRStatus();
  });
}

// renderLocalModelProgress shows the actual transfer size for the current model asset.
function renderLocalModelProgress({stage, received = 0, total = 0}) {
  const action = stage === "installing" ? "正在安装模型" : stage === "tokens" ? "正在下载词表" : "正在下载模型";
  const message = $("asr-download-status");
  const text = action + "，可关闭此窗口。";
  if (message.textContent !== text) message.textContent = text;

  $("asr-download-progress-wrap").hidden = stage === "installing";
  const progress = $("asr-download-progress");
  const label = $("asr-download-progress-label");
  const size = (bytes) => bytes >= 1024 ** 2 ? (bytes / 1024 ** 2).toFixed(1) + " MiB" : Math.round(bytes / 1024) + " KiB";
  if (total > 0) {
    const percent = Math.min(100, Math.floor(100 * received / total));
    progress.value = percent;
    label.textContent = percent + "% · " + size(received) + " / " + size(total);
  } else {
    progress.removeAttribute("value");
    label.textContent = received > 0 ? "已下载 " + size(received) : "";
  }
}

// onSubmit keeps a dialog in place and reflects its pending save on the submit button.
function onSubmit(id, submit) {
  $(id).addEventListener("submit", (event) => {
    event.preventDefault();
    const form = event.currentTarget;
    const button = event.submitter;
    run(async () => {
      const label = button?.textContent;
      if (button) {
        button.setAttribute("aria-busy", "true");
        button.textContent = "保存中…";
      }
      try { await submit(form); }
      finally {
        if (button) {
          button.removeAttribute("aria-busy");
          button.textContent = label;
        }
      }
    });
  });
}

// importSizeError reports empty and oversized files before uploading them.
function importSizeError(file) {
  if (!file.size) return "文件为空。请确认录制已保存，再选择完整的文件。";
  const video = videoExtension.test(file.name);
  const limit = video ? maxVideoImportBytes : maxAudioImportBytes;
  if (file.size <= limit) return "";
  const bytesPerMiB = 1024 ** 2;
  const size = file.size - limit < bytesPerMiB / 10
    ? file.size.toLocaleString("zh-CN") + " 字节"
    : (file.size / bytesPerMiB).toFixed(1) + " MiB";
  return video
    ? "视频大小为 " + size + "，超过 4 GiB 上限。请剪短视频后重新导入。"
    : "音频大小为 " + size + "，超过 2 GiB 上限。请拆分音频后重新导入。";
}

// canImportFile skips oversized files and keeps videos pending while FFmpeg is unavailable.
function canImportFile({file, sizeError}) {
  return !sizeError && (importFFmpeg === "ready" || !videoExtension.test(file.name));
}

// showImportQueue renders available files, waiting videos and individual errors.
function showImportQueue() {
  const list = $("import-files");
  const count = importQueue.length;
  const available = importQueue.filter(canImportFile);
  const waiting = importQueue.some((entry) => !entry.sizeError && !canImportFile(entry));
  list.replaceChildren(...importQueue.slice(0, maxImportFiles).map((entry) => {
    const error = entry.sizeError || entry.error;
    const item = elem("li", undefined, error ? "import-failure" : undefined);
    item.append(elem("span", entry.file.name));
    const detail = error || (!canImportFile(entry) && (importFFmpegMessages[importFFmpeg] || importFFmpegMessages.unknown));
    if (detail) item.append(elem("small", detail));
    return item;
  }));
  list.hidden = count === 0 || count > maxImportFiles;
  $("import-title-field").hidden = count > 1;
  const submit = $("import-submit");
  const importing = $("import-file").disabled;
  updateImportSubmit();
  submit.setAttribute("aria-busy", String(importing));
  if (waiting && importFFmpeg !== "checking") $("ffmpeg-guide").open = true;
  submit.textContent = importing ? "正在导入…" : waiting && available.length ? "先导入音频" :
    available.some((entry) => entry.error) ? "重试失败文件" : "导入";
}

// updateImportSubmit keeps the current batch choice while explaining unavailable or remote transcription.
function updateImportSubmit() {
  $("import-submit").disabled = state.busy || $("import-file").disabled ||
    importQueue.length > maxImportFiles || !importQueue.some(canImportFile);
  const auto = $("import-auto-transcribe");
  const hint = $("import-transcription-hint");
  auto.disabled = $("import-file").disabled || Boolean(state.asrNeedsModel);
  hint.hidden = !state.asrNeedsModel && !(auto.checked && online.config.asr_provider && online.config.asr_provider !== "sherpa");
  const message = state.asrNeedsModel ? "本机模型尚未就绪，本次只导入文件。" : "自动转录会将音频发送到当前选择的在线转录服务。";
  if (!hint.hidden && hint.textContent !== message) hint.textContent = message;
}

// checkImportTool rechecks the service host and never requests the selected files.
async function checkImportTool() {
  if (ffmpegCheck) return ffmpegCheck;
  const status = $("ffmpeg-status");
  const recheck = $("ffmpeg-recheck");
  importFFmpeg = "checking";
  status.textContent = importFFmpegMessages.checking;
  recheck.disabled = true;
  showImportQueue();
  ffmpegCheck = api("/api/import/capabilities").then((result) => {
    importFFmpeg = result.ffmpeg;
    const windows = result.platform === "windows";
    document.querySelectorAll('[data-ffmpeg-platform="windows"]').forEach((item) => { item.hidden = !windows; });
    document.querySelector('[data-ffmpeg-platform="other"]').hidden = windows;
    $("ffmpeg-download").href = windows ? "https://ffmpeg.org/download.html#build-windows" : "https://ffmpeg.org/download.html";
  }).catch(() => {
    importFFmpeg = "unknown";
  }).finally(() => {
    status.textContent = importFFmpegMessages[importFFmpeg] || importFFmpegMessages.unknown;
    $("ffmpeg-unusable-tip").hidden = importFFmpeg !== "unusable";
    recheck.disabled = false;
    ffmpegCheck = undefined;
    showImportQueue();
  });
  return ffmpegCheck;
}

// openImportDialog clears the previous selection so a new batch starts independently.
function openImportDialog() {
  if ($("import-file").disabled) return;
  $("import-form").reset();
  importQueue = [];
  $("ffmpeg-guide").open = false;
  $("import-progress").textContent = "";
  showImportQueue();
  $("import-dialog").showModal();
  notify("");
  void checkImportTool();
}

// selectImportFiles records up to 20 local files for individual bounded uploads.
function selectImportFiles() {
  importQueue = Array.from($("import-file").files, (file) => ({file, sizeError: importSizeError(file), error: ""}));
  if (importQueue.length > 1) $("import-title").value = "";
  $("import-progress").textContent = importQueue.length ? "已选择 " + importQueue.length + " 个文件" : "";
  showImportQueue();
  notify(importQueue.length > maxImportFiles ? "一次最多选择 20 个文件，请重新选择。" :
    importQueue.some(({sizeError}) => sizeError) ? "有文件无法导入，请查看文件名下方的原因。" : "");
}

// importFailureMessage checks file access and service connectivity when an upload loses its response.
async function importFailureMessage(error, file) {
  if (!(error instanceof TypeError)) return error.message;
  try {
    await file.slice(0, 1).arrayBuffer();
  } catch {
    return "无法读取所选文件。请确认文件已保存且能正常打开，再重新选择。";
  }
  const reachable = await fetch("/api/health", {method: "HEAD", cache: "no-store", signal: AbortSignal.timeout(2500)})
    .then((response) => response.ok).catch(() => false);
  return reachable
    ? "导入时连接中断，未收到导入结果。请先在会议库查看是否已有这条记录，再重试。"
    : "暂时连不上声记。请确认声记仍在运行，连接恢复后再重试。";
}

// importSelectedFiles streams files sequentially and keeps only failed items available for retry.
async function importSelectedFiles() {
  if (!importQueue.length || importQueue.length > maxImportFiles) return;
  const files = importQueue.filter(canImportFile);
  if (!files.length) return;
  const pending = importQueue.filter((entry) => !canImportFile(entry));
  const useTitle = importQueue.length === 1;
  const dialog = $("import-dialog");
  const progress = $("import-progress");
  const fileInput = $("import-file");
  const title = $("import-title");
  const close = $("import-close");
  const mode = $("import-mode");
  const autoTranscribe = $("import-auto-transcribe").checked && !state.asrNeedsModel;
  const failures = [];
  const queueFailures = [];
  let queued = 0;
  let first;
  fileInput.disabled = title.disabled = close.disabled = mode.disabled = true;
  showImportQueue();
  notify("");
  try {
    for (const [index, entry] of files.entries()) {
      progress.textContent = "正在导入 " + (index + 1) + " / " + files.length + " · " + entry.file.name;
      const body = new FormData();
      body.append("mode", mode.value);
      if (useTitle) body.append("title", title.value);
      body.append("audio", entry.file);
      let meeting;
      try {
        meeting = await api("/api/import", "POST", body);
      } catch (error) {
        entry.error = await importFailureMessage(error, entry.file);
        failures.push(entry);
        continue;
      }
      first ??= meeting.id;
      if (autoTranscribe) {
        try {
          await api(pathFor(meeting.id) + "/jobs/transcription", "POST", {language: "auto"});
          queued++;
        } catch (error) {
          queueFailures.push(error.message);
        }
      }
    }
    const processed = files.length - failures.length;
    importQueue = [...pending, ...failures];
    const queueWarning = queueFailures.length ? queueFailures.length + " 条转录未能提交。" + queueFailures[0] : "";
    progress.textContent = "已导入 " + processed + " 个文件" + (autoTranscribe ? " · 已提交 " + queued + " 条转录" : "");
    if (failures.length) {
      notify(failures.length + " 个文件导入失败，请查看文件名下方的原因和处理方法。" + queueWarning);
    } else if (pending.some(({sizeError}) => sizeError)) {
      notify("有文件无法导入，请查看文件名下方的原因。" + queueWarning);
    } else if (!pending.length) {
      dialog.close();
      notify(queueWarning || progress.textContent, queueWarning ? "warning" : "success");
    } else if (queueWarning) {
      notify(queueWarning);
    }
    if (first) {
      state.group = "";
      await selectMeeting(first);
      await refreshList();
      if (!dialog.open) $("title").focus();
    }
  } finally {
    fileInput.disabled = title.disabled = close.disabled = mode.disabled = false;
    showImportQueue();
  }
  if (failures.some(({error}) => error.includes("需要 FFmpeg"))) void checkImportTool();
}

// loadAppInfo fills the build version and official project links from the local service.
function loadAppInfo() {
  if (!appInfoRequest) {
    appInfoRequest = api("/api/about").then((info) => {
      $("about-version").textContent = "当前版本 v" + info.version;
      $("about-version").hidden = false;
      $("sidebar-version-number").textContent = "v" + info.version;
      $("sidebar-version").setAttribute("aria-label", "关于与更新，当前版本 v" + info.version);
      $("sidebar-version").hidden = false;
      for (const link of document.querySelectorAll("[data-app-link]")) {
        link.href = info[link.dataset.appLink];
        link.hidden = false;
      }
      appUpdate.supported = info.update_support;
      appUpdate.currentNotes = info.notes;
      appUpdate.error = "";
      if (info.update_support) void checkAppUpdate();
      else renderAppUpdate();
    }).catch(() => {
      appUpdate.error = "暂时无法读取版本。请确认声记仍在运行。";
      renderAppUpdate();
      appInfoRequest = undefined;
    });
  }
  return appInfoRequest;
}

// openSupportDialog opens help or version information without navigating away from the workspace.
function openSupportDialog(id) {
  const menu = $("help-menu");
  if (menu.open) {
    menu.open = false;
    menu.querySelector("summary").focus();
  }
  $(id).showModal();
  void loadAppInfo();
}

// openUpdateDialog opens the same update screen from the toolbar, help menu or Windows tray.
function openUpdateDialog(manual = false) {
  openSupportDialog("about-dialog");
  renderAppUpdate();
  if (manual) void loadAppInfo().then(() => checkAppUpdate(true));
}

// checkAppUpdate refreshes release information independently of the installer download.
async function checkAppUpdate(manual = false) {
  if (!appUpdate.supported || appUpdate.checking) return;
  appUpdate.checking = true;
  appUpdate.error = "";
  window.clearTimeout(updateTimer);
  renderAppUpdate();
  let delay = 6 * 60 * 60 * 1000;
  try {
    const release = await api(manual ? "/api/update?refresh=1" : "/api/update");
    appUpdate.checked = true;
    appUpdate.release = release.available ? release : null;
  } catch (error) {
    appUpdate.error = error instanceof TypeError ? "无法连接声记服务，请恢复连接后重试。" : error.message;
    delay = 5 * 60 * 1000;
  } finally {
    appUpdate.checking = false;
    renderAppUpdate();
    updateTimer = window.setTimeout(checkAppUpdate, delay);
  }
}

// updateRestartBlocker protects recording and text that is still being edited in the workspace.
function updateRestartBlocker() {
  if (state.recording.state !== "idle") return "请先结束录音，然后重启更新。";
  if (state.noteDrafts.size) return "请先保存正在编辑的笔记，然后重启更新。";
  if (state.busy || document.querySelector("dialog[open]:not(#about-dialog)")) return "请完成当前操作，然后重启更新。";
  if (!state.online || !state.initialized) return "工作台正在连接。连接后可以重启更新。";
  return "";
}

// renderUpdateNotes shows only the matching version's plain text, including when working offline.
function renderUpdateNotes(version) {
  const {release, currentNotes, checking, error} = appUpdate;
  const panel = $("update-notes");
  const notes = version ? release?.notes : currentNotes;
  const stale = version ? version !== release?.version || Boolean(error) : checking;
  panel.hidden = stale || !Array.isArray(notes) || notes.length === 0;
  if (panel.hidden) return;
  $("update-notes-heading").textContent = version ? "本次更新" : "当前版本更新内容";
  const list = panel.querySelector("ul");
  if (list.childElementCount === notes.length && notes.every((note, i) => list.children[i].textContent === note)) return;
  list.replaceChildren(...notes.map((note) => {
    const item = document.createElement("li");
    item.textContent = note;
    return item;
  }));
}

// renderAppUpdate keeps the main action, progress and release link aligned with the updater state.
function renderAppUpdate() {
  const {release, native, checked, checking, supported, error, pending} = appUpdate;
  const canInstall = Boolean(native?.can_install);
  const phase = native?.phase || "idle";
  const downloading = pending || phase === "downloading";
  const installing = phase === "installing";
  const ready = phase === "ready";
  const blocker = ready ? updateRestartBlocker() : "";
  const version = native?.version || release?.version;
  const announcement = version ? "发现新版本 v" + version : "";
  $("update-notice").hidden = !announcement;
  $("help-update").hidden = !announcement;
  $("version-dot").hidden = !announcement;
  $("sidebar-version").title = announcement || "关于与更新";
  if ($("update-announcement").textContent !== announcement) $("update-announcement").textContent = announcement;

  const install = $("install-update");
  install.hidden = !canInstall || (!release && !ready) || downloading || installing;
  install.disabled = Boolean(blocker);
  install.textContent = ready ? "重启并更新" : phase === "failed" ? "重试更新" : "立即更新";

  const check = $("check-update");
  check.hidden = !supported || downloading || ready || installing || (canInstall && Boolean(release));
  check.disabled = checking;
  const releaseLink = $("update-release");
  releaseLink.hidden = !release;
  releaseLink.textContent = canInstall ? "完整发布说明" : "前往发布页下载";
  releaseLink.classList.toggle("primary", !canInstall);
  releaseLink.classList.toggle("quiet", canInstall);
  if (release) releaseLink.href = release.release_url;

  const status = $("update-status");
  let message = error;
  if (installing) message = "正在安装更新，安装完成后声记会重新打开。";
  else if (downloading) message = "正在下载并校验更新。";
  else if (ready) message = native.error || blocker || "更新已准备好，可以重启安装。";
  else if (phase === "failed") message = native.error;
  else if (checking) message = "正在检查更新…";
  else if (!message && release) message = announcement + (canInstall ? "，安装后会自动重启。" : "。可前往发布页下载安装包。");
  else if (!message && checked) message = "当前没有可用更新。";
  else if (!message) message = supported ? "可以手动检查更新。" : "请在版本历史中查看可用版本。";
  const detail = $("update-error");
  const technical = /^GitHub 返回 HTTP \d{3}$/.test(message);
  detail.hidden = !technical;
  if (!technical) detail.open = false;
  detail.querySelector("p").textContent = technical ? message : "";
  if (technical) message = "暂时无法检查更新。请稍后重试，或打开「版本历史」手动下载。";
  if (status.textContent !== message) status.textContent = message;
  status.dataset.tone = native?.error || error ? "error" : "";
  renderUpdateNotes(version);

  $("update-progress-wrap").hidden = !downloading;
  const progress = $("update-progress");
  if (native?.total && phase === "downloading") {
    const percent = Math.floor(100 * (native.received || 0) / native.total);
    progress.value = percent;
    $("update-progress-label").textContent = percent + "%";
  } else {
    progress.removeAttribute("value");
    $("update-progress-label").textContent = "";
  }
}

// receiveDesktopUpdate receives WebView2 snapshots and installs a confirmed update when work is saved.
function receiveDesktopUpdate(snapshot) {
  if (snapshot.revision < (appUpdate.native?.revision ?? -1)) return;
  appUpdate.native = snapshot;
  appUpdate.pending = false;
  if (snapshot.phase === "ready" && appUpdate.restart) {
    appUpdate.restart = false;
    if (!updateRestartBlocker()) window.chrome.webview.postMessage("shengji:update:install");
  } else if (snapshot.phase === "failed") {
    appUpdate.restart = false;
  }
  renderAppUpdate();
}

// startDesktopUpdate requests a download or restarts into an already verified update.
function startDesktopUpdate() {
  const native = appUpdate.native;
  if (!native?.can_install) return;
  if (native.phase === "ready") {
    if (!updateRestartBlocker()) window.chrome.webview.postMessage("shengji:update:install");
    return;
  }
  appUpdate.pending = appUpdate.restart = true;
  window.chrome.webview.postMessage("shengji:update:download");
  renderAppUpdate();
}

// connectDesktopUpdates lets Wails flush host callbacks for the HTTP-served workspace.
function connectDesktopUpdates() {
  const webview = window.chrome?.webview;
  if (!webview) return;
  webview.postMessage("wails:runtime:ready");
  webview.postMessage("shengji:shortcut:status");
  webview.postMessage("shengji:update:status");
}

// toggleSidebar makes room for text in wide windows independently of the mobile library menu.
function toggleSidebar() {
  const collapsed = document.querySelector(".workspace").toggleAttribute("data-sidebar-collapsed");
  const button = $("sidebar-toggle");
  button.setAttribute("aria-expanded", String(!collapsed));
  button.title = collapsed ? "展开会议库" : "收起会议库";
  button.setAttribute("aria-label", button.title);
}

// syncToolbarInset keeps keyboard focus clear of the actual pinned player and wrapped actions.
function syncToolbarInset() {
  const toolbar = document.querySelector(".meeting-toolbar");
  const height = getComputedStyle(toolbar).position === "sticky" ? toolbar.offsetHeight : 0;
  $("workspace-content").style.setProperty("--toolbar-height", (height + 4) + "px");
  $("workspace-content").style.scrollPaddingBlockStart = "var(--toolbar-height)";
}

// wireEvents binds the shared browser UI to the local Go API.
function wireEvents() {
  wireLibrary();
  wireOnline();
  wireFontSettings();
  wireWorkspace();
  wirePlayer();
  new ResizeObserver(syncToolbarInset).observe(document.querySelector(".meeting-toolbar"));
  window.addEventListener("resize", syncToolbarInset);
  $("new-button").onclick = $("empty-new").onclick = () => openMeetingDialog();
  $("edit-title").onclick = () => { $("meeting-menu").open = false; openMeetingDialog(true); };
  $("library-toggle").onclick = (event) => setLibraryOpen(event.currentTarget.getAttribute("aria-expanded") !== "true");
  $("sidebar-toggle").onclick = toggleSidebar;
  document.addEventListener("pointerdown", (event) => {
    const toggle = $("library-toggle");
    if (toggle.getAttribute("aria-expanded") === "true" && !event.target.closest(".library, #library-menu, #group-dialog, #confirm-dialog")) setLibraryOpen(false);
  });
  document.querySelector(".library").addEventListener("keydown", (event) => {
    const toggle = $("library-toggle");
    if (event.key !== "Escape" || toggle.getAttribute("aria-expanded") !== "true") return;
    setLibraryOpen(false);
    toggle.focus();
  });
  $("recording-badge").onclick = () => run(returnToRecording);
  for (const menu of document.querySelectorAll(".meeting-menu")) {
    document.addEventListener("pointerdown", (event) => {
      if (!menu.contains(event.target)) menu.open = false;
    });
    menu.addEventListener("keydown", (event) => {
      if (event.key !== "Escape" || !menu.open) return;
      menu.open = false;
      menu.querySelector("summary").focus();
    });
  }
  $("help-button").onclick = () => openSupportDialog("help-dialog");
  $("about-button").onclick = $("view-update").onclick = $("sidebar-version").onclick = () => openUpdateDialog();
  $("check-update").onclick = () => checkAppUpdate(true);
  $("install-update").onclick = startDesktopUpdate;
  $("import-button").onclick = $("empty-import").onclick = openImportDialog;
  $("import-file").onchange = selectImportFiles;
  $("import-auto-transcribe").onchange = updateImportSubmit;
  $("ffmpeg-recheck").onclick = checkImportTool;
  $("import-dialog").addEventListener("cancel", (event) => {
    if ($("import-file").disabled) event.preventDefault();
  });
  $("settings-button").onclick = () => run(openSettings);

  $("transcribe-settings").onclick = () => run(() => openSettings(true));
  $("asr-provider").onchange = () => updateASRSettings(true);
  $("asr-local-model").onchange = updateLocalModelHelp;
  $("asr-model-download").onclick = () => void refreshLocalModel(true);
  $("asr-model-remove").onclick = confirmModelRemoval;
  $("provider").onchange = () => updateSummarySettings(true);
  $("llm-model-refresh").onclick = () => void refreshSummaryModels();
  $("llm-remote-model").onchange = (event) => {
    if (event.target.value) $("llm-model").value = event.target.value;
  };
  $("llm-model").oninput = () => {
    const picker = $("llm-remote-model");
    if (picker.value !== $("llm-model").value) picker.value = "";
  };
  $("llm-api-key").oninput = resetSummaryModels;
  for (const kind of ["asr", "llm"]) {
    $(kind + "-url").oninput = $(kind + "-clear-key").onchange = () => {
      updateKeyField(kind);
      if (kind === "llm") resetSummaryModels();
    };
  }
  $("settings-dialog").addEventListener("close", () => {
    clearTimeout(modelStatusTimer);
    modelStatusRequest++;
    resetSummaryModels();
    for (const kind of ["asr", "llm"]) {
      $(kind + "-api-key").value = "";
      $(kind + "-clear-key").checked = false;
    }
  });
  $("more-button").onclick = () => run(async () => { state.page++; await refreshList(true); });
  let searchTimer;
  $("search").oninput = () => {
    state.query = $("search").value;
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => refreshList().catch((error) => notify(error.message)), 200);
  };
  for (const button of document.querySelectorAll("[data-close]")) {
    button.onclick = () => button.closest("dialog").close();
  }
  for (const panel of panelNames) $(panel + "-tab").onclick = () => showPanel(panel);
  document.querySelector(".tabs").addEventListener("keydown", navigatePanels);
  $("start-button").onclick = () => run(() => record("start"));
  $("pause-button").onclick = () => run(() => record(state.recording.state === "paused" ? "resume" : "pause"));
  $("stop-button").onclick = () => run(() => record("stop"));
  for (const event of ["playing", "pause", "ended", "timeupdate", "seeking", "seeked", "emptied"]) {
    $("audio-player").addEventListener(event, followPlayback);
  }
  $("audio-player").addEventListener("loadedmetadata", recordAudioDuration);
  $("transcribe-button").onclick = () => {
    if (!state.meeting.segments?.length) return run(() => startJob("transcription"));
    const id = state.id;
    const draft = state.meeting.live_count && !state.meeting.transcription_source;
    const message = draft ? "转录成功后会替换当前校对内容并清空已有纪要。实时初稿仍可单独查看。" :
      "成功后将替换原文、已校对的发言人和 AI 纪要。录音、笔记和重点会保留。";
    const options = $("retranscribe-options");
    options.hidden = false;
    options.append($("language"), $("speaker-options"));
    $("confirm-dialog").addEventListener("close", () => {
      options.hidden = true;
      $("language-slot").append($("language"));
      $("speaker-slot").append($("speaker-options"));
    }, {once: true});
    confirmRemoval(draft ? "生成正式原文" : "重新转录", message, async () => {
      if (id === state.id) await startJob("transcription");
    });
    $("confirm-action").textContent = draft ? "生成正式原文" : "确认重新转录";
  };
  $("summary-button").onclick = () => run(() => startJob("summary"));
  $("notes").oninput = () => {
    const notes = $("notes").value;
    if (notes === state.meeting?.notes) state.noteDrafts.delete(state.id);
    else state.noteDrafts.set(state.id, notes);
    renderControls();
  };
  $("save-notes").onclick = () => run(async () => {
    const id = state.id;
    const notes = $("notes").value;
    const meeting = await api(pathFor(id), "PATCH", {notes});
    if (state.noteDrafts.get(id) === notes) state.noteDrafts.delete(id);
    if (state.id === id) renderMeeting(meeting);
    notify("笔记已保存", "success");
  });
  for (const button of document.querySelectorAll("[data-export]")) {
    button.onclick = () => {
      const menu = button.closest("details");
      const query = new URLSearchParams({format: button.dataset.export});
      const part = button.closest("[data-export-part]")?.dataset.exportPart;
      if (part) query.set("part", part);
      const link = elem("a");
      link.href = pathFor() + "/export?" + query;
      link.download = "";
      link.click();
      menu.open = false;
      menu.querySelector("summary").focus();
    };
  }
  $("download-audio").onclick = () => {
    $("export-menu").open = false;
    $("export-menu").querySelector("summary").focus();
  };
  $("delete-button").onclick = () => {
    $("meeting-menu").open = false;
    confirmMeetingRemoval(state.meeting);
  };
  onSubmit("meeting-form", async () => {
    const details = {title: $("meeting-title").value};
    if (!state.rename) details.mode = $("meeting-mode").value;
    const result = await api(state.rename ? pathFor() : "/api/meetings", state.rename ? "PATCH" : "POST", details);
    $("meeting-dialog").close();
    if (!state.rename) state.group = "";
    await selectMeeting(result.id);
    await refreshList();
    if (!state.rename) $("title").focus();
  });
  $("import-form").addEventListener("submit", (event) => {
    event.preventDefault();
    run(importSelectedFiles, true);
  });
  onSubmit("segment-form", async () => {
    const edit = {text: $("segment-text").value};
    if (state.meeting.mode !== "transcript") {
      edit.speaker = $("segment-speaker").value;
      edit.rename_speaker = $("segment-rename").checked;
    }
    const meeting = await api(pathFor() + "/segments/" + state.segment, "PATCH", edit);
    $("segment-dialog").close();
    renderMeeting(meeting);
  });
  onSubmit("settings-form", async (form) => {
    if (form.dataset.appearanceChanged) {
      saveAppearance();
      delete form.dataset.appearanceChanged;
    }
    if (!form.dataset.modelChanged) {
      $("settings-dialog").close();
      return;
    }
    const config = Object.fromEntries(new FormData(form));
    const previous = state.savedModelSettings;
    config.meeting_watch = $("settings-watch").checked;
    config.diarize = $("default-diarize").checked;
    if (config.asr_provider === "sherpa" && config.asr_model === previous.asr_model) {
      config.asr_model_dir = previous.asr_model_dir;
    }
    for (const kind of ["asr", "llm"]) {
      const key = kind + "_api_key";
      if ($(kind + "-clear-key").checked) config[key] = "";
      else if (!config[key]?.trim()) delete config[key];
    }
    const saved = await api("/api/settings", "PUT", config);
    renderASRStatus(saved);
    $("settings-dialog").close();
    notify("模型设置已保存", "success");
  });
}

if (isCompanion) {
  startCompanion();
} else {
  wireEvents();
  connectDesktopUpdates();
  connect();
  window.setInterval(() => {
    if (state.transcriptionTasks.get(state.id)?.state === "running") renderTranscriptionTask();
  }, 1000);
  run(refreshCurrent, true);
  void loadAppInfo();
}
