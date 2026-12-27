import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import type { Metadata } from "next";
import Link from "next/link";
import { cache } from "react";

import { page } from "~/app/portal/_components/styles";
import { seedDoorQr } from "~/app/portal/_lib/door-qr";
import { requireOfficer } from "~/app/portal/_lib/session";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb";
import { doorIsShut, rosterInput } from "~/rpc/events";
import { HydrateClient } from "~/rpc/hydrate";
import { orNotFound } from "~/app/portal/_lib/missing";
import { load } from "~/rpc/server";
import { EventAttendance } from "./event-attendance";

const eventForPage = cache((id: string) =>
  load(EventService.method.getById, rosterInput(id)),
);

export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const { id } = await params;

  try {
    const { event } = await eventForPage(id);
    return { title: event?.title ?? "Event" };
  } catch {
    return { title: "Event" };
  }
}

export default async function AdminEventPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  await requireOfficer(`/portal/admin/events/${id}`);
  const event = await orNotFound(eventForPage(id));
  // The QR the panel shows is drawn here, so it is in the first HTML.
  if (!doorIsShut(event)) await seedDoorQr(id);

  return (
    <HydrateClient>
      <div className={page}>
        <Breadcrumb className="mb-4">
          <BreadcrumbList className="text-ink-muted text-body-sm">
            <BreadcrumbItem>
              <BreadcrumbLink
                asChild
                className="hover:text-navy-deep font-semibold"
              >
                <Link href="/portal/admin">All events</Link>
              </BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem>
              <BreadcrumbPage className="text-navy-deep font-semibold">
                Attendance
              </BreadcrumbPage>
            </BreadcrumbItem>
          </BreadcrumbList>
        </Breadcrumb>

        <EventAttendance eventId={id} />
      </div>
    </HydrateClient>
  );
}
