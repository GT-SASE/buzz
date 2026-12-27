import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  PageService,
  PageVersionState,
  type PageServiceSaveDraftRequest,
} from "../../packages/contract/src/gen/buzz/v1/page_pb";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  vi,
} from "bun:test";

import { renderWithRpc } from "../helpers/rpc";

const toast = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
mock.module("sonner", () => ({ toast }));
const revalidatePages = vi.fn((_slugs: string[]) => Promise.resolve());
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/pages/revalidate-pages",
  () => ({ revalidatePages }),
);
const replace = vi.fn();
mock.module("next/navigation", () => ({
  useRouter: () => ({ replace, push: vi.fn(), refresh: vi.fn() }),
  usePathname: () => "/portal/admin/pages",
  useSearchParams: () => new URLSearchParams(),
  redirect: vi.fn(),
  notFound: vi.fn(),
}));

const { PageEditor } =
  await import("../../sites/web/src/app/portal/(member)/admin/pages/page-editor");
const { PageHistory } =
  await import("../../sites/web/src/app/portal/(member)/admin/pages/page-history");
const { PageList } =
  await import("../../sites/web/src/app/portal/(member)/admin/pages/page-list");
const { toPage, toVersions } = await import("../../sites/web/src/rpc/page");

const AT = timestampFromDate(new Date("2026-11-30T17:00:00Z"));

const live = {
  id: "p1",
  published: true,
  liveSlug: "notes",
  liveTitle: "Notes",
  createdAt: AT,
  updatedAt: AT,
  hasDraft: true,
  latestVersion: 3,
  draft: {
    number: 3,
    slug: "notes",
    title: "Notes",
    description: "Who we are.",
    body: "",
    updatedAt: AT,
  },
};

let calls: string[];
let saved: PageServiceSaveDraftRequest[];

beforeEach(() => {
  calls = [];
  saved = [];
  toast.success.mockClear();
  toast.error.mockClear();
  toast.warning.mockClear();
  revalidatePages.mockReset();
  revalidatePages.mockImplementation(() => Promise.resolve());
  replace.mockClear();
});
afterEach(cleanup);

describe("the page editor on Go", () => {
  it("saves the draft, publishes it, and hands the addresses Go names to the cache action", async () => {
    const user = userEvent.setup();
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => live,
        versions: () => ({ versions: [] }),
        list: () => ({ pages: [] }),
        saveDraft: (request) => {
          calls.push("saveDraft");
          saved.push(request);
          return { number: 3 };
        },
        publish: () => {
          calls.push("publish");
          return {
            slug: "notes-2",
            version: 3,
            revalidate: ["notes", "notes-2", "old-notes"],
          };
        },
      }),
    );

    expect(await screen.findByDisplayValue("Notes")).toBeTruthy();
    expect(screen.getByTestId("page-status").textContent).toBe(
      "Live at /notes, with unpublished changes.",
    );
    await user.click(screen.getByRole("button", { name: "Publish" }));

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("Published at /notes-2."),
    );
    expect(calls).toEqual(["saveDraft", "publish"]);
    expect(saved[0]).toMatchObject({
      id: "p1",
      slug: "notes",
      title: "Notes",
      description: "Who we are.",
    });
    expect(revalidatePages).toHaveBeenCalledWith([
      "notes",
      "notes-2",
      "old-notes",
    ]);
  });

  it("creates a new page, then moves to its editor", async () => {
    const user = userEvent.setup();
    renderWithRpc(<PageEditor />, (router) =>
      router.service(PageService, {
        create: (request) => {
          calls.push(`create ${request.slug}`);
          return { id: "p9", slug: request.slug };
        },
        list: () => ({ pages: [] }),
      }),
    );

    await user.type(screen.getByLabelText("Title"), "Press kit");
    await user.click(screen.getByRole("button", { name: "Save draft" }));

    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/portal/admin/pages/p9"),
    );
    expect(calls).toEqual(["create press-kit"]);
    expect(toast.success).toHaveBeenCalledWith(
      "Draft saved. The public page is unchanged.",
    );
  });

  it("publishes the page the first try created when the publish failed, and does not create a second", async () => {
    const user = userEvent.setup();
    let publishes = 0;
    renderWithRpc(<PageEditor />, (router) =>
      router.service(PageService, {
        create: (request) => {
          calls.push(`create ${request.slug}`);
          return { id: "p9", slug: request.slug };
        },
        saveDraft: (request) => {
          calls.push(`saveDraft ${request.id}`);
          saved.push(request);
          return { number: 2 };
        },
        publish: (request) => {
          calls.push(`publish ${request.id}`);
          if (++publishes === 1) {
            throw new ConnectError("Try again.", Code.Unavailable);
          }
          return { slug: "press-kit", version: 2, revalidate: ["press-kit"] };
        },
        list: () => ({ pages: [] }),
      }),
    );

    await user.type(screen.getByLabelText("Title"), "Press kit");
    await user.click(screen.getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Try again."));
    expect(toast.error).toHaveBeenCalledTimes(1);
    expect(replace).not.toHaveBeenCalled();

    // The officer fixes the title before trying again: the retry saves it.
    await user.type(screen.getByLabelText("Title"), " 2026");
    await user.click(screen.getByRole("button", { name: "Publish" }));

    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/portal/admin/pages/p9"),
    );
    expect(calls).toEqual([
      "create press-kit",
      "publish p9",
      "saveDraft p9",
      "publish p9",
    ]);
    expect(saved[0]).toMatchObject({ id: "p9", title: "Press kit 2026" });
    expect(toast.error).toHaveBeenCalledTimes(1);
    expect(toast.success).toHaveBeenCalledWith("Published at /press-kit.");
  });

  it("warns that the public site is slow to update, and still moves on, when the cache action throws after a publish", async () => {
    const user = userEvent.setup();
    revalidatePages.mockRejectedValueOnce(new Error("server action failed"));
    renderWithRpc(<PageEditor />, (router) =>
      router.service(PageService, {
        create: (request) => ({ id: "p9", slug: request.slug }),
        publish: () => ({
          slug: "press-kit",
          version: 1,
          revalidate: ["press-kit"],
        }),
        list: () => ({ pages: [] }),
      }),
    );

    await user.type(screen.getByLabelText("Title"), "Press kit");
    await user.click(screen.getByRole("button", { name: "Publish" }));

    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/portal/admin/pages/p9"),
    );
    expect(toast.success).toHaveBeenCalledWith("Published at /press-kit.");
    expect(toast.warning).toHaveBeenCalledWith(
      "The public site may take a moment to update.",
    );
    expect(toast.error).not.toHaveBeenCalled();
  });

  it("leaves the deleted page's editor even when the cache action throws", async () => {
    const user = userEvent.setup();
    revalidatePages.mockRejectedValueOnce(new Error("server action failed"));
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => live,
        versions: () => ({ versions: [] }),
        list: () => ({ pages: [] }),
        delete: () => ({
          id: "p1",
          slug: "notes",
          old: [],
          revalidate: ["notes"],
        }),
      }),
    );

    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await user.click(
      await screen.findByRole("button", { name: "Delete page" }),
    );

    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/portal/admin/pages"),
    );
    expect(toast.success).toHaveBeenCalledWith("Page deleted.");
    expect(toast.warning).toHaveBeenCalledWith(
      "The public site may take a moment to update.",
    );
    expect(toast.error).not.toHaveBeenCalled();
  });

  it("drops the page's addresses when it is deleted", async () => {
    const user = userEvent.setup();
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => live,
        versions: () => ({ versions: [] }),
        list: () => ({ pages: [] }),
        delete: () => ({
          id: "p1",
          slug: "notes",
          old: ["old-notes"],
          revalidate: ["notes", "old-notes"],
        }),
      }),
    );

    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await user.click(
      await screen.findByRole("button", { name: "Delete page" }),
    );

    await waitFor(() =>
      expect(replace).toHaveBeenCalledWith("/portal/admin/pages"),
    );
    expect(revalidatePages).toHaveBeenCalledWith(["notes", "old-notes"]);
  });

  it("says Go's own sentence when a save is refused", async () => {
    const user = userEvent.setup();
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => live,
        versions: () => ({ versions: [] }),
        saveDraft: () => {
          throw new ConnectError("That URL is taken.", Code.AlreadyExists);
        },
      }),
    );

    await user.click(await screen.findByRole("button", { name: "Save draft" }));

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith("That URL is taken."),
    );
    expect(revalidatePages).not.toHaveBeenCalled();
  });
});

describe("the version history on Go", () => {
  it("restores the version the officer picked as the next draft", async () => {
    const user = userEvent.setup();
    const restored: { id: string; number: number }[] = [];
    renderWithRpc(<PageHistory pageId="p1" />, (router) =>
      router.service(PageService, {
        versions: () => ({
          versions: [
            {
              number: 2,
              slug: "notes",
              title: "Notes",
              state: PageVersionState.LIVE,
              restoredFrom: 1,
              publishedAt: AT,
              updatedAt: AT,
              authorEmail: "ada@example.com",
            },
          ],
        }),
        restore: (request) => {
          restored.push(request);
          return { number: 3 };
        },
      }),
    );

    expect(
      await screen.findByText("restored from v1", { exact: false }),
    ).toBeTruthy();
    expect(screen.getByText("Live")).toBeTruthy();
    expect(screen.getByText(/ada@example.com/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Restore" }));
    await user.click(
      await screen.findByRole("button", { name: "Restore as draft" }),
    );

    await waitFor(() => expect(restored).toHaveLength(1));
    expect(restored[0]).toMatchObject({ id: "p1", number: 2 });
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        "Restored as draft v3. Publish it to make it live.",
      ),
    );
  });
});

describe("the page list on Go", () => {
  it("labels a page by what is live and what is only a draft", async () => {
    renderWithRpc(<PageList />, (router) =>
      router.service(PageService, {
        list: () => ({
          pages: [
            {
              id: "p1",
              slug: "notes",
              title: "Notes",
              published: true,
              hasDraft: true,
              updatedAt: AT,
            },
            {
              id: "p2",
              slug: "faq",
              title: "FAQ",
              published: false,
              hasDraft: true,
              updatedAt: AT,
            },
          ],
        }),
      }),
    );

    expect(
      await screen.findByText("Published, unpublished changes"),
    ).toBeTruthy();
    expect(screen.getByText("Draft")).toBeTruthy();
    expect(screen.getAllByText(/Nov 30, 2026/)).toHaveLength(2);
  });

  it("offers the first page where the list is empty, and keeps one New page link", async () => {
    renderWithRpc(<PageList />, (router) =>
      router.service(PageService, { list: () => ({ pages: [] }) }),
    );

    expect(await screen.findByText("No pages yet")).toBeTruthy();
    const links = screen.getAllByRole("link", { name: "New page" });
    expect(links).toHaveLength(1);
    expect(links[0]?.getAttribute("href")).toBe("/portal/admin/pages/new");
  });
});

describe("what the page editor says about the form", () => {
  const mount = () =>
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => live,
        versions: () => ({ versions: [] }),
      }),
    );

  it("says when the form holds text the draft does not, and stops when it is typed away", async () => {
    const user = userEvent.setup();
    mount();

    const title = await screen.findByLabelText("Title");
    expect(screen.queryByText("You have unsaved changes.")).toBeNull();

    await user.type(title, "!");
    expect(screen.getByText("You have unsaved changes.")).toBeTruthy();

    await user.keyboard("{Backspace}");
    expect(screen.queryByText("You have unsaved changes.")).toBeNull();
  });

  it("gives a bad URL its own message, tied to the field", async () => {
    const user = userEvent.setup();
    mount();

    const slug = await screen.findByLabelText("URL");
    await user.clear(slug);
    await user.type(slug, "Bad Slug");

    const problem = await screen.findByText(
      "Use lowercase letters, numbers, and single hyphens.",
    );
    expect(slug.getAttribute("aria-describedby")).toBe(problem.id);
    expect(slug.getAttribute("aria-invalid")).toBe("true");
    // The grey "Published at" line gives way to it.
    expect(screen.queryByText(/^Published at/)).toBeNull();
    expect(
      screen
        .getByRole("button", { name: "Save draft" })
        .hasAttribute("disabled"),
    ).toBe(true);

    await user.clear(slug);
    await user.type(slug, "notes-2");
    expect(screen.queryByText(problem.textContent!)).toBeNull();
    expect(slug.getAttribute("aria-describedby")).not.toBe(problem.id);
  });

  it("says why Save and Publish are held when the title is blank", async () => {
    const user = userEvent.setup();
    mount();

    await user.clear(await screen.findByLabelText("Title"));

    expect(screen.getByText("Add a title to save or publish.")).toBeTruthy();
    expect(
      screen.getByRole("button", { name: "Publish" }).hasAttribute("disabled"),
    ).toBe(true);
  });
});

describe("Go's answers as the page editor reads them", () => {
  it("names a version's state and leaves a missing author or restore as null", () => {
    const versions = toVersions({
      $typeName: "buzz.v1.PageServiceVersionsResponse",
      versions: [
        {
          $typeName: "buzz.v1.PageVersion",
          number: 2,
          slug: "notes",
          title: "Notes",
          createdAt: AT,
          updatedAt: AT,
          state: PageVersionState.LIVE,
          publishedAt: AT,
        },
        {
          $typeName: "buzz.v1.PageVersion",
          number: 3,
          slug: "notes",
          title: "Notes",
          restoredFrom: 1,
          createdAt: AT,
          updatedAt: AT,
          authorName: "Ada",
          state: PageVersionState.DRAFT,
        },
      ],
    });
    expect(versions.map((v) => v.state)).toEqual(["live", "draft"]);
    expect(versions[0]).toMatchObject({
      restoredFrom: null,
      authorName: null,
      authorEmail: null,
      publishedAt: new Date("2026-11-30T17:00:00Z"),
    });
    expect(versions[1]).toMatchObject({
      restoredFrom: 1,
      authorName: "Ada",
      publishedAt: null,
    });
  });

  it("refuses a page with no draft, which Go always sends", () => {
    expect(() =>
      toPage({
        $typeName: "buzz.v1.PageServiceByIdResponse",
        id: "p1",
        published: false,
        liveSlug: "",
        liveTitle: "",
        hasDraft: false,
        latestVersion: 0,
      }),
    ).toThrow("draft");
  });
});

describe("the page editor when the page is read again", () => {
  const mount = (byId: () => typeof live) =>
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId,
        versions: () => ({
          versions: [
            {
              number: 2,
              slug: "notes",
              title: "Notes",
              state: PageVersionState.LIVE,
              publishedAt: AT,
              updatedAt: AT,
            },
          ],
        }),
      }),
    );
  const disabled = (name: string) =>
    screen.getByRole("button", { name }).hasAttribute("disabled");

  it("keeps the typed text when someone else saved, says so, and loads theirs on request", async () => {
    const user = userEvent.setup();
    let page = live;
    const { queryClient } = mount(() => page);
    const title = await screen.findByLabelText<HTMLInputElement>("Title");
    await user.type(title, " draft");

    page = { ...live, draft: { ...live.draft, title: "Theirs" } };
    await act(() => queryClient.invalidateQueries());

    expect(
      await screen.findByText(/Someone else saved this page\./),
    ).toBeTruthy();
    expect(title.value).toBe("Notes draft");
    await user.click(
      screen.getByRole("button", { name: "Load their version" }),
    );
    expect(title.value).toBe("Theirs");
  });

  it("does not replace a version saved since the page was opened", async () => {
    const user = userEvent.setup();
    let page = { ...live, draft: { ...live.draft, revision: "r1" } };
    const sent: PageServiceSaveDraftRequest[] = [];
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => page,
        versions: () => ({ versions: [] }),
        list: () => ({ pages: [] }),
        saveDraft: (request) => {
          sent.push(request);
          if (request.expectedRevision !== page.draft.revision)
            throw new ConnectError("Refused.", Code.Aborted);
          const revision = `r${sent.length + 1}`;
          const { title } = request;
          page = { ...page, draft: { ...page.draft, title, revision } };
          return { number: 3, revision };
        },
      }),
    );
    const title = await screen.findByLabelText<HTMLInputElement>("Title");
    const save = async () => {
      const button = screen.getByRole("button", { name: "Save draft" });
      await waitFor(() => expect(button.hasAttribute("disabled")).toBe(false));
      await user.click(button);
    };
    await user.type(title, " a");
    await save();
    await user.type(title, "b");
    await save();
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent.map((request) => request.expectedRevision)).toEqual([
      "r1",
      "r2",
    ]);

    page = {
      ...page,
      draft: { ...page.draft, title: "Theirs", revision: "other" },
    };
    await user.type(title, "c");
    await save();

    expect(
      await screen.findByText(/Someone else saved this page\. Copy your text/),
    ).toBeTruthy();
    expect(title.value).toBe("Notes abc");
    expect(page.draft.title).toBe("Theirs");
  });

  it("goes on saving after a save whose answer was lost", async () => {
    const user = userEvent.setup();
    let page = { ...live, draft: { ...live.draft, revision: "r0" } };
    const expected: string[] = [];
    renderWithRpc(<PageEditor pageId="p1" />, (router) =>
      router.service(PageService, {
        byId: () => page,
        versions: () => ({ versions: [] }),
        list: () => ({ pages: [] }),
        saveDraft: ({ title, expectedRevision }) => {
          expected.push(expectedRevision);
          const revision = `r${expected.length}`;
          page = { ...page, draft: { ...page.draft, title, revision } };
          if (expected.length === 1)
            throw new ConnectError("Lost.", Code.Unavailable);
          return { number: 3, revision };
        },
      }),
    );
    const title = await screen.findByLabelText<HTMLInputElement>("Title");
    const save = () => screen.getByRole("button", { name: "Save draft" });
    await user.type(title, " a");
    await user.click(save());
    await user.type(title, "b");
    await waitFor(() => expect(save().hasAttribute("disabled")).toBe(false));
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(screen.queryByText(/Someone else saved/)).toBeNull();
    await user.click(save());
    await waitFor(() => expect(expected).toEqual(["r0", "r1"]));
    expect(title.value).toBe("Notes ab");
  });

  it("keeps the form when reading it again fails", async () => {
    const user = userEvent.setup();
    let down = false;
    const { queryClient } = mount(() => {
      if (down)
        throw new ConnectError("Backend unavailable.", Code.Unavailable);
      return live;
    });
    const title = await screen.findByLabelText<HTMLInputElement>("Title");
    await user.type(title, " draft");

    down = true;
    await act(() => queryClient.invalidateQueries());
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)));

    expect(screen.getByLabelText<HTMLInputElement>("Title").value).toBe(
      "Notes draft",
    );
  });

  it("holds Unpublish and Restore while there are unsaved edits", async () => {
    const user = userEvent.setup();
    mount(() => live);
    const title = await screen.findByLabelText("Title");
    await screen.findByRole("button", { name: "Restore" });
    expect(disabled("Unpublish")).toBe(false);

    await user.type(title, "!");

    expect(disabled("Unpublish")).toBe(true);
    expect(disabled("Restore")).toBe(true);
    expect(screen.getByText("Save first to unpublish.")).toBeTruthy();
    expect(screen.getByText("Save first to restore.")).toBeTruthy();
  });
});
