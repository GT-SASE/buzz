import { auth } from "@buzz/auth";
import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { Action } from "~/app/portal/_components/controls";
import { PageTitle } from "~/app/portal/_components/page-title";
import { page } from "~/app/portal/_components/styles";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import { schoolYear } from "~/lib/terms";
import AdminLoading from "../loading";
import { ElectionAdmin } from "./election-admin";

export const metadata: Metadata = { title: "Elections" };

// A Go answer that leaves an election announcement owed is followed by a drain in
// after(), which runs inside this function's time (Go sends inside that call, up
// to 55 s): 60 s, where no maxDuration was set before (the platform default).
export const maxDuration = 60;

export default function AdminElectionsPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminElectionsBody />
    </Suspense>
  );
}

async function AdminElectionsBody() {
  const currentYear = schoolYear(new Date());
  const [session] = await Promise.all([
    auth(),
    prefetch(ElectionService.method.list, { year: currentYear }),
    prefetch(ElectionService.method.years, {}),
  ]);

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle
          title="Officer elections"
          aside={
            <Action asChild>
              <Link href="/portal/elections">Run or vote</Link>
            </Action>
          }
        />
        <div className="mt-5">
          <ElectionAdmin
            currentYear={currentYear}
            superAdmin={session?.user.role === "SUPER_ADMIN"}
          />
        </div>
      </div>
    </HydrateClient>
  );
}
