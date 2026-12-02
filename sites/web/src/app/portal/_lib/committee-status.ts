import type { CommitteeApplicationStatus } from "~/rpc/committee";

export const statusLabel: Record<CommitteeApplicationStatus, string> = {
  submitted: "Submitted",
  interviewing: "Interviewing",
  accepted: "Accepted",
  declined: "Declined",
  withdrawn: "Withdrawn",
};
