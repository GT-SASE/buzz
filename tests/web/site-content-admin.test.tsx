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

/**
 * What Go has stored, by section, and every save it was sent. A row with no
 * content is one Go cannot read.
 */
let stored: Map<string, { version: number; content?: object }>;
/** The versions saved before the stored one, oldest first. */
let earlier: Map<string, { version: number; content: object }[]>;
let sent: SiteContentServiceSaveRequest[];
let refusal: ConnectError | null;
/** A save waits for this, when set, and a read for `holdReads`. */
let hold: Promise<void> | null;
let holdReads: Promise<void> | null;
let readFails: boolean;

const go = (router: ConnectRouter) =>
  router.service(SiteContentService, {
    get: async ({ section, before }) => {
      await holdReads;
      if (readFails) throw new ConnectError("Down.", Code.Unavailable);
      const row = before
        ? earlier.get(section)?.findLast((old) => old.version < before)
        : stored.get(section);
      return row
        ? {
            version: row.version,
            content: row.content && create(SiteContentSchema, row.content),
          }
        : {};
    },
    save: async (request) => {
      sent.push(request);
      await hold;
      if (refusal) throw refusal;
      return { version: request.expectedVersion + 1 };
    },
  });

const originalFetch = globalThis.fetch;

beforeEach(() => {
  stored = new Map();
  earlier = new Map();
  sent = [];
  refusal = null;
  hold = null;
  holdReads = null;
  readFails = false;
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

/** A stored sponsor tiers document with one tier. */
const tiers = (name: string) => ({
  section: {
    case: "sponsorTiers",
    value: { tiers: [{ tier: name, amount: "1", perks: [] }] },
  },
});

describe("a section nobody has saved", () => {
  it("starts from the text in the code and saves with version 0", async () => {
    const { panel, form, save, user } = await open("FAQ");

    expect(
      form.getByText("Showing the text built into the site."),
    ).toBeTruthy();
    expect(values(panel, 'input[id^="faq-q-"]')).toEqual(
      siteContentDefaults.faq.items.map((item) => item.q),
    );
    await user.type(panel.querySelector("#faq-a-0")!, "!");
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.expectedVersion).toBe(0);
    expect(saved().case).toBe("faq");
    const [first, ...rest] = siteContentDefaults.faq.items;
    expect(saved().value).toMatchObject({
      items: [{ a: `${first!.a}!` }, ...rest],
    });
    await waitFor(() => expect(revalidate).toHaveBeenCalledTimes(1));
    expect(toast.success).toHaveBeenCalledTimes(1);
  });
});

const held = (button: HTMLElement) =>
  button.getAttribute("aria-disabled") === "true";

describe("a section nothing was changed in", () => {
  it("cannot be saved, so the code's text is not fixed by accident", async () => {
    const { panel, form, save, user } = await open("FAQ");

    expect(held(save)).toBe(true);
    await user.click(save);
    expect(sent).toHaveLength(0);

    const answer = panel.querySelector("#faq-a-0")!;
    await user.type(answer, "!");
    expect(held(save)).toBe(false);
    await user.type(answer, "{Backspace}");
    expect(held(save)).toBe(true);
    expect(form.queryByText("You have unsaved changes.")).toBeNull();
  });
});

describe("after a save", () => {
  const amount = (panel: HTMLElement) =>
    panel.querySelector<HTMLInputElement>("#tier-amount-0")!;

  it("keeps the form and its focus, and the next save names the new version", async () => {
    const { panel, save, user } = await open("Sponsor tiers");
    await user.type(amount(panel), "!");
    await user.click(save);
    await waitFor(() => expect(toast.success).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(save.textContent).toBe("Save tiers"));
    expect(save.isConnected).toBe(true);
    expect(document.activeElement).toBe(save);

    await user.type(amount(panel), "?");
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.expectedVersion).toBe(1);
  });

  it("keeps what was typed while the save ran", async () => {
    const { promise, resolve: release } = Promise.withResolvers<void>();
    hold = promise;
    const { panel, form, save, user } = await open("Sponsor tiers");
    await user.type(amount(panel), "!");
    await user.click(save);
    await user.type(amount(panel), "?");
    release();
    await waitFor(() => expect(toast.success).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(save.textContent).toBe("Save tiers"));

    expect(amount(panel).value).toBe("$5,000+!?");
    expect(form.getByText("You have unsaved changes.")).toBeTruthy();
    await user.click(save);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.expectedVersion).toBe(1);
  });

  it("counts as saved before the section is read again", async () => {
    const { panel, form, save, user } = await open("Sponsor tiers");
    await user.type(amount(panel), "!");
    const { promise, resolve: release } = Promise.withResolvers<void>();
    holdReads = promise;
    await user.click(save);

    // The save has answered; the read that follows it has not.
    await waitFor(() =>
      expect(form.queryByText("You have unsaved changes.")).toBeNull(),
    );
    expect(save.textContent).toBe("Saving...");
    const notice = () =>
      form.queryByRole("button", { name: "Load their version", hidden: true });
    expect(notice()).toBeNull();
    stored.set("sponsorTiers", { version: 1, content: tiers("Mine") });
    release();
    await waitFor(() => expect(save.textContent).toBe("Save tiers"));
    expect(notice()).toBeNull();
  });

  it("says someone else saved when they did before that read", async () => {
    const { panel, form, save, user } = await open("Sponsor tiers");
    await user.type(amount(panel), "!");
    const { promise, resolve: release } = Promise.withResolvers<void>();
    holdReads = promise;
    await user.click(save);
    await waitFor(() => expect(sent).toHaveLength(1));
    // This save made version 1. Theirs lands before it is read back.
    stored.set("sponsorTiers", { version: 2, content: tiers("Theirs") });
    release();

    await form.findByRole("button", {
      name: "Load their version",
      hidden: true,
    });
    expect(held(save)).toBe(true);
  });

  it("changes nothing when reading the section again fails", async () => {
    const { panel, form, save, user } = await open("Sponsor tiers");
    await user.type(amount(panel), "!");
    readFails = true;
    await user.click(save);
    await waitFor(() => expect(toast.success).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(save.textContent).toBe("Save tiers"));

    expect(amount(panel).value).toBe("$5,000+!");
    expect(
      form.queryByRole("button", { name: "Load their version", hidden: true }),
    ).toBeNull();
    await user.type(amount(panel), "?");
    await user.click(save);
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(sent[1]!.expectedVersion).toBe(1);
  });
});

describe("a saved section that cannot be read", () => {
  it("can be saved as it is shown, which replaces it", async () => {
    stored.set("sponsorTiers", { version: 3 });
    const { form, save, user } = await open("Sponsor tiers");

    expect(
      form.getByText("Showing the text built into the site."),
    ).toBeTruthy();
    expect(held(save)).toBe(false);
    await user.click(save);

    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.expectedVersion).toBe(3);
    await waitFor(() => expect(save.textContent).toBe("Save tiers"));
    expect(held(save)).toBe(true);
  });
});

describe("unsaved changes", () => {
  const warns = () => {
    const leaving = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(leaving);
    return leaving.defaultPrevented;
  };

  it("mark their section and hold the page open until they are saved", async () => {
    const { panel, save, user } = await open("Sponsor tiers");
    expect(panel.querySelector("form[data-unsaved]")).toBeNull();
    expect(warns()).toBe(false);

    await user.type(panel.querySelector("#tier-amount-0")!, "!");
    expect(panel.querySelector("form[data-unsaved]")).not.toBeNull();
    expect(panel.querySelector("summary")?.textContent).toContain(
      "Unsaved changes",
    );
    expect(warns()).toBe(true);

    await user.click(save);
    await waitFor(() =>
      expect(panel.querySelector("form[data-unsaved]")).toBeNull(),
    );
    expect(warns()).toBe(false);
  });
});

describe("the previous version", () => {
  const names = (panel: HTMLElement) =>
    values(panel, 'input[id^="tier-name-"]');
  const previous = (form: ReturnType<typeof within>) =>
    form.getByRole("button", { name: "Load previous version", hidden: true });

  async function load(
    form: ReturnType<typeof within>,
    user: ReturnType<typeof userEvent.setup>,
  ) {
    await user.click(previous(form));
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Load it" }));
  }

  it("fills the form, one version further back each time, and saves over the live one", async () => {
    stored.set("sponsorTiers", { version: 3, content: tiers("Third") });
    earlier.set("sponsorTiers", [
      { version: 1, content: tiers("First") },
      { version: 2, content: tiers("Second") },
    ]);
    const { panel, form, save, user } = await open("Sponsor tiers");

    await load(form, user);
    await waitFor(() => expect(names(panel)).toEqual(["Second"]));
    expect(sent).toHaveLength(0);
    await load(form, user);
    await waitFor(() => expect(names(panel)).toEqual(["First"]));
    await load(form, user);
    await waitFor(() =>
      expect(names(panel)).toEqual(
        siteContentDefaults.sponsorTiers.tiers.map((tier) => tier.tier),
      ),
    );
    expect(held(previous(form))).toBe(true);

    await user.click(save);
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]!.expectedVersion).toBe(3);
  });

  it("is not offered for a section nobody has saved", async () => {
    const { form } = await open("Sponsor tiers");
    expect(held(previous(form))).toBe(true);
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

describe("a removed row", () => {
  const names = (panel: HTMLElement) =>
    values(panel, 'input[id^="tier-name-"]');
  const undo = (form: ReturnType<typeof within>) =>
    form.queryByRole("button", { name: /^Undo/, hidden: true });

  it("leaves focus on the next row, or on Add when it was the last, and can be undone", async () => {
    const { panel, form, user } = await open("Sponsor tiers");
    const button = (name: string) =>
      form.getByRole("button", { name, hidden: true });
    const [first, second, third] = names(panel);

    await user.click(button("Remove tier 1"));
    expect(names(panel)).toEqual([second!, third!]);
    expect(document.activeElement?.tagName).toBe("FIELDSET");
    expect(document.activeElement?.querySelector("input")?.value).toBe(second!);

    await user.click(button("Remove tier 2"));
    expect(document.activeElement).toBe(button("Add tier"));

    await user.click(button("Undo remove , tier 2"));
    expect(names(panel)).toEqual([second!, third!]);
    await user.click(button("Undo remove , tier 1"));
    expect(names(panel)).toEqual([first!, second!, third!]);
    expect(undo(form)).toBeNull();
    expect(form.queryByText("You have unsaved changes.")).toBeNull();
  });

  it("cannot be brought back after the next save", async () => {
    const { form, save, user } = await open("Sponsor tiers");
    await user.click(
      form.getByRole("button", { name: "Remove tier 3", hidden: true }),
    );
    expect(undo(form)).not.toBeNull();
    await user.click(save);
    await waitFor(() => expect(undo(form)).toBeNull());
  });
});

describe("a new link", () => {
  it("has no kind until one is chosen", async () => {
    const { panel, form, user } = await open("Social links");
    await user.click(
      form.getByRole("button", { name: "Add link", hidden: true }),
    );
    const kinds = panel.querySelectorAll<HTMLSelectElement>(
      'select[id^="link-kind-"]',
    );
    const added = kinds[kinds.length - 1]!;

    expect(added.value).toBe("");
    expect(added.required).toBe(true);
    expect(added.validity.valid).toBe(false);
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
    await user.type(panel.querySelector("#link-label-0")!, "!");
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
