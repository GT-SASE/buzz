import { cleanup, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, mock } from "bun:test";

import { MentorshipService } from "../../packages/contract/src/gen/buzz/v1/mentorship_pb";
import { renderWithRpc } from "../helpers/rpc-b";

mock.module(
  "../../sites/web/src/app/portal/(member)/admin/mentorship/kin-group-manager",
  () => ({
    KinGroupManager: ({ semester }: { semester: string }) => (
      <p>manager {semester}</p>
    ),
  }),
);
mock.module(
  "../../sites/web/src/app/portal/(member)/admin/mentorship/mentorship-roster",
  () => ({
    MentorshipRoster: ({ semester }: { semester: string }) => (
      <p>roster {semester}</p>
    ),
  }),
);

import { KinAdmin } from "../../sites/web/src/app/portal/(member)/admin/mentorship/kin-admin";

afterEach(cleanup);

describe("KinAdmin", () => {
  it("follows the current semester prop until a semester is picked", () => {
    const { rerender } = renderWithRpc(
      <KinAdmin currentSemester="fall-2026" />,
      (router) =>
        router.service(MentorshipService, {
          semesters: () => ({ semesters: ["fall-2026", "spring-2026"] }),
        }),
    );
    expect(screen.getByText("manager fall-2026")).toBeTruthy();
    expect(screen.queryByText(/read only/)).toBeNull();

    rerender(<KinAdmin currentSemester="spring-2027" />);
    expect(screen.getByText("manager spring-2027")).toBeTruthy();
    expect(screen.getByText("roster spring-2027")).toBeTruthy();
  });
});
