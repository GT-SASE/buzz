import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import type { Metadata } from "next";
import { Suspense } from "react";

import { requireSession } from "~/app/portal/_lib/session";
import { Toaster } from "~/components/ui/sonner";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import PortalLoading from "../loading";
import { ElectionsView } from "./elections-view";

export const metadata: Metadata = { title: "Elections" };

// A Go answer that leaves an election announcement owed is followed by a drain in
// after(), which runs inside this function's time (Go sends inside that call, up
// to 55 s): 60 s, where no maxDuration was set before (the platform default).
export const maxDuration = 60;

export default function ElectionsPage() {
  return (
    <Suspense fallback={<PortalLoading />}>
      <ElectionsBody />
    </Suspense>
  );
}

async function ElectionsBody() {
  await requireSession("/portal/elections");
  await prefetch(ElectionService.method.current, {});

  return (
    <HydrateClient>
      <ElectionsView />
      <Toaster position="bottom-center" />
    </HydrateClient>
  );
}
