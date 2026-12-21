/**
 * Both image uploads, a board photo and a page image, say why a photo over the
 * cap is refused: in the picker, before anything is sent, and, when a larger
 * body still gets out, from the plain-text 413 Vercel answers with (the old
 * screens read it as JSON and said "Could not reach the server" and "The
 * upload failed").
 */
import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
  vi,
} from "bun:test";

import { HeadshotService } from "../../packages/contract/src/gen/buzz/v1/headshot_pb";
import { PageService } from "../../packages/contract/src/gen/buzz/v1/page_pb";
import { renderWithRpc } from "../helpers/rpc";

const toast = { success: vi.fn(), error: vi.fn() };
mock.module("sonner", () => ({ toast }));
const refreshBoard = vi.fn(() => Promise.resolve());
mock.module(
  "../../sites/web/src/app/portal/(member)/settings/refresh-board",
  () => ({ refreshBoard }),
);
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/pages/revalidate-pages",
  () => ({ revalidatePages: vi.fn(() => Promise.resolve()) }),
);
mock.module("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn(), refresh: vi.fn() }),
  usePathname: () => "/portal/admin/pages",
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
  notFound: vi.fn(),
}));

const { HeadshotSettings } =
  await import("../../sites/web/src/app/portal/(member)/settings/headshot-settings");
const { PageEditor } =
  await import("../../sites/web/src/app/portal/(member)/admin/pages/page-editor");

const MB = 1024 * 1024;
const TOO_LARGE = "That image is too large. Choose one under 4 MB.";

/** A photo of `bytes` bytes. */
const photo = (bytes: number, name = "me.jpg") =>
  new File([new Uint8Array(bytes)], name, { type: "image/jpeg" });

/** What Vercel answers for a body over 4.5 MB: plain text, no JSON. */
const platform413 = () =>
  new Response("Request Entity Too Large", {
    status: 413,
    headers: { "content-type": "text/plain" },
  });

let fetched: string[];
let answer: () => Response;

beforeEach(() => {
  fetched = [];
  answer = platform413;
  toast.success.mockClear();
  toast.error.mockClear();
  refreshBoard.mockClear();
  spyOn(globalThis, "fetch").mockImplementation(((input: RequestInfo | URL) => {
    fetched.push(String(input));
    return Promise.resolve(answer());
  }) as unknown as typeof fetch);
});
afterEach(() => {
  cleanup();
  spyOn(globalThis, "fetch").mockRestore();
});

/** The picker's native input is hidden with pointer-events none, as a user never clicks it. */
const headshotUser = (options = {}) =>
  userEvent.setup({ pointerEventsCheck: 0, ...options });

function renderHeadshot() {
  renderWithRpc(<HeadshotSettings name="Ada" />, (router) =>
    router.service(HeadshotService, {
      mine: () => ({ roles: ["President"] }),
    }),
  );
}

const headshotInput = async () => {
  await screen.findByText(/You hold President/);
  return document.querySelector<HTMLInputElement>("input[type=file]")!;
};

describe("the board photo upload", () => {
  it("names the cap in its copy", async () => {
    renderHeadshot();

    expect(
      await screen.findByText(/JPEG, PNG or WebP, up to 4 MB\./),
    ).toBeTruthy();
  });

  it("refuses a 4.5 to 5 MB photo in the picker, saying why, and sends nothing", async () => {
    const user = headshotUser();
    renderHeadshot();

    await user.upload(await headshotInput(), photo(4.8 * MB));

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(TOO_LARGE));
    expect(fetched).toEqual([]);
    expect(screen.getByText("No file chosen")).toBeTruthy();
  });

  it("keeps the type message for a file that is not an image it takes", async () => {
    const user = headshotUser({ applyAccept: false });
    renderHeadshot();

    await user.upload(
      await headshotInput(),
      new File(["x"], "me.gif", { type: "image/gif" }),
    );

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        "Use a JPEG, PNG or WebP image up to 4 MB.",
      ),
    );
  });

  it("reads the platform's plain-text 413 as too large, not as an unreachable server", async () => {
    const user = headshotUser();
    renderHeadshot();

    await user.upload(await headshotInput(), photo(1 * MB));
    await user.click(screen.getByRole("button", { name: "Upload photo" }));

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(TOO_LARGE));
    expect(fetched).toEqual(["/api/portal/headshot"]);
    expect(toast.error).not.toHaveBeenCalledWith(
      "Could not reach the server. Try again.",
    );
  });

  it("still says the route's own sentence when it sends one", async () => {
    answer = () =>
      Response.json(
        { error: "That image could not be read." },
        { status: 400 },
      );
    const user = headshotUser();
    renderHeadshot();

    await user.upload(await headshotInput(), photo(1 * MB));
    await user.click(screen.getByRole("button", { name: "Upload photo" }));

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith("That image could not be read."),
    );
  });

  it("saves a photo under the cap", async () => {
    answer = () => Response.json({ version: "v1" });
    const user = headshotUser();
    renderHeadshot();

    await user.upload(await headshotInput(), photo(3.9 * MB));
    await user.click(screen.getByRole("button", { name: "Upload photo" }));

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("Photo saved."),
    );
    expect(toast.error).not.toHaveBeenCalled();
    // The board's cache is Next's to drop, once Go has stored the photo.
    await waitFor(() => expect(refreshBoard).toHaveBeenCalledTimes(1));
  });
});

function renderEditor() {
  renderWithRpc(<PageEditor />, (router) =>
    router.service(PageService, { list: () => ({ pages: [] }) }),
  );
}

describe("the page image upload", () => {
  it("names the cap in its copy", () => {
    renderEditor();

    expect(
      screen.getByText(
        /JPEG, PNG or WebP up to 4 MB\. Scaled to 1600 px wide\./,
      ),
    ).toBeTruthy();
  });

  it("refuses a 4.5 to 5 MB image before it is sent, saying why", async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.upload(screen.getByLabelText("Image file"), photo(4.8 * MB));

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(TOO_LARGE));
    expect(fetched).toEqual([]);
    expect(screen.getByRole("button", { name: "Insert image" })).toBeTruthy();
  });

  it("reads the platform's plain-text 413 as too large, not as a failed upload", async () => {
    const user = userEvent.setup();
    renderEditor();

    await user.upload(screen.getByLabelText("Image file"), photo(1 * MB));

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith(TOO_LARGE));
    expect(fetched).toEqual(["/api/admin/page-image"]);
    expect(toast.error).not.toHaveBeenCalledWith("The upload failed.");
  });

  it("says the generic failure for an answer that is not JSON and not a 413", async () => {
    answer = () => new Response("<h1>Bad gateway</h1>", { status: 502 });
    const user = userEvent.setup();
    renderEditor();

    await user.upload(screen.getByLabelText("Image file"), photo(1 * MB));

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith("The upload failed."),
    );
  });

  it("puts an uploaded image into the text", async () => {
    answer = () => Response.json({ url: "/page-image/abc" });
    const user = userEvent.setup();
    renderEditor();

    await user.upload(
      screen.getByLabelText("Image file"),
      photo(3.9 * MB, "team.jpg"),
    );

    await waitFor(() =>
      expect(
        (screen.getByLabelText("Body (Markdown)") as HTMLTextAreaElement).value,
      ).toContain("![team](/page-image/abc)"),
    );
  });
});
