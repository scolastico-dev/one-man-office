(function () {
  'use strict';
  // Prepended to both pinned workbenches. The editor reads and writes the
  // clipboard through navigator.clipboard, which a browser offers only in a
  // secure context and, for reading, only after a permission the page cannot
  // always get. The page is reached through omo's forward at an address that is
  // not always secure (a plain-http host name, the .omo name of the omo ui) and
  // the omo ui's web views may refuse the permission, so without this the
  // editor says it cannot read the browser's clipboard. A refused or missing
  // native call falls back to what every page may do: a copy command for
  // writing, and for reading a small field the user pastes into (a paste into a
  // focused field needs no permission and no secure context).
  function installClipboardFallback(scope) {
    const navigator = scope.navigator, document = scope.document;
    const native = navigator.clipboard;
    const originalRead = native && native.readText, originalWrite = native && native.writeText;
    function copy(text) {
      const field = document.createElement('textarea');
      field.value = text;
      field.setAttribute('readonly', '');
      field.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none';
      const previous = document.activeElement;
      document.body.appendChild(field);
      try {
        field.focus(); field.select();
        if (!document.execCommand('copy')) throw new Error('Copying to the clipboard was refused');
      } finally {
        field.remove();
        if (previous && previous.focus) previous.focus();
      }
    }
    function ask() {
      return new Promise(resolve => {
        const previous = document.activeElement;
        const frame = document.createElement('div');
        frame.setAttribute('role', 'dialog');
        frame.setAttribute('aria-label', 'Paste from the clipboard');
        frame.style.cssText = 'position:fixed;inset:0;z-index:2147483647;display:flex;align-items:center;justify-content:center;background:rgba(0,0,0,.45)';
        const box = document.createElement('div');
        box.style.cssText = 'background:#252526;color:#ccc;font:13px system-ui,sans-serif;padding:16px;border:1px solid #454545;border-radius:6px;width:min(420px,90vw)';
        const label = document.createElement('div');
        label.textContent = 'The browser does not let this page read the clipboard. Press Ctrl+V (Cmd+V on a Mac) here to paste; Escape cancels.';
        label.style.cssText = 'margin-bottom:10px';
        const field = document.createElement('textarea');
        field.setAttribute('aria-label', 'Paste here');
        field.style.cssText = 'width:100%;box-sizing:border-box;height:72px;background:#3c3c3c;color:#ccc;border:1px solid #6b6b6b';
        box.appendChild(label); box.appendChild(field); frame.appendChild(box);
        let done = false;
        function finish(text) {
          if (done) return;
          done = true;
          frame.remove();
          if (previous && previous.focus) previous.focus();
          resolve(text);
        }
        field.addEventListener('paste', event => {
          const data = event.clipboardData;
          event.preventDefault();
          finish(data ? data.getData('text/plain') : '');
        });
        field.addEventListener('keydown', event => { if (event.key === 'Escape') { event.preventDefault(); finish(''); } });
        field.addEventListener('blur', () => finish(''));
        document.body.appendChild(frame);
        field.focus();
      });
    }
    // Some browsers refuse readText when the clipboard holds no text (a
    // screenshot). The items still say what is there: text is returned, and a
    // clipboard that holds only other data (an image) is an empty text, not a
    // reason to ask the user to paste. Only when the items cannot be read
    // either does the field ask.
    async function textOfItems() {
      if (!native || !native.read) return undefined;
      try {
        const items = await native.read();
        for (const item of items) {
          if (item.types.includes('text/plain')) return await (await item.getType('text/plain')).text();
        }
        return '';
      } catch { return undefined; }
    }
    async function readText() {
      if (originalRead) {
        try { return await originalRead.call(native); } catch { /* try the items, then the field */ }
        const text = await textOfItems();
        if (text !== undefined) return text;
      }
      return ask();
    }
    async function writeText(text) {
      if (originalWrite) {
        try { return await originalWrite.call(native, text); } catch { /* fall through to the copy command */ }
      }
      copy(String(text));
    }
    const target = native || {};
    Object.defineProperty(target, 'readText', {configurable: true, writable: true, value: readText});
    Object.defineProperty(target, 'writeText', {configurable: true, writable: true, value: writeText});
    if (!native) Object.defineProperty(navigator, 'clipboard', {configurable: true, value: target});
    return () => {
      if (native) {
        if (originalRead) Object.defineProperty(native, 'readText', {configurable: true, writable: true, value: originalRead});
        else delete native.readText;
        if (originalWrite) Object.defineProperty(native, 'writeText', {configurable: true, writable: true, value: originalWrite});
        else delete native.writeText;
      } else delete navigator.clipboard;
    };
  }
  if (typeof module !== 'undefined' && module.exports) module.exports = {installClipboardFallback};
  else if (typeof navigator !== 'undefined') installClipboardFallback(globalThis);
})();
