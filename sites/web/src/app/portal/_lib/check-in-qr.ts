/** Fragment, not query: the bearer must not land in server logs or Referer. */
export function checkInQrUrl(origin: string, code: string) {
  return `${origin}/portal/check-in#code=${code}`;
}

/**
 * True black on white, with a wide quiet zone. Navy-on-cream on a projector
 * washes out under room lights and phones refuse the code until the lights
 * go off. The width gives the SVG the 1024 px intrinsic size the PNG had:
 * the projector sizes the image `h-full w-auto` inside a box with no height,
 * so without one the browser falls back to its 300x150 default.
 */
export const CHECK_IN_QR_RENDER = {
  type: "svg" as const,
  errorCorrectionLevel: "M" as const,
  margin: 4,
  width: 1024,
  color: { dark: "#000000ff", light: "#ffffffff" },
};

/**
 * Where the QR for `url` lives in the query cache. The server render of a door
 * page fills it (see `seedDoorQr`), and `CheckInQr` reads it, so the server and
 * the browser must agree on this one key.
 */
export const checkInQrKey = (url: string) => ["check-in-qr", url] as const;

/** An `<img>` source for the SVG `qrcode` draws. */
export const qrSvgSrc = (svg: string) =>
  `data:image/svg+xml,${encodeURIComponent(svg)}`;
