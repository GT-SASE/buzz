import { cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "bun:test";

import { Scanner } from "~/app/portal/(member)/check-in/scanner";

const CODE = "ABCD2345EFGH6789";

const original = {
  mediaDevices: Object.getOwnPropertyDescriptor(navigator, "mediaDevices"),
  getContext: HTMLCanvasElement.prototype.getContext,
  play: HTMLMediaElement.prototype.play,
  readyState: Object.getOwnPropertyDescriptor(
    HTMLMediaElement.prototype,
    "readyState",
  ),
  detector: (window as unknown as { BarcodeDetector?: unknown })
    .BarcodeDetector,
};

function setCamera(getUserMedia: (() => Promise<MediaStream>) | undefined) {
  Object.defineProperty(navigator, "mediaDevices", {
    value: getUserMedia ? { getUserMedia } : undefined,
    configurable: true,
  });
}

/** A stream with one track whose `stop` is observable: the camera light. */
function fakeStream() {
  const track = {
    stop: vi.fn(),
    getCapabilities: () => ({}),
    applyConstraints: () => Promise.resolve(),
  };
  // happy-dom only takes a real MediaStream as a video's source.
  const stream = new MediaStream();
  stream.getTracks = () => [track as unknown as MediaStreamTrack];
  stream.getVideoTracks = () => [track as unknown as MediaStreamTrack];
  return { stream, track };
}

beforeEach(() => {
  // jsQR draws frames on a 2d canvas, which happy-dom does not have.
  HTMLCanvasElement.prototype.getContext = (() => ({})) as never;
});

afterEach(() => {
  cleanup();
  if (original.mediaDevices) {
    Object.defineProperty(navigator, "mediaDevices", original.mediaDevices);
  } else {
    Reflect.deleteProperty(navigator, "mediaDevices");
  }
  HTMLCanvasElement.prototype.getContext = original.getContext;
  HTMLMediaElement.prototype.play = original.play;
  if (original.readyState) {
    Object.defineProperty(
      HTMLMediaElement.prototype,
      "readyState",
      original.readyState,
    );
  }
  Reflect.deleteProperty(HTMLMediaElement.prototype, "HAVE_CURRENT_DATA");
  (window as unknown as { BarcodeDetector?: unknown }).BarcodeDetector =
    original.detector;
});

describe("the check-in scanner", () => {
  it("says so when the browser will not open the camera", () => {
    setCamera(undefined);
    const onUnavailable = vi.fn();

    render(<Scanner onDetect={vi.fn()} onUnavailable={onUnavailable} />);

    expect(onUnavailable).toHaveBeenCalledTimes(1);
    expect(onUnavailable.mock.calls[0]?.[0]).toContain("insecure connection");
  });

  it("reports a blocked camera to the caller's current callback, without restarting the camera", async () => {
    let refuse: (error: Error) => void = () => undefined;
    const getUserMedia = vi.fn(
      () =>
        new Promise<MediaStream>((_resolve, reject) => {
          refuse = reject;
        }),
    );
    setCamera(getUserMedia);
    const first = vi.fn();
    const second = vi.fn();

    const view = render(<Scanner onDetect={vi.fn()} onUnavailable={first} />);
    // A parent that passes a fresh inline callback on every render.
    view.rerender(<Scanner onDetect={vi.fn()} onUnavailable={second} />);
    view.rerender(<Scanner onDetect={vi.fn()} onUnavailable={second} />);

    const denied = new Error("denied");
    denied.name = "NotAllowedError";
    refuse(denied);

    await waitFor(() => expect(second).toHaveBeenCalledTimes(1));
    expect(second.mock.calls[0]?.[0]).toContain("Camera access is blocked");
    expect(first).not.toHaveBeenCalled();
    expect(getUserMedia).toHaveBeenCalledTimes(1);
  });

  it("says Pinch to zoom once while the camera runs", async () => {
    setCamera(() => Promise.resolve(fakeStream().stream));
    HTMLMediaElement.prototype.play = () => Promise.resolve();

    const view = render(<Scanner onDetect={vi.fn()} onUnavailable={vi.fn()} />);

    await view.findByText(/^Camera is scanning/);
    expect(view.getAllByText(/Pinch to zoom/)).toHaveLength(1);
  });

  it("hands the scanned code to the caller's current callback and turns the camera off", async () => {
    const { stream, track } = fakeStream();
    setCamera(() => Promise.resolve(stream));

    class Detector {
      static getSupportedFormats = () => Promise.resolve(["qr_code"]);
      detect = (source: unknown) =>
        Promise.resolve(
          source instanceof HTMLVideoElement
            ? [{ rawValue: `https://buzz.test/portal/check-in#code=${CODE}` }]
            : [],
        );
    }
    (window as unknown as { BarcodeDetector?: unknown }).BarcodeDetector =
      Detector;
    HTMLMediaElement.prototype.play = () => Promise.resolve();
    // happy-dom reports no data and does not define the readyState constants.
    Object.defineProperty(HTMLMediaElement.prototype, "readyState", {
      value: 4,
      configurable: true,
    });
    Object.defineProperty(HTMLMediaElement.prototype, "HAVE_CURRENT_DATA", {
      value: 2,
      configurable: true,
    });
    const first = vi.fn();
    const second = vi.fn();

    const view = render(<Scanner onDetect={first} onUnavailable={vi.fn()} />);
    view.rerender(<Scanner onDetect={second} onUnavailable={vi.fn()} />);

    await waitFor(() => expect(second).toHaveBeenCalledWith(CODE));
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
    expect(track.stop).toHaveBeenCalled();
  });
});
