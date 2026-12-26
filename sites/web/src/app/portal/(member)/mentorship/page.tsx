import type { Metadata } from "next";
import { Suspense } from "react";

import { semester, semesterLabel } from "~/lib/terms";
import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { requireSession } from "~/app/portal/_lib/session";
import { Toaster } from "~/components/ui/sonner";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import PortalLoading from "../loading";
import { MentorshipSignup } from "./mentorship-signup";

export const metadata: Metadata = {
  title: "SASE KIN",
};

export default function MentorshipPage() {
  return (
    <Suspense fallback={<PortalLoading />}>
      <MentorshipBody />
    </Suspense>
  );
}

async function MentorshipBody() {
  const session = await requireSession("/portal/mentorship");
  await Promise.all([
    prefetch(MentorshipService.method.mine, {}),
    prefetch(MentorshipService.method.groups, {}),
    prefetch(MentorshipService.method.myGroup, {}),
  ]);

  return (
    <HydrateClient>
      <MentorshipSignup
        name={session.user.name ?? session.user.email ?? "Member"}
        // react-doctor-disable-next-line react-doctor/rendering-hydration-mismatch-time -- server component, the school year is computed once on the server
        term={semesterLabel(semester(new Date()))}
      />
      <Toaster position="bottom-center" />
    </HydrateClient>
  );
}
