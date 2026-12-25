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
  fit();
  view.addEventListener("resize", fit);
  view.addEventListener("scroll", fit);
  return () => {
    view.removeEventListener("resize", fit);
    view.removeEventListener("scroll", fit);
  };
}
