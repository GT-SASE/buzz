import { afterEach, describe, expect, it, vi } from "bun:test";

import { fitAboveKeyboard } from "~/app/portal/_components/fit-above-keyboard";

const real = Object.getOwnPropertyDescriptor(window, "visualViewport");

function fakeViewport() {
  const view = Object.assign(new EventTarget(), {
    height: 800,
    offsetTop: 0,
    scale: 1,
  });
  Object.defineProperty(window, "visualViewport", {
    configurable: true,
    value: view,
  });
  return view;
}

afterEach(() => {
  if (real) Object.defineProperty(window, "visualViewport", real);
  else Reflect.deleteProperty(window, "visualViewport");
  document.body.replaceChildren();
});

describe("a phone sheet above the keyboard", () => {
  it("follows what the keyboard leaves visible, until it is taken down", () => {
    const view = fakeViewport();
    const sheet = document.createElement("div");
    const size = () => [
      sheet.style.getPropertyValue("--sheet-height"),
      sheet.style.getPropertyValue("--sheet-top"),
    ];

    const cleanup = fitAboveKeyboard(sheet);
    expect(size()).toEqual(["800px", "0px"]);

    Object.assign(view, { height: 460, offsetTop: 12 });
    view.dispatchEvent(new Event("resize"));
    expect(size()).toEqual(["460px", "12px"]);

    // Zoomed in: the small viewport is not a keyboard.
    Object.assign(view, { height: 300, scale: 2 });
    view.dispatchEvent(new Event("scroll"));
    expect(size()).toEqual(["460px", "12px"]);

    cleanup?.();
    Object.assign(view, { height: 800, offsetTop: 0, scale: 1 });
    view.dispatchEvent(new Event("resize"));
    expect(size()).toEqual(["460px", "12px"]);
  });

  it("brings the field being typed in back into view when the keyboard opens", () => {
    const view = fakeViewport();
    const sheet = document.createElement("div");
    sheet.tabIndex = -1;
    const field = document.createElement("input");
    const outside = document.createElement("input");
    sheet.append(field);
    document.body.append(sheet, outside);
    const fieldScroll = vi.fn();
    const sheetScroll = vi.fn();
    const outsideScroll = vi.fn();
    field.scrollIntoView = fieldScroll;
    sheet.scrollIntoView = sheetScroll;
    outside.scrollIntoView = outsideScroll;
    const resizeTo = (height: number) => {
      view.height = height;
      view.dispatchEvent(new Event("resize"));
    };

    const cleanup = fitAboveKeyboard(sheet);
    // Nothing has focus.
    resizeTo(460);

    field.focus();
    // A pan is the member's own: nothing is scrolled back.
    view.dispatchEvent(new Event("scroll"));
    expect(fieldScroll).not.toHaveBeenCalled();
    resizeTo(400);
    expect(fieldScroll).toHaveBeenCalledWith({ block: "nearest" });

    outside.focus();
    resizeTo(800);
    sheet.focus();
    resizeTo(460);
    expect(fieldScroll).toHaveBeenCalledTimes(1);
    expect(sheetScroll).not.toHaveBeenCalled();
    expect(outsideScroll).not.toHaveBeenCalled();
    cleanup?.();
  });
});
