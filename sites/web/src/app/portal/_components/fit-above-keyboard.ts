/**
 * A `ref` for a phone sheet (`portal-sheet` in styles/portal.css). A phone
 * keyboard covers the bottom of the page without resizing it, so `100dvh` would
 * leave the sheet's buttons behind the keys: the sheet takes the height and top
 * of what is still visible instead.
 */
export function fitAboveKeyboard(sheet: HTMLElement | null) {
  const view = window.visualViewport;
  if (!sheet || !view) return;

  const fit = () => {
    // Pinch zoom shrinks the visual viewport too; the sheet stays as it was.
    if (view.scale !== 1) return;
    sheet.style.setProperty("--sheet-height", `${view.height}px`);
    sheet.style.setProperty("--sheet-top", `${view.offsetTop}px`);
  };
  // The browser pans to a field before the sheet shrinks under it, which can
  // leave the field behind the buttons. Not on `scroll`, which would fight the
  // member's own pan.
  const refit = () => {
    if (view.scale !== 1) return;
    fit();
    const field = document.activeElement;
    if (field && field !== sheet && sheet.contains(field)) {
      field.scrollIntoView({ block: "nearest" });
    }
  };
  fit();
  view.addEventListener("resize", refit);
  view.addEventListener("scroll", fit);
  return () => {
    view.removeEventListener("resize", refit);
    view.removeEventListener("scroll", fit);
  };
}
