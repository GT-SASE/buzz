"use client";

import { sectionTitle } from "~/app/portal/_components/styles";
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
    <details className="group min-w-0">
      <summary className="text-navy-deep hover:bg-cream min-h-11 cursor-pointer py-4">
        <h2 className={`${sectionTitle} inline`}>{title}</h2>
        {/* The section's form marks itself, so a closed section says so too. */}
        <span className="bg-dino-pale text-navy ml-3 hidden rounded-sm px-2 py-1 align-middle text-[0.8125rem] font-bold group-has-data-unsaved:inline-block">
          Unsaved changes
        </span>
        {note && <p className="text-ink-muted text-body-sm mt-1">{note}</p>}
      </summary>
      <div className="pt-2 pb-6">{children}</div>
    </details>
  );
}

/** `defaults` is the text built into the site. */
export function SiteContentEditor({ defaults }: { defaults: SiteSections }) {
  return (
    <div className="divide-sand border-sand grid divide-y border-y">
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
