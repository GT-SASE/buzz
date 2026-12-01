import type { DescService } from "@bufbuild/protobuf";
import { AnnouncementService } from "@buzz/contract/gen/buzz/v1/announcement_pb";
import { AuditService } from "@buzz/contract/gen/buzz/v1/audit_pb";
import { ChapterService } from "@buzz/contract/gen/buzz/v1/chapter_pb";
import { CommitteeService } from "@buzz/contract/gen/buzz/v1/committee_pb";
import { ElectionService } from "@buzz/contract/gen/buzz/v1/election_pb";
import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { HeadshotService } from "@buzz/contract/gen/buzz/v1/headshot_pb";
import { MemberService } from "@buzz/contract/gen/buzz/v1/member_pb";
import { MentorshipService } from "@buzz/contract/gen/buzz/v1/mentorship_pb";
import { NotificationService } from "@buzz/contract/gen/buzz/v1/notification_pb";
import { PageService } from "@buzz/contract/gen/buzz/v1/page_pb";
import { ResumeService } from "@buzz/contract/gen/buzz/v1/resume_pb";

/**
 * The services a browser may call through `/api/rpc`: every service in the
 * contract but `AuthService`, whose one method (`Whoami`) is kept for the parity
 * harness; the browser has Auth.js's session for the same facts. A new service
 * is added here by hand, and `tests/web/rpc-services.test.ts` fails until it is
 * (or until it is named there as left out).
 */
const PROXIED_SERVICES: readonly DescService[] = [
  AnnouncementService,
  AuditService,
  ChapterService,
  CommitteeService,
  ElectionService,
  EventService,
  HeadshotService,
  MemberService,
  MentorshipService,
  NotificationService,
  PageService,
  ResumeService,
];

/**
 * Service name (`buzz.v1.EventService`) to the unary methods a browser may call
 * on it (`GetById`). A Map and a Set, so a path segment such as `__proto__` is
 * only ever a missing key. The proxy forwards what this holds and nothing else.
 */
export const ALLOWED: ReadonlyMap<string, ReadonlySet<string>> = new Map(
  PROXIED_SERVICES.map((service) => [
    service.typeName,
    new Set(
      service.methods
        .filter((method) => method.methodKind === "unary")
        .map((method) => method.name),
    ),
  ]),
);
