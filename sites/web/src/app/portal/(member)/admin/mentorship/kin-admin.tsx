"use client";

import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { useQuery } from "@connectrpc/connect-query";
import { useState } from "react";

import { sectionTitle } from "~/app/portal/_components/styles";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { semesterLabel } from "~/lib/terms";
import { cn } from "~/lib/utils";
import { toSemesters } from "~/rpc/mentorship";
import { KinGroupManager } from "./kin-group-manager";
import { MentorshipRoster } from "./mentorship-roster";

export function KinAdmin({ currentSemester }: { currentSemester: string }) {
  const [picked, setTerm] = useState<string | null>(null);
  const term = picked ?? currentSemester;
  const semesters = useQuery(
    MentorshipService.method.semesters,
    {},
    { select: toSemesters },
  );
  const readOnly = term !== currentSemester;

  return (
    <>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <Label htmlFor="kin-semester">Semester</Label>
        <Select value={term} onValueChange={setTerm}>
          <SelectTrigger id="kin-semester" className="h-auto min-h-11 w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {(semesters.data ?? [currentSemester]).map((option) => (
              <SelectItem key={option} value={option}>
                {semesterLabel(option)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {readOnly && (
          <p className="text-ink-muted text-body-sm">
            Past semester, read only
          </p>
        )}
      </div>

      <KinGroupManager semester={term} readOnly={readOnly} />
      <h2 className={cn(sectionTitle, "mt-8 mb-2")}>Signups</h2>
      <MentorshipRoster semester={term} readOnly={readOnly} />
    </>
  );
}
