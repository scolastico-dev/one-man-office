(() => {
  const address = document.getElementById('address');
  let editing = false;
  let current = '';
  const send = (action, url) => {
    const request = new URL('omo-ui:browser');
    request.searchParams.set('action', action);
    if (url !== undefined) request.searchParams.set('url', url);
    window.location.href = request.href;
  };
  for (const action of ['back', 'forward', 'reload']) {
    document.getElementById(action).addEventListener('click', () => send(action));
  }
  document.getElementById('navigate').addEventListener('submit', event => {
    event.preventDefault();
    const target = address.value.trim();
    editing = false;
    send('navigate', target);
    address.value = current;
  });
  address.addEventListener('focus', () => {editing = true;});
  address.addEventListener('blur', () => {editing = false;});
  window.updateBrowserAddress = url => {
    current = url;
    if (!editing) address.value = url;
  };
  window.setBrowserControlsVisible = visible => {document.body.hidden = !visible;};
  send('ready');
})();
