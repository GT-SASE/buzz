import type { Metadata } from "next";
import { Suspense } from "react";

import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";

import { page } from "~/app/portal/_components/styles";
import { PageTitle } from "~/app/portal/_components/page-title";
import { tierFloors } from "~/data/portal";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import { rosterSort } from "~/rpc/shapes-a";
import AdminLoading from "../loading";
import { MembersTable } from "./members-table";
import { RosterMetrics } from "./roster-metrics";

export const metadata: Metadata = {
  title: "Members",
};

export default function AdminMembersPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminMembersBody />
    </Suspense>
  );
}

async function AdminMembersBody() {
  // Prefetch is a speed-up and never throws. If it fails, the table and figures
  // still render and fetch over HTTP — better than the whole roster dying
  // behind the generic portal error card.
  await Promise.all([
    prefetch(MemberService.method.list, {
      limit: 25,
      offset: 0,
      sort: rosterSort.points,
    }),
    prefetch(MemberService.method.metrics, { tiers: tierFloors }),
  ]);

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Members" />
        {/* The search and the list are the job; the figures can wait. */}
        <RosterMetrics>
          <MembersTable />
        </RosterMetrics>
      </div>
    </HydrateClient>
  );
}
