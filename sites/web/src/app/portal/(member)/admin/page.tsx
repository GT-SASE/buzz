import type { Metadata } from "next";
import { Suspense } from "react";

import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";

import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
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
  await Promise.all([
    prefetch(ChapterService.method.overview, {}),
    prefetch(ChapterService.method.attendance, { period: "semester" }),
    prefetch(ChapterService.method.turnout, { period: "semester" }),
    // The same input as `AdminEvents`, so its query finds this one.
    prefetch(EventService.method.listAll, { limit: 200, offset: 0 }),
  ]);

  return (
    <HydrateClient>
      <AdminEvents figures={<Overview />} turnout={<Attendance />} />
    </HydrateClient>
  );
}
