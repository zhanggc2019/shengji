"use strict";

const fontEditor = {families: [], draft: "", notice: "", timer: 0, request: 0};

// fontLabel preserves the system family name while making common Chinese fonts easy to recognize.
function fontLabel(name) {
  if (!name) return "默认字体";
  const alias = fontAliases.get(name);
  return alias ? alias + " · " + name : name;
}

// previewFont changes only the sample until the user explicitly saves the selection.
function previewFont() {
  const list = $("font-family");
  $("font-save").disabled = list.selectedIndex < 0;
  if (list.selectedIndex >= 0) fontEditor.draft = list.value;
  $("font-preview").style.fontFamily = uiFontStack(fontEditor.draft);
}

// filterFonts keeps the list keyboard accessible and selects the current family when it matches.
function filterFonts() {
  const query = $("font-search").value.trim().toLowerCase();
  const names = ["", ...fontEditor.families].filter(name => fontLabel(name).toLowerCase().includes(query));
  const list = $("font-family");
  list.replaceChildren(...names.map(name => new Option(fontLabel(name), name)));
  list.selectedIndex = Math.max(0, names.indexOf(fontEditor.draft));
  $("font-status").textContent = fontEditor.notice || (!names.length ? "没有匹配的字体，请换个关键词。" :
    query ? "找到 " + names.length + " 项" : "本机可用字体 " + fontEditor.families.length + " 款");
  previewFont();
}

// receiveSystemFonts handles the desktop reply or the current browser's permission-scoped results.
function receiveSystemFonts(families, notice = "") {
  if (!$("font-dialog").open) return;
  clearTimeout(fontEditor.timer);
  const names = new Set((families || []).filter(name => name && !name.startsWith("@")));
  fontEditor.notice = notice || (names.size ? "" : "未读取到系统字体，请重新打开字体设置。");
  $("font-search").disabled = !names.size;
  if (fontEditor.draft && !names.has(fontEditor.draft) && names.size) {
    fontEditor.notice = "原字体在本机不可用，已回退到默认字体。";
  }
  // Keep a saved family selectable even if this browser declined to share the list.
  if (!names.size && fontEditor.draft) names.add(fontEditor.draft);
  const collator = new Intl.Collator("zh-CN", {numeric: true});
  fontEditor.families = Array.from(names).sort((a, b) => collator.compare(fontLabel(a), fontLabel(b)));
  filterFonts();
}

// openFontSettings requests font names only after the user opens the editor, never from a remote server.
async function openFontSettings() {
  const menu = $("display-menu");
  if (menu.open) {
    menu.open = false;
    menu.querySelector("summary").focus();
  }
  const nested = $("settings-dialog").open;
  fontEditor.draft = nested ? $("appearance-font").value : preferredFontFamily();
  $("font-save").textContent = nested ? "选用" : "保存";
  fontEditor.families = [];
  fontEditor.notice = "正在读取系统字体…";
  $("font-error").hidden = true;
  $("font-search").value = "";
  $("font-search").disabled = false;
  $("font-dialog").showModal();
  $("font-family").replaceChildren(new Option(fontLabel(fontEditor.draft), fontEditor.draft));
  $("font-preview").style.fontFamily = uiFontStack(fontEditor.draft);
  $("font-status").textContent = fontEditor.notice;
  $("font-save").disabled = true;
  if (desktopBridge) {
    fontEditor.timer = setTimeout(() => receiveSystemFonts([]), 5000);
    desktopBridge.postMessage("shengji:fonts:list");
    return;
  }
  if (!window.queryLocalFonts) {
    receiveSystemFonts([], "此浏览器无法读取字体。请使用桌面版，或用 Edge、Chrome 从本机地址打开。");
    return;
  }
  const request = ++fontEditor.request;
  const permissionHint = "请在浏览器的站点权限中允许访问本地字体，然后重新打开字体设置。";
  try {
    const fonts = await window.queryLocalFonts();
    if (request === fontEditor.request) receiveSystemFonts(fonts.map(font => font.family), fonts.length ? "" : permissionHint);
  } catch {
    if (request === fontEditor.request) receiveSystemFonts([], permissionHint);
  }
}

// saveFontFamily stores a local display preference separately from the meeting library's model settings.
function saveFontFamily(event) {
  event.preventDefault();
  if ($("font-save").disabled) return;
  if ($("settings-dialog").open) {
    $("appearance-font").value = fontEditor.draft;
    $("settings-form").dataset.appearanceChanged = "true";
    previewAppearance();
    $("font-dialog").close();
    return;
  }
  try {
    if (fontEditor.draft) localStorage.setItem(fontFamilyKey, fontEditor.draft);
    else localStorage.removeItem(fontFamilyKey);
  } catch {
    $("font-error").textContent = "无法保存字体，请检查本地存储权限。";
    $("font-error").hidden = false;
    return;
  }
  applyFontFamily(fontEditor.draft);
  $("font-dialog").close();
}

// wireFontSettings exposes the same editor from the settings footer and the Aa display menu.
function wireFontSettings() {
  for (const button of document.querySelectorAll("[data-fonts]")) button.onclick = openFontSettings;
  $("font-search").oninput = filterFonts;
  $("font-family").onchange = previewFont;
  $("font-reset").onclick = () => {
    fontEditor.draft = "";
    $("font-search").value = "";
    filterFonts();
  };
  $("font-form").onsubmit = saveFontFamily;
  $("font-dialog").onclose = () => clearTimeout(fontEditor.timer);
}
