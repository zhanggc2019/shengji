"use strict";

const contextKey = "shengji.contextCollapsed";
const contextWidth = matchMedia("(min-width: 1550px)");

// showSettingsSection keeps all model drafts in one form while displaying a single category.
function showSettingsSection(id, focus = true) {
  const form = $("settings-form");
  for (const section of form.querySelectorAll(".settings-content > fieldset")) section.hidden = section.id !== id;
  for (const button of form.querySelectorAll("[data-settings-target]")) {
    button.setAttribute("aria-pressed", String(button.dataset.settingsTarget === id));
  }
  form.querySelector(".settings-content").scrollTop = 0;
  if (focus) $(id).querySelector("select:enabled:not([hidden]),input:enabled:not([hidden]),button:enabled")?.focus();
}

// previewAppearance uses the same type scale and density as the transcript without saving changes.
function previewAppearance() {
  const sample = $("reading-preview");
  sample.dataset.density = $("appearance-density").value;
  sample.dataset.theme = $("appearance-theme").value;
  sample.style.setProperty("--reading-size", $("appearance-size").value + "px");
  sample.style.fontFamily = uiFontStack($("appearance-font").value);
  $("appearance-font").firstElementChild.textContent = fontLabel($("appearance-font").value);
}

// loadAppearance opens with the current preferences or prepares the defaults for preview.
function loadAppearance(reset = false) {
  $("appearance-density").value = reset ? "comfort" : document.documentElement.dataset.density;
  $("appearance-size").value = reset ? "16" : document.querySelector('[name="reading-size"]:checked').value;
  $("appearance-theme").value = reset ? "light" : document.documentElement.dataset.theme;
  $("appearance-font").value = reset ? "" : preferredFontFamily();
  previewAppearance();
}

// saveAppearance stores only local choices so another client keeps its own reading preferences.
function saveAppearance() {
  const font = $("appearance-font").value;
  try {
    localStorage.setItem(themeKey, $("appearance-theme").value);
    localStorage.setItem(readingSizeKey, $("appearance-size").value);
    localStorage.setItem(densityKey, $("appearance-density").value);
    if (font) localStorage.setItem(fontFamilyKey, font);
    else localStorage.removeItem(fontFamilyKey);
  } catch { throw new Error("无法保存外观，请检查本地存储权限。"); }
  restoreDisplayPreferences();
}

// updateMeetingStatus moves successful jobs to the date line and leaves errors next to their actions.
function updateMeetingStatus() {
  const job = !$("transcript-panel").hidden ? "transcription" : !$("summary-panel").hidden ? "summary" : "";
  const completed = job && state.meeting?.jobs?.find(item => item.kind === job)?.state === "completed";
  $("meeting-status").textContent = completed ? " · " + (job === "summary" ? "纪要已完成" : "转录已完成") : "";
}

// renderReadingContext extracts plain text from the rendered summary, never duplicating its interactive markup.
function renderReadingContext() {
  const source = $("summary");
  const summary = $("context-summary");
  const available = Boolean(state.meeting?.summary?.trim() || state.meeting?.summary_html);
  summary.hidden = !available;
  const excerpt = $("context-excerpt");
  excerpt.replaceChildren();
  if (available) {
    const blocks = source.querySelectorAll(":scope > p, :scope > ul > li, :scope > ol > li");
    for (const item of Array.from(blocks).slice(0, 3)) excerpt.append(elem("p", item.textContent.trim().slice(0, 240)));
    if (!excerpt.children.length) excerpt.textContent = source.textContent.trim().slice(0, 240);
  }
  updateReadingContext();
}

// updateReadingContext keeps bookmarks available inline whenever the reading rail is closed.
function updateReadingContext() {
  const toggle = $("context-toggle");
  const rail = $("reading-context");
  const markers = $("markers");
  toggle.hidden = !contextWidth.matches || $("transcript-panel").hidden || !$("captions").hidden ||
    !state.meeting?.segments?.length || (markers.hidden && $("context-summary").hidden);
  const open = !toggle.hidden && !toggle.hasAttribute("data-collapsed");
  toggle.setAttribute("aria-expanded", String(open));
  toggle.title = open ? "收起重点与纪要" : "展开重点与纪要";
  toggle.setAttribute("aria-label", toggle.title);
  rail.hidden = !open;
  const parent = open ? rail : $("inline-marks");
  if (markers.parentNode !== parent) parent.prepend(markers);
}

// wireWorkspace connects desktop and narrow-window navigation to shared controls.
function wireWorkspace() {
  const form = $("settings-form");
  for (const button of form.querySelectorAll("[data-settings-target]")) {
    button.onclick = () => showSettingsSection(button.dataset.settingsTarget);
  }
  $("settings-about").onclick = () => openUpdateDialog();
  $("appearance").onchange = previewAppearance;
  $("appearance-reset").onclick = () => {
    loadAppearance(true);
    form.dataset.appearanceChanged = "true";
  };
  form.addEventListener("input", event => {
    if (!event.target.closest("#appearance")) form.dataset.modelChanged = "true";
  });
  form.addEventListener("change", event => {
    form.dataset[event.target.closest("#appearance") ? "appearanceChanged" : "modelChanged"] = "true";
  });
  form.addEventListener("invalid", () => {
    const field = form.querySelector("input:invalid,select:invalid");
    if (field) showSettingsSection(field.closest("fieldset").id, false);
  }, true);
  const toggle = $("context-toggle");
  try { toggle.toggleAttribute("data-collapsed", localStorage.getItem(contextKey) === "1"); } catch {}
  toggle.onclick = () => {
    const closed = toggle.toggleAttribute("data-collapsed");
    try { localStorage.setItem(contextKey, closed ? "1" : "0"); } catch {}
    updateReadingContext();
  };
  contextWidth.addEventListener("change", updateReadingContext);
  $("open-summary").onclick = () => {
    showPanel("summary");
    $("summary-tab").focus();
  };
}
