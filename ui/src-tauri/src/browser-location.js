// Same-document navigations do not trigger a page load. Notify native chrome after each one.
(() => {
  if (window !== window.top) return;
  const changed = () => { window.location.href = 'omo-ui:location'; };
  for (const method of ['pushState', 'replaceState']) {
    const original = history[method];
    history[method] = function (...args) {
      const result = original.apply(this, args);
      changed();
      return result;
    };
  }
  window.addEventListener('popstate', changed);
  window.addEventListener('hashchange', changed);
})();
