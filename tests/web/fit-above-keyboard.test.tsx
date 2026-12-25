import { afterEach, describe, expect, it } from "bun:test";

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
});
