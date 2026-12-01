import type { DescMethod, DescService } from "@bufbuild/protobuf";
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
 * The methods only the Next upload routes call (`ROUTE_CALLS` in
 * `packages/api/src/backend/routing.ts`, and the two `Reserve*` calls that come
 * before an image upload). The routes check the file before Go sees it: sharp
 * re-encodes an image and Go's own check reads only the first bytes, and the
 * route takes the limiter token. A browser that called them here would skip all
 * of that, so the proxy never forwards them, whatever `GO` lists (`resume.*`
 * would otherwise open `resume.upload`).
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
 * The tRPC path `routing.ts` lists for a method: `EventService.GetById` is
 * `event.getById`, the way `SERVICES` in the facade names its routers.
 */
function trpcPath(service: DescService, method: DescMethod): string {
  const router = service.name.replace(/Service$/, "");
  return `${router.charAt(0).toLowerCase()}${router.slice(1)}.${method.localName}`;
}

/**
 * Service name (`buzz.v1.EventService`) to the unary methods a browser may
 * name on it (`GetById`), each with its tRPC path. A Map, so a path segment
 * such as `__proto__` is only ever a missing key. The proxy forwards a method
 * only if it is here and `GO` lists its path.
 */
export function allowlist(
  services: readonly DescService[],
): ReadonlyMap<string, ReadonlyMap<string, string>> {
  return new Map(
    services.map((service) => [
      service.typeName,
      new Map(
        service.methods
          .filter(
            (method) =>
              method.methodKind === "unary" &&
              !ROUTE_ONLY.has(`${service.typeName}/${method.name}`),
          )
          .map((method) => [method.name, trpcPath(service, method)]),
      ),
    ]),
  );
}

/**
 * Every service in the contract but `AuthService`, whose one method, `Whoami`,
 * is kept for the parity harness. A new service is added here by hand, and
 * `tests/web/rpc-services.test.ts` fails until it is. Being here opens nothing:
 * Go's handlers are live on the deployed service and write to the real
 * database, so the proxy forwards a method only once its router is in `GO`.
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
]);

/**
 * The services whose pages call Go through the proxy, by type name
 * (`buzz.v1.EventService`): every one in `ALLOWED`, because every page now
 * reads Go over Connect. The proxy is still gated twice more, by `GO` in
 * `routing.ts` (a router's tRPC path) and by `BUZZ_FORCE_TS`, so closing a
 * service takes a change there, not here. `AuthService` is not in `ALLOWED`, so
 * the browser never reaches it.
 */
export const LIVE: ReadonlySet<string> = new Set(ALLOWED.keys());
