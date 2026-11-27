// A window of the ui starts on a blank page and navigates to its content (the board, a preview of a
// forward) once that answers, which for a forward that is still starting can take a while. Until
// then the blank page shows a spinner. Same page as web/src/components/ui/loadingScreen.ts, with the board's
// dark and light colours written out, because a blank page has no board styles to read.
(() => {
  if (window !== window.top || window.location.href !== 'about:blank') return;
  const html = '<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Loading…</title>'
    + '<meta name="viewport" content="width=device-width,initial-scale=1"><style>'
    + ':root{color-scheme:light dark;--bg:#ffffff;--fg:#4b5563;--track:#e5e7eb;--arc:#2563eb}'
    + '@media (prefers-color-scheme: dark){:root{--bg:#0f172a;--fg:#cbd5e1;--track:#334155;--arc:#60a5fa}}'
    + 'html,body{height:100%;margin:0}'
    + 'body{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:16px;'
    + 'background:var(--bg);color:var(--fg);font:16px system-ui,sans-serif}'
    + '.spinner{width:40px;height:40px;box-sizing:border-box;border:4px solid var(--track);'
    + 'border-top-color:var(--arc);animation:spin 0.9s linear infinite}'
    + '@keyframes spin{to{transform:rotate(360deg)}}'
    + '@media (prefers-reduced-motion: reduce){.spinner{animation-duration:3s}}'
    + '</style></head><body><div class="spinner" aria-hidden="true"></div>'
    + '<p role="status" aria-live="polite">Loading…</p></body></html>';
  try { document.open(); document.write(html); document.close(); } catch { /* keep the blank page */ }
})();
