/**
 * What an officer did, for the audit page. The vocabulary is open on purpose:
 * a feature that adds an officer action adds a name here and in
 * `audit.proto`, with no migration, because nothing reads the column except
 * the filter on that page. `tests/contract/audit-enums.test.ts` holds this list
 * to the proto's.
 */
export const AUDIT_ACTIONS = [
  "member.set_role",
  "member.revoke_sessions",
  "member.set_graduation_year",
  "member.remove",
  "committee.set_status",
  "event.manual_check_in",
  "event.remove_check_in",
  "event.create",
  "event.create_series",
  "event.update",
  "event.update_series",
  "event.archive",
  "event.archive_series",
  "event.set_check_in",
  "event.revoke_codes",
  "mentorship.award_points",
  "mentorship.award_group_points",
  "kin_group.carry_forward",
  "election.create",
  "election.configure",
  "election.set_phase",
  "election.edit_positions",
  "election.review_candidate",
  "election.delete",
  "export.election_tally",
  "board.remove_photo",
  "page.create",
  "page.publish",
  "page.unpublish",
  "page.restore",
  "page.delete",
  "page.upload_image",
  "site_content.update",
  "export.roster",
  "export.attendance",
  "export.committee",
  "resume.download",
] as const;
export type AuditAction = (typeof AUDIT_ACTIONS)[number];

/**
 * Where a points-ledger row came from. `check_in` and `manual_check_in` are an
 * attendance grant, `check_in_removed` takes one back; `kin_award` and
 * `kin_group_award` are SASE KIN points an officer gave; `opening_balance` is
 * the KIN total a member already held when the ledger began.
 */
export const POINTS_SOURCES = [
  "check_in",
  "manual_check_in",
  "check_in_removed",
  "kin_award",
  "kin_group_award",
  "opening_balance",
] as const;
export type PointsSource = (typeof POINTS_SOURCES)[number];
