// The location of this page for the terminals it shows.
//
// A terminal is live in one location at a time (the server decides, see
// `webterm.WithLocationRule`). A location is a page load: a browser tab, a
// window of omo ui or a popped-out terminal window each have their own, whether
// they share a browser or not. It is made when first needed and lives as long
// as the page, so a duplicated tab (which copies session storage) is still its
// own location. It is no secret: it only tells connections of one page apart
// from those of another.

let id: string | null = null

function randomId(): string {
  const bytes = new Uint8Array(16)
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') crypto.getRandomValues(bytes)
  else for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256)
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

/** This page's location id: letters and digits, as the server accepts it. */
export function terminalLocation(): string {
  id ??= randomId()
  return id
}

/** Forgets the id (tests). */
export function resetTerminalLocation(): void {
  id = null
}
