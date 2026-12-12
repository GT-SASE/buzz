import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { renderToString } from "react-dom/server";
import * as React from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from "bun:test";

import { stubEnv, unstubAllEnvs } from "../helpers/env";

// React's `cache` memoizes for the length of one server render and is a
// pass-through anywhere else. This stands in for a render: a fresh `memo` is a new one.
let memo = new Map<unknown, unknown>();
mock.module("react", () => ({
  ...React,
  default: React,
  cache:
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A): R => {
      if (!memo.has(fn)) memo.set(fn, fn(...args));
      return memo.get(fn) as R;
    },
}));

mock.module("server-only", () => ({}));
mock.module("~/app/portal/_lib/session", () => ({
  requireOfficer: () => Promise.resolve({}),
}));
mock.module("~/app/portal/_lib/missing", () => ({
  orNotFound: <T,>(answer: Promise<T>) => answer,
}));
mock.module("next/headers", () => ({
  headers: () =>
    Promise.resolve(new Headers({ cookie: "authjs.session-token=tok" })),
}));
mock.module("next/server", () => ({ after: () => undefined }));
mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: React.ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));

// Reaches next-auth; the event page takes only its empty state from it.
mock.module("~/app/portal/_components/portal-ui", () => ({
  EmptyState: ({ title }: { title: string }) => <p>{title}</p>,
}));

const { default: AdminEventPage } =
  await import("../../sites/web/src/app/portal/(member)/admin/events/[id]/page");
const { default: PresentPage } =
  await import("../../sites/web/src/app/portal/(member)/admin/events/[id]/present/page");
const { CheckInQr } =
  await import("../../sites/web/src/app/portal/_components/check-in-qr");
const { clearQueryCache } =
  await import("../../sites/web/src/rpc/browser-query-client");

const CODE = "ABCD2345EFGH6789";

const openEvent = {
  event: {
    id: "e1",
    title: "Fall GBM",
    startsAt: "2026-10-14T18:00:00Z",
    checkInEnabled: true,
  },
  roster: [],
  rosterTotal: 0,
};

let getById: unknown;
/** Go's answer to PresentCode, or null for an outage. */
let presentCode: { code: string } | null;
let calls: { method: string; body: unknown }[];

beforeEach(() => {
  memo = new Map();
  clearQueryCache();
  calls = [];
  getById = openEvent;
  presentCode = { code: CODE };
  stubEnv("PRIVATE_API_URL", "http://backend.internal:8080");
  stubEnv("BACKEND_INTERNAL_SECRET", "s".repeat(40));
  spyOn(globalThis, "fetch").mockImplementation(((
    url: string,
    init?: RequestInit,
  ) => {
    const method = /\/rpc\/buzz\.v1\.(.+)$/.exec(url)?.[1] ?? url;
    const body =
      typeof init?.body === "string"
        ? init.body
        : new TextDecoder().decode(init?.body as Uint8Array);
    calls.push({ method, body: JSON.parse(body) as unknown });
    const answer =
      method === "EventService/GetById"
        ? getById
        : method === "EventService/PresentCode"
          ? presentCode
          : undefined;
    return Promise.resolve(
      answer
        ? new Response(JSON.stringify(answer), {
            headers: { "content-type": "application/json" },
          })
        : new Response(JSON.stringify({ code: "unavailable" }), {
            status: 503,
            headers: { "content-type": "application/json" },
          }),
    );
  }) as unknown as typeof fetch);
});
afterEach(() => {
  cleanup();
  unstubAllEnvs();
  spyOn(globalThis, "fetch").mockRestore();
});

/** What the browser's own transport asked, which reaches `/api/rpc`. */
const asked = (method: string) =>
  calls.filter((call) => call.method === method).map((call) => call.body);

/** The server's HTML for a page, before any script has run. */
const serverHtml = async (page: () => Promise<React.ReactElement>) =>
  renderToString(await page());

const adminPage = () =>
  AdminEventPage({ params: Promise.resolve({ id: "e1" }) });
const wallPage = () => PresentPage({ params: Promise.resolve({ id: "e1" }) });

/** The QR as the browser draws it, on a client that was sent none. */
async function drawnInBrowser(code: string) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <CheckInQr code={code} />
    </QueryClientProvider>,
  );
  const image = await screen.findByAltText("Check-in QR code");
  const svg = decodeURIComponent(image.getAttribute("src") ?? "");
  cleanup();
  return svg;
}

/** The `src` of the QR image in a page's HTML, decoded. */
function qrSvgIn(html: string) {
  const src = /<img[^>]*src="(data:image\/svg\+xml,[^"]*)"/.exec(html)?.[1];
  if (!src) return null;
  return decodeURIComponent(src.replaceAll("&amp;", "&"));
}

describe("the officer's door QR in the server-rendered HTML", () => {
  it("is in the event page's first HTML, drawn from the event's code, with no skeleton and no call from the browser", async () => {
    const html = await serverHtml(adminPage);

    expect(html).toContain('alt="Check-in QR code"');
    expect(qrSvgIn(html)).toBe(await drawnInBrowser(CODE));
    expect(html).not.toContain("Loading the check-in code");
    expect(asked("EventService/PresentCode")).toEqual([{ id: "e1" }]);
    expect(calls.filter((call) => call.method.includes("/api/rpc/"))).toEqual(
      [],
    );
  });

  it("is in the projector's first HTML with the code printed under it", async () => {
    const html = await serverHtml(wallPage);

    expect(qrSvgIn(html)).toBe(await drawnInBrowser(CODE));
    expect(html).toContain("ABCD 2345 EFGH 6789");
    expect(html).not.toContain("Loading the check-in code");
    expect(asked("EventService/PresentCode")).toEqual([{ id: "e1" }]);
  });

  it("is not drawn, and the code is not asked for, while the door is shut", async () => {
    getById = {
      event: { ...openEvent.event, checkInEnabled: false },
      roster: [],
      rosterTotal: 0,
    };

    for (const page of [adminPage, wallPage]) {
      memo = new Map();
      clearQueryCache();
      const html = await serverHtml(page);
      expect(qrSvgIn(html)).toBeNull();
      expect(html).not.toContain("ABCD");
    }
    expect(asked("EventService/PresentCode")).toEqual([]);
  });

  it("keeps the code off the projector before the door opens, which shows no QR then", async () => {
    getById = { ...openEvent, notYetOpen: true };

    const html = await serverHtml(wallPage);

    expect(qrSvgIn(html)).toBeNull();
    expect(html).not.toContain("ABCD");
    expect(asked("EventService/PresentCode")).toEqual([]);
  });

  it("gives the QR the PNG's intrinsic size, so the projector's h-full w-auto box does not shrink it", async () => {
    const svg = qrSvgIn(await serverHtml(wallPage));
    expect(svg).toContain('width="1024" height="1024"');
  });

  it("leaves the QR to the browser when Go cannot give the code, and the page still renders", async () => {
    presentCode = null;

    const html = await serverHtml(adminPage);

    expect(html).toContain("Fall GBM");
    expect(qrSvgIn(html)).toBeNull();
    expect(html).toContain("Loading the check-in code");
  });
});
