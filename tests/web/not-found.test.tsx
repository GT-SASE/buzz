import { cleanup, render } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, mock } from "bun:test";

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

// The slot reads the banner from the database; chrome counts do not need it.
mock.module(
  "../../sites/web/src/components/site/announcement-slot.tsx",
  () => ({
    AnnouncementSlot: () => null,
  }),
);

const { SiteFooter } =
  await import("../../sites/web/src/components/site/site-footer");
// The slot reads the officers' links; the footer it draws is the one counted.
mock.module("../../sites/web/src/components/site/site-footer-slot.tsx", () => ({
  SiteFooterSlot: ({ dino }: { dino?: boolean }) => (
    <SiteFooter dino={dino} socials={[]} packet={null} />
  ),
}));

const { default: MarketingLayout } =
  await import("../../sites/web/src/app/(marketing)/layout");
const { default: MarketingNotFound } =
  await import("../../sites/web/src/app/(marketing)/not-found");
const { default: RootNotFound } =
  await import("../../sites/web/src/app/not-found");

afterEach(cleanup);

/** The landmarks and skip link a visitor's assistive tech would count. */
function chrome(container: HTMLElement) {
  return {
    navs: container.querySelectorAll("nav").length,
    mains: container.querySelectorAll("main").length,
    footers: container.querySelectorAll("footer").length,
    skipLinks: container.querySelectorAll('a[href="#content"]').length,
    nestedMains: container.querySelectorAll("main main").length,
    h1s: container.querySelectorAll("h1").length,
  };
}

describe("404 pages", () => {
  it("(marketing) not-found renders the body with no chrome of its own", () => {
    const { container, getByText } = render(<MarketingNotFound />);

    expect(chrome(container)).toEqual({
      navs: 0,
      mains: 0,
      footers: 0,
      skipLinks: 0,
      nestedMains: 0,
      h1s: 1,
    });
    expect(getByText("We could not find that page.")).toBeTruthy();
    expect(getByText("Back home").closest("a")?.getAttribute("href")).toBe("/");
    expect(getByText("See events").closest("a")?.getAttribute("href")).toBe(
      "/events",
    );
  });

  it("notFound() inside the (marketing) layout shows one nav, main, footer and skip link", () => {
    const { container } = render(
      <MarketingLayout>
        <MarketingNotFound />
      </MarketingLayout>,
    );

    expect(chrome(container)).toEqual({
      navs: 1,
      mains: 1,
      footers: 1,
      skipLinks: 1,
      nestedMains: 0,
      h1s: 1,
    });
  });

  it("the root not-found, for URLs outside every route, mounts the chrome once", () => {
    const { container, getByText } = render(<RootNotFound />);

    expect(chrome(container)).toEqual({
      navs: 1,
      mains: 1,
      footers: 1,
      skipLinks: 1,
      nestedMains: 0,
      h1s: 1,
    });
    expect(getByText("We could not find that page.")).toBeTruthy();
  });
});
