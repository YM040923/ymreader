// Run before the stylesheet and app load. Keep the default in sync with ThemeProvider.
(function () {
  try {
    var saved = localStorage.getItem("app-theme");
    var system = saved === "system";
    var light = saved === "light" || (system && window.matchMedia && !window.matchMedia("(prefers-color-scheme: dark)").matches);
    var theme = light ? "light" : "dark";
    var root = document.documentElement;
    var palette = localStorage.getItem("ym-palette");
    var legacy = { jade: "mint", ocean: "sky", plum: "taro", rose: "sakura" };
    if (Object.prototype.hasOwnProperty.call(legacy, palette)) palette = legacy[palette];
    root.dataset.palette = ["amber", "mono", "orange", "butter", "lime", "mint", "sky", "iris", "taro", "sakura", "peach"].includes(palette) ? palette : "cinnabar";
    root.classList.remove("dark", "light");
    root.classList.add(theme);
    document.querySelector('meta[name="color-scheme"]').content = system ? "light dark" : theme;
    document.querySelector('meta[name="theme-color"]').content = light ? "#f7f7f3" : "#141617";
  } catch {
    // The HTML defaults to dark when storage is unavailable.
  }

  // 与 ShellChromeProvider 同步，首帧就为收起的侧栏和顶栏留出正确尺寸。
  try {
    var chromeState = JSON.parse(localStorage.getItem("shell-chrome-v1") || "{}");
    if (chromeState.sidebarCollapsed === true) document.documentElement.dataset.sidebarCollapsed = "true";
    if (chromeState.topbarHidden === true) document.documentElement.dataset.topbarHidden = "true";
  } catch { /* ShellChromeProvider will use its defaults. */ }
})();
