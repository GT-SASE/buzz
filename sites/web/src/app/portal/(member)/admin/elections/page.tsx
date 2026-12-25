import { auth } from "@buzz/auth";
import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
import { Button } from "~/components/ui/button";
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
      <PortalHeader
        title="Officer elections"
        body="Open nominations, approve the ballot, then open voting by hand or on a schedule. The voter list is frozen from members' check-ins this school year (events not archived) the moment voting opens. Ballots are secret, and counts stay hidden until you close voting."
        aside={
          <Button asChild variant="outline" className="min-h-11">
            <Link href="/portal/elections">Run or vote as a member</Link>
          </Button>
        }
      />
      <Section size="sm">
        <ElectionAdmin
          currentYear={currentYear}
          superAdmin={session?.user.role === "SUPER_ADMIN"}
        />
      </Section>
    </HydrateClient>
  );
}
