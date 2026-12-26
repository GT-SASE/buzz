import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
import { HydrateClient } from "~/rpc/hydrate";
import { load, prefetch } from "~/rpc/server";
import AdminLoading from "../loading";
import { CommitteeAdmin } from "./committee-admin";
import { defaultCycle } from "./default-cycle";

export const metadata: Metadata = { title: "Committees" };

export default function AdminCommitteesPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminCommitteesBody />
    </Suspense>
  );
}

async function AdminCommitteesBody() {
  const cycles = await load(CommitteeService.method.cycles, {});
  void prefetch(CommitteeService.method.list, { cycle: defaultCycle(cycles) });

  return (
    <HydrateClient>
      <PortalHeader
        title="Committee applications"
        body="Members never see your notes."
      />
      <Section size="sm">
        <CommitteeAdmin />
        <p className="text-ink-muted text-body-sm mt-8">
          Open cycles show on /join and the member dashboard.{" "}
          <Link
            href="/portal/committees"
            className="text-navy-deep font-semibold underline underline-offset-4"
          >
            Application form
          </Link>
        </p>
      </Section>
    </HydrateClient>
  );
}
