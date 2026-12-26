// Runs before the first paint, so that a chosen appearance never flashes in the other one. app.js owns the stored choices.
try {
  const { theme } = JSON.parse(localStorage.getItem("kaji-status"));
  if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
} catch { /* nothing stored, or storage is blocked: the system decides */ }
