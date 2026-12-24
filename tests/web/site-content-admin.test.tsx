/**
 * The officer's forms: they start from the code's text, save a whole section
 * with the version they read, and keep what was typed when the save is refused.
 */
import { create } from "@bufbuild/protobuf";
import { Code, ConnectError, type ConnectRouter } from "@connectrpc/connect";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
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

import { ViolationsSchema } from "../../packages/contract/src/gen/buf/validate/validate_pb";
import {
  SiteContentSchema,
  SiteContentService,
  type SiteContentServiceSaveRequest,
} from "../../packages/contract/src/gen/buzz/v1/site_content_pb";
import { renderWithRpc } from "../helpers/rpc";
import { fakeSiteContent } from "../helpers/site-content";

fakeSiteContent();
const toast = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
mock.module("sonner", () => ({ toast }));
const revalidate = vi.fn(() => Promise.resolve());
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/site-content/revalidate-site-content",
  () => ({ revalidateSiteContent: revalidate }),
);
mock.module("next/image", () => ({
  default: ({ src }: { src: unknown }) => (
    // eslint-disable-next-line @next/next/no-img-element -- stands in for next/image
    <img src={String(src)} alt="" />
  ),
}));

const { siteContentDefaults } =
  await import("../../sites/web/src/data/site-content");
const { SiteContentEditor } =
  await import("../../sites/web/src/app/portal/(member)/admin/site-content/site-content-editor");

/** What Go has stored, by section, and every save it was sent. */
let stored: Map<string, { version: number; content: object }>;
let sent: SiteContentServiceSaveRequest[];
let refusal: ConnectError | null;

const go = (router: ConnectRouter) =>
  router.service(SiteContentService, {
    get: ({ section }) => {
      const row = stored.get(section);
      return row
        ? {
            version: row.version,
            content: create(SiteContentSchema, row.content),
          }
        : {};
    },
    save: (request) => {
      sent.push(request);
      if (refusal) throw refusal;
      return { version: request.expectedVersion + 1 };
    },
  });

const originalFetch = globalThis.fetch;

beforeEach(() => {
  stored = new Map();
  sent = [];
  refusal = null;
  toast.success.mockClear();
  toast.error.mockClear();
  revalidate.mockClear();
});

afterEach(() => {
  cleanup();
  globalThis.fetch = originalFetch;
});

/** Renders the page and answers the form of the section titled `title`. */
async function open(title: string) {
  renderWithRpc(<SiteContentEditor defaults={siteContentDefaults} />, go);
  const panel = screen
    .getByRole("heading", { name: title, hidden: true })
    .closest("details")!;
  const save = await within(panel).findByRole("button", {
    name: /^Save /,
    hidden: true,
  });
  return { panel, form: within(panel), save, user: userEvent.setup() };
}

const values = (panel: HTMLElement, selector: string) =>
  [...panel.querySelectorAll<HTMLInputElement>(selector)].map(
    (field) => field.value,
  );

const saved = (i = 0) => sent[i]!.content!.section;

describe("a section nobody has saved", () => {
  it("starts from the text in the code and saves with version 0", async () => {
    const { panel, form, save, user } = await open("FAQ");

    expect(
      form.getByText("Showing the text built into the site."),
    ).toBeTruthy();
    expect(values(panel, 'input[id^="faq-q-"]')).toEqual(
      siteContentDefaults.faq.items.map((item) => item.q),
    );
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.expectedVersion).toBe(0);
    expect(saved().case).toBe("faq");
    expect(saved().value).toMatchObject(siteContentDefaults.faq);
    await waitFor(() => expect(revalidate).toHaveBeenCalledTimes(1));
    expect(toast.success).toHaveBeenCalledTimes(1);
  });
});

describe("after a save", () => {
  it("keeps the form and its focus, and the next save names the new version", async () => {
    const { panel, save, user } = await open("Sponsor tiers");
    await user.click(save);
    await waitFor(() => expect(toast.success).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(save.getAttribute("aria-disabled")).toBeNull());
    expect(save.isConnected).toBe(true);
    expect(document.activeElement).toBe(save);

    await user.type(panel.querySelector("#tier-amount-0")!, "!");
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.expectedVersion).toBe(1);
  });
});

describe("list rows", () => {
  it("add, move and remove, and save in the order shown", async () => {
    stored.set("sponsorTiers", {
      version: 3,
      content: {
        section: {
          case: "sponsorTiers",
          value: {
            tiers: [
              { tier: "A", amount: "1", perks: ["first", "second"] },
              { tier: "B", amount: "2", perks: [] },
            ],
          },
        },
      },
    });
    const { panel, form, save, user } = await open("Sponsor tiers");
    const button = (name: string) =>
      form.getByRole("button", { name, hidden: true });

    await user.click(button("Move up , tier 2"));
    await user.click(button("Remove perk 1"));
    await user.click(button("Add tier"));
    await user.type(panel.querySelector("#tier-name-2")!, "C");
    await user.type(panel.querySelector("#tier-amount-2")!, "3");
    expect(form.getByText("You have unsaved changes.")).toBeTruthy();
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.expectedVersion).toBe(3);
    expect(saved().value).toMatchObject({
      tiers: [
        { tier: "B", amount: "2", perks: [] },
        { tier: "A", amount: "1", perks: ["second"] },
        { tier: "C", amount: "3", perks: [] },
      ],
    });
  });

  it("can all be removed, which saves an empty list", async () => {
    const { form, save, user } = await open("Sponsor tiers");
    for (const i of [3, 2, 1]) {
      await user.click(
        form.getByRole("button", { name: `Remove tier ${i}`, hidden: true }),
      );
    }
    expect(form.getByText("None yet.")).toBeTruthy();
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(saved().value).toMatchObject({ tiers: [] });
  });
});

describe("a refused save", () => {
  it("lists what Go said and keeps what was typed", async () => {
    refusal = new ConnectError(
      "validation error",
      Code.InvalidArgument,
      undefined,
      [
        {
          desc: ViolationsSchema,
          value: {
            violations: [
              { message: "Fill in the gallery heading." },
              { message: "Fill in the description of photo 1." },
            ],
          },
        },
      ],
    );
    const { panel, form, save, user } = await open("Trip gallery");
    const lead = panel.querySelector<HTMLTextAreaElement>("#gallery-lead")!;
    await user.clear(lead);
    await user.type(lead, "Typed.");
    await user.click(save);

    expect(
      await form.findByText("Fill in the description of photo 1."),
    ).toBeTruthy();
    expect(lead.value).toBe("Typed.");
    expect(revalidate).not.toHaveBeenCalled();
  });

  it("as stale says so, and loads their version when asked", async () => {
    const { panel, form, save, user } = await open("Social links");
    // Another officer saves while this form is open.
    stored.set("links", {
      version: 1,
      content: {
        section: {
          case: "links",
          value: {
            socials: [
              { id: "other", label: "Theirs", href: "https://x.example" },
            ],
          },
        },
      },
    });
    refusal = new ConnectError(
      "Someone else saved this section after you opened it. Load their version, then make your change again.",
      Code.Aborted,
    );
    await user.click(save);

    const load = await form.findByRole("button", {
      name: "Load their version",
      hidden: true,
    });
    expect(save.getAttribute("aria-disabled")).toBe("true");
    expect(values(panel, 'input[id^="link-label-"]')).toHaveLength(
      siteContentDefaults.links.socials.length,
    );
    await user.click(load);

    await waitFor(() =>
      expect(values(panel, 'input[id^="link-label-"]')).toEqual(["Theirs"]),
    );
    expect(
      form.queryByRole("button", { name: "Load their version", hidden: true }),
    ).toBeNull();
    expect(document.activeElement).toBe(save);
  });
});

describe("a gallery photo", () => {
  it("is added by uploading it through the page image route", async () => {
    const upload = vi.fn(async () =>
      Response.json({ url: "/page-image/new-1" }, { status: 201 }),
    );
    globalThis.fetch = upload as unknown as typeof fetch;
    stored.set("gallery", {
      version: 1,
      content: {
        section: { case: "gallery", value: { heading: "Trip", photos: [] } },
      },
    });
    const { panel, save, user } = await open("Trip gallery");

    await user.upload(
      panel.querySelector<HTMLInputElement>('input[type="file"]')!,
      new File(["x"], "a.png", { type: "image/png" }),
    );
    await waitFor(() =>
      expect(panel.querySelector("#photo-alt-0")).not.toBeNull(),
    );
    expect(upload).toHaveBeenCalledWith(
      "/api/admin/page-image",
      expect.objectContaining({ method: "POST" }),
    );
    await user.type(panel.querySelector("#photo-alt-0")!, "A booth.");
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(saved().value).toMatchObject({
      photos: [{ src: "/page-image/new-1", alt: "A booth." }],
    });
  });
});
