"use strict";

const themeKey = "shengji.theme";
const readingSizeKey = "shengji.readingSize";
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

// restoreDisplayPreferences applies the same palette on every platform before first paint.
function restoreDisplayPreferences() {
  applyTheme(preferredTheme());
  let size;
  try { size = localStorage.getItem(readingSizeKey); } catch {}
  applyReadingSize(size);
}

// saveReadingSize also works in a browser profile with persistent storage disabled.
function saveReadingSize(event) {
  const size = event.target.value;
  applyReadingSize(size);
  try { localStorage.setItem(readingSizeKey, size); } catch {}
}

restoreDisplayPreferences();
document.addEventListener("DOMContentLoaded", () => {
  restoreDisplayPreferences();
  forcedColors.addEventListener("change", syncWindowTheme);
  document.getElementById("display-menu").addEventListener("change", saveReadingSize);
  document.getElementById("theme-toggle").addEventListener("click", toggleTheme);
});
window.addEventListener("storage", (event) => {
  if (!event.key || event.key === themeKey || event.key === readingSizeKey) restoreDisplayPreferences();
});
