/**
 * The public pages with what an officer saved: an emptied list takes its part of
 * the page with it, and nothing is left pointing at it.
 */
import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, mock } from "bun:test";

import { fakeSiteContent } from "../helpers/site-content";

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));
mock.module("next/image", () => ({
  default: ({ src, alt }: { src: unknown; alt: string }) => (
    // eslint-disable-next-line @next/next/no-img-element -- stands in for next/image
    <img src={String(src)} alt={alt} />
  ),
}));

const { rows, query } = fakeSiteContent();
mock.module("~/data/committee-recruiting", () => ({
  getCommitteeRecruiting: async () => null,
  listNames: (names: string[]) => names.join(", "),
}));

const { default: FaqPage } = await import("~/app/(marketing)/faq/page");
const { default: JoinPage } = await import("~/app/(marketing)/join/page");
const { default: SponsorsPage } =
  await import("~/app/(marketing)/sponsors/page");
const { default: ContactPage } = await import("~/app/(marketing)/contact/page");
const { default: ProgramsPage } =
  await import("~/app/(marketing)/programs/page");
const { default: DiscordPage } = await import("~/app/(marketing)/discord/page");
const { SiteFooterSlot } = await import("~/components/site/site-footer-slot");

afterEach(cleanup);

const graphs = (container: HTMLElement) =>
  [...container.querySelectorAll('script[type="application/ld+json"]')].map(
    (script) => JSON.parse(script.textContent ?? "{}") as { "@type": string },
  );

const heading = (name: string | RegExp) =>
  screen.queryByRole("heading", { name });
const link = (name: string | RegExp) => screen.queryByRole("link", { name });

describe("an emptied FAQ", () => {
  it("leaves /faq with no headings and no FAQPage JSON-LD", async () => {
    rows.set("faq", { items: [] });
    const { container } = render(await FaqPage());

    expect(container.querySelectorAll("details")).toHaveLength(0);
    expect(heading("Joining & membership")).toBeNull();
    expect(link("Joining & membership")).toBeNull();
    expect(link("Another question?")).not.toBeNull();
    expect(graphs(container).map((graph) => graph["@type"])).toEqual([
      "BreadcrumbList",
    ]);
  });

  it("drops the questions from /join", async () => {
    rows.set("faq", { items: [] });
    const { container } = render(await JoinPage());

    expect(heading("Common questions.")).toBeNull();
    expect(graphs(container).map((graph) => graph["@type"])).toEqual([
      "BreadcrumbList",
    ]);
  });

  it("shows a saved question under its heading, as text", async () => {
    rows.set("faq", {
      items: [
        {
          id: "cost",
          q: "Any <b>dues</b>?",
          a: "<img src=x>",
          group: "chapter",
          onJoin: true,
        },
      ],
    });
    const { container } = render(await FaqPage());

    expect(heading("Meetings, points & updates")).not.toBeNull();
    expect(heading("Joining & membership")).toBeNull();
    expect(container.querySelector("#cost summary h3")?.textContent).toBe(
      "Any <b>dues</b>?",
    );
    expect(container.querySelector("#cost img, #cost b")).toBeNull();
  });
});

describe("emptied sponsor tiers", () => {
  it("leave /sponsors with no tier section and nothing that points at it", async () => {
    rows.set("sponsorTiers", { tiers: [] });
    render(await SponsorsPage());

    expect(heading("Pick a level, or ask for something custom.")).toBeNull();
    expect(link("See the tiers")).toBeNull();
  });

  it("leave /contact without the button to them", async () => {
    rows.set("sponsorTiers", { tiers: [] });
    render(await ContactPage());

    expect(link("See the tiers")).toBeNull();
    expect(link(/sponsorship packet/)).not.toBeNull();
  });

  it("with no perks, say only the name and the amount", async () => {
    rows.set("sponsorTiers", {
      tiers: [{ tier: "Platinum", amount: "$9,000", perks: [] }],
    });
    render(await SponsorsPage());

    expect(heading("Platinum")).not.toBeNull();
    expect(screen.queryByText("Includes")).toBeNull();
  });

  it("are replaced by the saved ones otherwise", async () => {
    rows.set("sponsorTiers", {
      tiers: [{ tier: "Platinum", amount: "$9,000", perks: ["A dinner"] }],
    });
    render(await SponsorsPage());

    expect(heading("Platinum")).not.toBeNull();
    expect(link("Start with Platinum")).not.toBeNull();
    expect(heading("Buzz")).toBeNull();
  });
});

describe("an emptied gallery", () => {
  it("leaves /programs without its section", async () => {
    rows.set("gallery", { heading: "Trip", lead: "Lead.", photos: [] });
    render(await ProgramsPage());

    expect(heading("Trip")).toBeNull();
    expect(heading("Seattle, October 2026.")).toBeNull();
    expect(heading("Professional Development")).not.toBeNull();
  });

  it("is replaced by the saved photos, with their descriptions", async () => {
    rows.set("gallery", {
      heading: "Denver.",
      lead: "A new trip.",
      photos: [{ src: "/page-image/abc", alt: "Members at a booth." }],
    });
    render(await ProgramsPage());

    expect(heading("Denver.")).not.toBeNull();
    expect(
      screen
        .getByRole("img", { name: "Members at a booth." })
        .getAttribute("src"),
    ).toBe("/page-image/abc");
  });
});

describe("emptied social links", () => {
  it("leave the footer with no Connect column and the JSON-LD with no profiles", async () => {
    rows.set("links", { socials: [], committeeDiscord: "" });
    const { container } = render(await SiteFooterSlot({}));

    expect(heading("Connect")).toBeNull();
    expect(graphs(container)).toEqual([
      expect.objectContaining({ sameAs: [] }),
    ]);
  });

  it("leave /discord with no invite and no code to scan", async () => {
    rows.set("links", { socials: [], committeeDiscord: "" });
    render(await DiscordPage());

    expect(link(/Join the server/)).toBeNull();
    expect(screen.queryByRole("img", { name: /QR code/ })).toBeNull();
    expect(
      screen.getByText(/The invite link is not up right now/),
    ).toBeTruthy();
  });

  it("are replaced by the saved ones in the footer, with the packet", async () => {
    rows.set("links", {
      socials: [{ id: "other", label: "Blog", href: "https://blog.example/" }],
      committeeDiscord: "",
    });
    rows.set("sponsors", {
      sponsors: [],
      packet: "https://files.example/packet.pdf",
    });
    const { container } = render(await SiteFooterSlot({}));

    expect(link(/Blog/)?.getAttribute("href")).toBe("https://blog.example/");
    expect(link(/Instagram/)).toBeNull();
    expect(link(/Download the sponsorship packet/)?.getAttribute("href")).toBe(
      "https://files.example/packet.pdf",
    );
    expect(graphs(container)).toEqual([
      expect.objectContaining({ sameAs: ["https://blog.example/"] }),
    ]);
  });
});

describe("a database error", () => {
  it("fails the render, so Next keeps the last good page", async () => {
    query.mockImplementationOnce(async () => {
      throw new Error("connect ECONNREFUSED");
    });
    await expect(SiteFooterSlot({})).rejects.toThrow("ECONNREFUSED");
  });
});
