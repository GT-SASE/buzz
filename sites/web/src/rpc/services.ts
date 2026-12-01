import type { DescService } from "@bufbuild/protobuf";

/**
 * The methods only the Next upload routes call (`ROUTE_CALLS` in
 * `packages/api/src/backend/routing.ts`, and the two `Reserve*` calls that come
 * before an image upload). The routes check the file before Go sees it: sharp
 * re-encodes an image and Go's own check reads only the first bytes, and the
 * route takes the limiter token. A browser that called them here would skip all
 * of that, so the proxy never forwards them.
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
 * Service name (`buzz.v1.EventService`) to the unary methods a browser may call
 * on it (`GetById`), for these services. A Map and a Set, so a path segment such
 * as `__proto__` is only ever a missing key. The proxy forwards what this holds
 * and nothing else.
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
 * The services whose pages call Go in Connect. None yet, so `/api/rpc` forwards
 * nothing: Go's handlers are live on the deployed service (they write to the
 * real database), and until a router is in `GO` (`routing.ts`), has soaked and
 * is flipped, no member may reach it from the browser. The PR that moves a
 * router's pages adds its service here, after its flip. `AuthService` is not
 * for the browser: its one method, `Whoami`, is kept for the parity harness.
 */
const LIVE: readonly DescService[] = [];

export const ALLOWED = allowlist(LIVE);
