import type { Metadata } from "next";
import Link from "next/link";
import { Suspense } from "react";

import { PortalHeader } from "~/app/portal/_components/portal-ui";
import { Section } from "~/components/site";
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

function AdminMentorshipBody() {
  const currentSemester = semester(new Date());
  void prefetch(MentorshipService.method.list, { semester: currentSemester });
  void prefetch(MentorshipService.method.groups, { semester: currentSemester });
  void prefetch(MentorshipService.method.semesters, {});

  return (
    <HydrateClient>
      <PortalHeader
        title="Kin groups"
        body="Groups change every semester; signups and KIN points last the school year. Set up groups, place people who signed up, and tap +5 after a meeting."
      />
      <Section size="sm">
        <KinAdmin currentSemester={currentSemester} />
        <p className="text-ink-muted text-body-sm mt-8">
          Officers can join a kin group too. They can{" "}
          <Link
            href="/portal/mentorship"
            className="text-navy-deep font-semibold underline underline-offset-4"
          >
            sign up here
          </Link>
          .
        </p>
      </Section>
    </HydrateClient>
  );
}
