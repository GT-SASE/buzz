import type { Metadata } from "next";

import Link from "next/link";
import { Suspense } from "react";

import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";

import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
import { Button } from "~/components/ui/button";
import { HydrateClient as RpcHydrate } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import { HydrateClient as TrpcHydrate } from "~/trpc/hydrate";
import { api } from "~/trpc/server";
import { Attendance } from "./attendance";
import { AdminEvents } from "./admin-events";
import AdminLoading from "./loading";
import { Overview } from "./overview";

export const metadata: Metadata = { title: "Events" };

export default function AdminEventsPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminEventsBody />
    </Suspense>
  );
}

async function AdminEventsBody() {
  // The chapter's figures are Connect; the event list is still tRPC, so each
  // half has its own provider and its own query client.
  await Promise.all([
    prefetch(ChapterService.method.overview, {}),
    prefetch(ChapterService.method.attendance, { period: "semester" }),
    prefetch(ChapterService.method.turnout, { period: "semester" }),
    api.event.listAll.prefetch({ limit: 200, offset: 0 }),
  ]);

  return (
    <>
      <PortalHeader
        title="Events"
        body="Open check-in and put the QR on a screen. Officers scan it too."
        aside={
          <Button asChild variant="outline" className="min-h-11">
            <Link href="/portal/check-in">Scan to check in</Link>
          </Button>
        }
      />

      <div className="flex flex-col">
        <RpcHydrate>
          <Overview />

          <Attendance />
        </RpcHydrate>

        {/* On a phone the events are the job; the figures can wait. */}
        <TrpcHydrate>
          <Section size="sm" className="order-first md:order-none">
            <AdminEvents />
          </Section>
        </TrpcHydrate>
      </div>
    </>
  );
}
