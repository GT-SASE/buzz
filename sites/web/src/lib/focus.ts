/**
 * Ref callback for the view that replaces the one a visitor was working in
 * (a form that gives way to a "saving" card, then to its result). The replaced
 * view's controls are removed, and removing the focused element hands focus to
 * <body>, which strands a keyboard or screen-reader visitor at the top of the
 * page. Take focus only when nothing has it: someone who moved elsewhere in the
 * meantime is left alone. The element needs `tabIndex={-1}` unless it is
 * natively focusable. A function declared once, so React runs it when the
 * element mounts and not on every render.
 */
export function focusIfLost(element: HTMLElement | null) {
  if (!element) return;
  const held = document.activeElement;
  if (!held || held === document.body) element.focus();
}
