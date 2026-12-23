// Copying text. Browsers offer navigator.clipboard only on HTTPS and localhost, and a self-hosted Trail may be
// opened over plain HTTP, so there is a fallback. It selects a span and not a text field: a dialog would take
// the focus back from a field outside it before the copy.

/** Copies `text`. True only when the browser says that it did. */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    /* refused: try the old way */
  }
  const selection = document.getSelection()
  if (!selection || typeof document.execCommand !== 'function') return false
  const before = Array.from({ length: selection.rangeCount }, (_, i) => selection.getRangeAt(i))
  const span = document.createElement('span')
  span.textContent = text
  span.setAttribute('aria-hidden', 'true')
  span.style.cssText = 'position:fixed;top:0;left:0;clip-path:inset(50%);white-space:pre;user-select:text;-webkit-user-select:text'
  let set = false
  const onCopy = (e: ClipboardEvent) => {
    if (!e.clipboardData) return
    e.clipboardData.setData('text/plain', text) // the exact text, without the span's style
    e.preventDefault()
    e.stopPropagation()
    set = true
  }
  document.body.appendChild(span)
  document.addEventListener('copy', onCopy, true)
  try {
    const range = document.createRange()
    range.selectNodeContents(span)
    selection.removeAllRanges()
    selection.addRange(range)
    return document.execCommand('copy') && set
  } catch {
    return false
  } finally {
    document.removeEventListener('copy', onCopy, true)
    span.remove()
    selection.removeAllRanges()
    before.forEach((r) => selection.addRange(r))
  }
}

export const COPY_FAILED = 'Could not copy. Select the text and copy it yourself.'
