// A link in the top document that leads to another origin never navigates this window by
// itself: it becomes a window request, which the native side answers by opening the normal
// browser (or, for a host the user added, a window of the ui). Native navigation callbacks
// cannot tell a top-level load from a frame's, so they only refuse and never open anything.
(() => {
  if (window !== window.top) return;
  document.addEventListener('click', (event) => {
    if (!event.isTrusted || event.defaultPrevented || event.button !== 0) return;
    const link = event.target?.closest?.('a[href]');
    if (!link || typeof link.href !== 'string' || (link.target && link.target !== '_self')) return;
    let destination;
    try { destination = new URL(link.href, window.location.href); } catch { return; }
    if (!/^https?:$/.test(destination.protocol) || destination.origin === window.location.origin) return;
    event.preventDefault();
    window.open(destination.href);
  }, true);
})();
