"use strict";

const themeKey = "shengji.theme";
const densityKey = "shengji.transcriptDensity";
const readingSizeKey = "shengji.readingSize";
const fontFamilyKey = "shengji.fontFamily";
// Labels for installed families that the browser may identify by an English name.
const fontAliases = new Map([
  ["Microsoft YaHei", "微软雅黑"], ["Microsoft YaHei UI", "微软雅黑 UI"], ["SimSun", "宋体"],
  ["NSimSun", "新宋体"], ["SimHei", "黑体"], ["KaiTi", "楷体"], ["FangSong", "仿宋"], ["DengXian", "等线"],
]);
const forcedColors = matchMedia("(forced-colors: active)");
const isCompanion = new URLSearchParams(location.search).get("overlay") === "1";
if (isCompanion) document.documentElement.classList.add("overlay-page");

// preferredTheme starts both clients in light mode and respects an explicit dark preference.
function preferredTheme() {
  try { return localStorage.getItem(themeKey) === "dark" ? "dark" : "light"; }
  catch { return "light"; }
}

// syncWindowTheme mirrors the workspace in the native title bar while respecting high contrast.
function syncWindowTheme() {
  const theme = forcedColors.matches ? "contrast" : document.documentElement.dataset.theme;
  window.chrome?.webview?.postMessage("shengji:theme:" + theme);
}

// applyTheme updates the document and the accessible label for the next available theme.
function applyTheme(theme) {
  const dark = theme === "dark";
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  document.querySelector('meta[name="theme-color"]').content = dark ? "#202024" : "#ffffff";
  const button = document.getElementById("theme-toggle");
  if (!button) return;
  const label = dark ? "切换到浅色主题" : "切换到深色主题";
  button.setAttribute("aria-label", label);
  button.setAttribute("aria-pressed", String(dark));
  button.title = label;
  syncWindowTheme();
}

// toggleTheme stores the current choice in the browser or WebView profile.
function toggleTheme() {
  const theme = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
  try {
    localStorage.setItem(themeKey, theme);
  } catch {}
  applyTheme(theme);
}

// applyReadingSize scales long text without changing the surrounding controls.
function applyReadingSize(size) {
  const value = ["14", "16", "18", "20"].includes(size) ? size : "16";
  document.documentElement.style.setProperty("--reading-size", value + "px");
  const choice = document.querySelector('input[name="reading-size"][value="' + value + '"]');
  if (choice) choice.checked = true;
}

// applyDensity keeps the original layout available without changing reading size or exports.
function applyDensity(value) {
  const density = ["loose", "comfort", "compact"].includes(value) ? value : "comfort";
  document.documentElement.dataset.density = density;
  const choice = document.querySelector('input[name="density"][value="' + density + '"]');
  if (choice) choice.checked = true;
}

// preferredFontFamily reads the preference from this WebView or browser profile only.
function preferredFontFamily() {
  try { return localStorage.getItem(fontFamilyKey) || ""; }
  catch { return ""; }
}

// uiFontStack quotes a family as one CSS string and preserves fallbacks for missing fonts or glyphs.
function uiFontStack(family) {
  return family ? JSON.stringify(family) + ", var(--default-ui-font)" : "var(--default-ui-font)";
}

// applyFontFamily updates both the workspace and the current label in the display menu.
function applyFontFamily(family) {
  document.documentElement.style.setProperty("--ui-font", uiFontStack(family));
  const label = document.getElementById("current-font");
  if (label) label.textContent = fontAliases.get(family) || family || "默认字体";
}

// restoreDisplayPreferences applies the same palette and local type choices before first paint.
function restoreDisplayPreferences() {
  applyTheme(preferredTheme());
  applyFontFamily(preferredFontFamily());
  let size, density;
  try {
    size = localStorage.getItem(readingSizeKey);
    density = localStorage.getItem(densityKey);
  } catch {}
  applyDensity(density);
  applyReadingSize(size);
}

// saveReadingPreference applies toolbar changes even with browser storage disabled.
function saveReadingPreference(event) {
  const {name, value} = event.target;
  if (name === "density") applyDensity(value);
  else if (name === "reading-size") applyReadingSize(value);
  else return;
  try { localStorage.setItem(name === "density" ? densityKey : readingSizeKey, value); } catch {}
}

restoreDisplayPreferences();
document.addEventListener("DOMContentLoaded", () => {
  restoreDisplayPreferences();
  forcedColors.addEventListener("change", syncWindowTheme);
  document.getElementById("display-menu").addEventListener("change", saveReadingPreference);
  document.getElementById("theme-toggle").addEventListener("click", toggleTheme);
});
window.addEventListener("storage", (event) => {
  if (!event.key || event.key === themeKey || event.key === densityKey || event.key === readingSizeKey || event.key === fontFamilyKey) restoreDisplayPreferences();
});
