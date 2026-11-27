// A window of the ui starts on a blank page and navigates to its content (the board, a preview of a
// forward) once that answers, which for a forward that is still starting can take a while. Until
// then the blank page shows a spinner. Same page as web/src/components/ui/loadingScreen.ts, with the
// board's dark and light colours written out, because a blank page has no board styles to read.
// Built with DOM calls and the same marker, so the board writing into this window later (which it does
// for a reserved tab) finds it done, and the window's address stays about:blank.
(() => {
  if (window !== window.top || window.location.href !== 'about:blank') return;
  const build = () => {
    const root = document.documentElement;
    if (!root || !document.body || root.hasAttribute('data-omo-loading')) return;
    root.setAttribute('data-omo-loading', '');
    root.setAttribute('lang', 'en');
    document.title = 'Loading…';
    const style = document.createElement('style');
    style.textContent = ':root{color-scheme:light dark;--omo-bg:#111111;--omo-fg:#d0ced3;--omo-line:#343234;--omo-accent:#bb9add}'
      + '@media (prefers-color-scheme: light){:root{--omo-bg:#f4f3f6;--omo-fg:#1f1d22;--omo-line:#d9d6de;--omo-accent:#6d4a94}}'
      + 'html,body{height:100%;margin:0}'
      + 'body{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:16px;'
      + 'background:var(--omo-bg);color:var(--omo-fg);font-size:16px;font-family:monospace}'
      + '.spinner{width:40px;height:40px;box-sizing:border-box;border:4px solid var(--omo-line);'
      + 'border-top-color:var(--omo-accent);animation:spin 0.9s linear infinite}'
      + '@keyframes spin{to{transform:rotate(360deg)}}'
      + '@media (prefers-reduced-motion: reduce){.spinner{animation-duration:3s}}';
    const spinner = document.createElement('div');
    spinner.className = 'spinner';
    spinner.setAttribute('aria-hidden', 'true');
    const status = document.createElement('p');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.textContent = 'Loading…';
    document.head.append(style);
    document.body.replaceChildren(spinner, status);
  };
  try {
    if (document.body) build();
    else document.addEventListener('DOMContentLoaded', () => { try { build(); } catch { /* keep the blank page */ } }, { once: true });
  } catch { /* keep the blank page */ }
})();
