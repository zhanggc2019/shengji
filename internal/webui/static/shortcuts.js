"use strict";

const shortcutStorage = "shengji.liveShortcut";
const defaultShortcut = {keys: "Ctrl+Alt+R", scope: desktopBridge ? "global" : "window"};
const shortcutKeys = [..."ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", ...Array.from({length: 11}, (_, i) => "F" + (i + 1))];
let liveShortcut = null, shortcutTimeout = 0;

// shortcutError keeps validation feedback inside the editor even when model settings are open behind it.
function shortcutError(message) {
  $("shortcut-error").textContent = message;
  $("shortcut-error").hidden = !message;
}

// renderShortcut updates the key hint, accessible accelerator and help from the last successful binding.
function renderShortcut(config) {
  liveShortcut = config;
  const button = $("quick-live-start");
  const available = config.scope === "window" || (config.scope === "global" && config.registered);
  const hint = button.querySelector("kbd");
  hint.hidden = !available;
  hint.textContent = available ? config.keys : "";
  if (available) button.setAttribute("aria-keyshortcuts", config.keys.replace("Ctrl", "Control"));
  else button.removeAttribute("aria-keyshortcuts");
  const scope = config.scope === "global" ? "在托盘运行时也能使用" : "仅当前窗口可用";
  $("quick-live-scope").textContent = config.warning || (available ?
    "快捷键 " + config.keys + " " + scope + "，录音中再次按下可返回当前记录。" : "快捷键已关闭。");
  describeSources();
}

// restoreBrowserShortcut reads the current browser's preference without controlling the host's global key.
function restoreBrowserShortcut() {
  let config;
  try { config = JSON.parse(localStorage.getItem(shortcutStorage)); } catch {}
  const [modifiers, key] = splitShortcut(config?.keys);
  const supported = Array.from($("shortcut-modifiers").options).some(option => option.value === modifiers);
  renderShortcut(supported && shortcutKeys.includes(key) && ["window", "off"].includes(config.scope) ? config : defaultShortcut);
}

// splitShortcut separates the modifier prefix from the final physical key.
function splitShortcut(keys) {
  const text = typeof keys === "string" ? keys : "";
  const last = text.lastIndexOf("+");
  return [text.slice(0, last), text.slice(last + 1)];
}

// updateShortcutDraft explains the selected scope before the user commits a change.
function updateShortcutDraft() {
  const scope = $("shortcut-scope").value;
  $("shortcut-info").textContent = {
    global: "保存时检查 Windows 快捷键占用情况。全局快捷键可直接开始录音。",
    window: desktopBridge ? "仅主窗口在前台时响应，切到其他应用后不会启动录音。" : "保存在当前浏览器中。浏览器或系统已占用的组合可能无法使用。",
    off: "仍可点击顶部「实时转录」启动。重新启用后可沿用当前组合。",
  }[scope];
  shortcutError("");
}

// fillShortcutEditor sets the draft independently of the running shortcut.
function fillShortcutEditor(config) {
  const [modifiers, key] = splitShortcut(config.keys);
  $("shortcut-modifiers").value = modifiers;
  $("shortcut-key").value = key;
  $("shortcut-scope").value = config.scope;
  updateShortcutDraft();
  if (config.warning) shortcutError(config.warning);
}

// setShortcutPending prevents simultaneous save requests while Windows is registering the replacement.
function setShortcutPending(pending) {
  for (const field of $("shortcut-form").elements) field.disabled = pending;
  $("shortcut-save").textContent = pending ? "保存中…" : "保存";
}

// receiveShortcutSettings reflects the native registration result without losing a rejected draft.
function receiveShortcutSettings(config) {
  renderShortcut(config);
  if (!config.saving) return;
  clearTimeout(shortcutTimeout);
  shortcutTimeout = 0;
  setShortcutPending(false);
  if (config.error || config.warning) {
    shortcutError(config.error || config.warning);
    return;
  }
  $("shortcut-dialog").close();
}

// saveShortcut persists browser preferences locally or waits for the desktop host's conflict check.
function saveShortcut(event) {
  event.preventDefault();
  const keys = $("shortcut-modifiers").value + "+" + $("shortcut-key").value;
  const config = {keys, scope: $("shortcut-scope").value};
  if (!desktopBridge) {
    try { localStorage.setItem(shortcutStorage, JSON.stringify(config)); }
    catch { return shortcutError("浏览器无法保存设置，请检查此站点的存储权限。"); }
    renderShortcut(config);
    $("shortcut-dialog").close();
    return;
  }
  setShortcutPending(true);
  shortcutTimeout = setTimeout(() => {
    shortcutTimeout = 0;
    setShortcutPending(false);
    shortcutError("尚未收到桌面端确认，请重试。");
    desktopBridge.postMessage("shengji:shortcut:status");
  }, 5000);
  desktopBridge.postMessage("shengji:shortcut:save:" + JSON.stringify(config));
}

// handleShortcutKey captures a draft in the dialog and otherwise handles only window-scoped shortcuts.
function handleShortcutKey(event) {
  if (event.defaultPrevented || event.isComposing || event.metaKey || event.getModifierState("AltGraph")) return;
  const modifiers = [event.ctrlKey && "Ctrl", event.altKey && "Alt", event.shiftKey && "Shift"].filter(Boolean);
  const key = event.code.replace(/^(Key|Digit)/, "");
  if (modifiers.length < 2 || !shortcutKeys.includes(key)) return;
  const prefix = modifiers.join("+");
  if ($("shortcut-dialog").open) {
    event.preventDefault();
    if (shortcutTimeout || event.repeat) return;
    $("shortcut-modifiers").value = prefix;
    $("shortcut-key").value = key;
    updateShortcutDraft();
  } else if (liveShortcut?.scope === "window" && liveShortcut.keys === prefix + "+" + key) {
    event.preventDefault();
    if (!event.repeat) triggerQuickLive();
  }
}

// wireShortcuts exposes the editor from both settings and help and syncs same-origin browser tabs.
function wireShortcuts() {
  $("shortcut-key").replaceChildren(...shortcutKeys.map(key => new Option(key, key)));
  if (!desktopBridge) {
    $("shortcut-scope").querySelector('[value="global"]').remove();
    restoreBrowserShortcut();
    window.addEventListener("storage", event => {
      if (!event.key || event.key === shortcutStorage) restoreBrowserShortcut();
    });
  }
  for (const button of document.querySelectorAll("[data-shortcuts]")) {
    button.onclick = () => {
      fillShortcutEditor(liveShortcut || defaultShortcut);
      openSupportDialog("shortcut-dialog");
    };
  }
  $("shortcut-form").onchange = updateShortcutDraft;
  $("shortcut-reset").onclick = () => fillShortcutEditor(defaultShortcut);
  $("shortcut-form").onsubmit = saveShortcut;
  $("shortcut-dialog").oncancel = event => { if (shortcutTimeout) event.preventDefault(); };
  document.addEventListener("keydown", handleShortcutKey);
}
