export async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    // Plain http (a server on the LAN) has no clipboard API: the old way still works.
    const t = document.createElement('textarea')
    t.value = text
    t.style.position = 'fixed'
    t.style.opacity = '0'
    document.body.append(t)
    t.select()
    document.execCommand('copy')
    t.remove()
  }
}
