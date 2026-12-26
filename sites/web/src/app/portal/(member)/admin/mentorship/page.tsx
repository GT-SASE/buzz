import type { Metadata } from "next";
import { Suspense } from "react";

import { page } from "~/app/portal/_components/styles";
import { PageTitle } from "~/app/portal/_components/page-title";
import { HydrateClient } from "~/rpc/hydrate";
import { prefetch } from "~/rpc/server";
import { semester } from "~/lib/terms";
import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import AdminLoading from "../loading";
import { KinAdmin } from "./kin-admin";

export const metadata: Metadata = { title: "SASE KIN" };

export default function AdminMentorshipPage() {
  return (
    <Suspense fallback={<AdminLoading />}>
      <AdminMentorshipBody />
    </Suspense>
  );
}

async function AdminMentorshipBody() {
  const currentSemester = semester(new Date());
  await Promise.all([
    prefetch(MentorshipService.method.list, { semester: currentSemester }),
    prefetch(MentorshipService.method.groups, { semester: currentSemester }),
    prefetch(MentorshipService.method.semesters, {}),
  ]);

  return (
    <HydrateClient>
      <div className={page}>
        <PageTitle title="Kin groups" />
        <div className="mt-5">
          <KinAdmin currentSemester={currentSemester} />
        </div>
      </div>
    </HydrateClient>
  );
}
