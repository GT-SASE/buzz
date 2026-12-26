import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { page } from "~/app/portal/_components/styles";
import { PageTitle } from "~/app/portal/_components/page-title";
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
  await prefetch(CommitteeService.method.list, { cycle: defaultCycle(cycles) });

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Committee applications" />
        <div className="mt-5">
          <CommitteeAdmin />
        </div>
        <Link
          href="/portal/committees"
          className="text-navy-deep mt-6 inline-flex min-h-11 items-center font-semibold underline underline-offset-4"
        >
          Application form
        </Link>
      </div>
    </HydrateClient>
  );
}
