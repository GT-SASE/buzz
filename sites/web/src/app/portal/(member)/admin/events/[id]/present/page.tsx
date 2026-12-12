import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import type { Metadata } from "next";
import { cache } from "react";

import { requireOfficer } from "~/app/portal/_lib/session";
import { projectorInput } from "~/rpc/events";
import { HydrateClient } from "~/rpc/hydrate";
import { orNotFound } from "~/app/portal/_lib/missing";
import { load } from "~/rpc/server";
import { PresentScreen } from "./present-screen";

const eventForPage = cache((id: string) =>
  load(EventService.method.getById, projectorInput(id)),
);

export async function generateMetadata({
  params,
}: {
  params: Promise<{ id: string }>;
}): Promise<Metadata> {
  const { id } = await params;
  try {
    const { event } = await eventForPage(id);
    return { title: event ? `Projector · ${event.title}` : "Projector" };
  } catch {
    return { title: "Projector" };
  }
}

export default async function PresentPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  await requireOfficer(`/portal/admin/events/${id}/present`);
  await orNotFound(eventForPage(id));

  return (
    <HydrateClient>
      <PresentScreen eventId={id} />
    </HydrateClient>
  );
}
