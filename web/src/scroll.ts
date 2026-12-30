/**
 * Scrolls just enough to show the element, also when it is below the window or behind the approval
 * at the bottom of a draft. Tests have no layout, so there it does nothing.
 */
export function showFully(element: Element | null) {
  if (element && 'scrollIntoView' in Element.prototype) element.scrollIntoView({ block: 'nearest' })
}

/** `v-in-view` shows a message as soon as it appears, because it can be far from what was clicked. */
export const vInView = { mounted: (element: Element) => showFully(element) }
