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
import { SiteContentService } from "@buzz/contract/gen/buzz/v1/site_content_pb";

/**
 * The methods only the Go upload routes (`cmd/server/{resume,uploads}.go`) call,
 * with `Reserve*` counting the limiter token before an image is decoded. The
 * routes check the file before the service stores it (a PDF's own rules, and
 * `imageproc` re-encoding an image), and the service's own RPCs trust their
 * caller for less. A browser that called them here would skip all of that, so
 * the proxy never forwards them. They go with the contract's upload methods.
 */
export const ROUTE_ONLY: ReadonlySet<string> = new Set([
  "buzz.v1.HeadshotService/ReserveUpload",
  "buzz.v1.HeadshotService/Upload",
  "buzz.v1.HeadshotService/RemoveMine",
  "buzz.v1.PageService/ReserveImageUpload",
  "buzz.v1.PageService/UploadImage",
  "buzz.v1.ResumeService/Upload",
  "buzz.v1.ResumeService/Download",
  "buzz.v1.ResumeService/DownloadMember",
]);

/**
 * Service name (`buzz.v1.EventService`) to the unary methods a browser may
 * name on it (`GetById`). A Map and a Set, so a path segment such as
 * `__proto__` is only ever a missing key. The proxy forwards a method only if
 * it is here.
 */
export function allowlist(
  services: readonly DescService[],
): ReadonlyMap<string, ReadonlySet<string>> {
  return new Map(
    services.map((service) => [
      service.typeName,
      new Set(
        service.methods
          .filter(
            (method) =>
              method.methodKind === "unary" &&
              !ROUTE_ONLY.has(`${service.typeName}/${method.name}`),
          )
          .map((method) => method.name),
      ),
    ]),
  );
}

/**
 * Every service in the contract but `AuthService`, whose one method, `Whoami`,
 * is for the Go service's own checks. A new service is added here by hand, and
 * `tests/web/rpc-services.test.ts` fails until it is. Being here opens the
 * service's unary methods to the browser, where Go's access interceptor
 * decides per method who may call.
 */
export const ALLOWED = allowlist([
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
  SiteContentService,
]);
