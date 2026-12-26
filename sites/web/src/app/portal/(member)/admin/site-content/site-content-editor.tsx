"use client";

import type { SiteSections } from "~/lib/site-content";
import { SectionEditor } from "./section-editor";
import {
  faqSpec,
  gallerySpec,
  linkSpec,
  programSpec,
  sponsorSpec,
  tierSpec,
} from "./sections";

/**
 * A closed section keeps its form mounted, so what is typed in it stays when
 * another is opened.
 */
function Panel({
  title,
  note,
  children,
}: {
  title: string;
  note?: string;
  children: React.ReactNode;
}) {
  return (
    <details className="group border-navy-deep min-w-0 rounded-[1.125rem] border-2 bg-white">
      <summary className="text-navy-deep min-h-11 cursor-pointer rounded-[1.125rem] px-5 py-4">
        <h2 className="inline text-xl font-black tracking-tight">{title}</h2>
        {/* The section's form marks itself, so a closed section says so too. */}
        <span className="bg-gold-bright ml-3 hidden rounded-full px-3 py-1 align-middle text-xs font-bold group-has-data-unsaved:inline-block">
          Unsaved changes
        </span>
        {note && <p className="text-ink-muted text-body-sm mt-1">{note}</p>}
      </summary>
      <div className="border-navy-deep border-t-2 p-4 sm:p-5">{children}</div>
    </details>
  );
}

/** `defaults` is the text built into the site. */
export function SiteContentEditor({ defaults }: { defaults: SiteSections }) {
  return (
    <div className="grid gap-4">
      <Panel title="FAQ">
        <SectionEditor spec={faqSpec} fallback={defaults.faq} />
      </Panel>
      <Panel
        title="Sponsor tiers"
        note="The first tier is shown as the signature one."
      >
        <SectionEditor spec={tierSpec} fallback={defaults.sponsorTiers} />
      </Panel>
      <Panel title="Sponsors and packet">
        <SectionEditor spec={sponsorSpec} fallback={defaults.sponsors} />
      </Panel>
      <Panel title="Social links">
        <SectionEditor spec={linkSpec} fallback={defaults.links} />
      </Panel>
      <Panel title="Programs">
        <SectionEditor spec={programSpec} fallback={defaults.programs} />
      </Panel>
      <Panel title="Trip gallery">
        <SectionEditor spec={gallerySpec} fallback={defaults.gallery} />
      </Panel>
    </div>
  );
}
