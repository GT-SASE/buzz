import { toString as qrSvg } from "qrcode";

import { Button, Eyebrow, PageHeader } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet, posterHeading } from "~/components/site/layout";
import { getLinks } from "~/data/site-content";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Discord | SASE at Georgia Tech",
    description:
      "Join the SASE at Georgia Tech Discord for weekly meeting rooms, project team channels, conference ride shares, and quick answers from the board.",
    path: "/discord",
  }),
);

const reasons = [
  "Where the meeting is",
  "Project teams",
  "Conference rides",
  "Ask the board",
];

export default async function DiscordPage() {
  const invite = (await getLinks()).discord?.href ?? "";
  const qr = invite
    ? await qrSvg(invite, {
        type: "svg",
        margin: 0,
        color: { dark: "#003057", light: "#0000" },
      })
    : "";

  return (
    <>
      <JsonLd data={breadcrumbSchema("Discord", "/discord")} />
      <PageHeader
        title="Join the Discord"
        body="Open to every Georgia Tech student, member or not."
      >
        <div
          className={cn(
            mainSheet,
            "grid gap-8 p-6 sm:p-10 lg:mb-8 lg:grid-cols-[minmax(0,1fr)_20rem] lg:items-center lg:gap-14",
          )}
        >
          <div className="@container">
            <h2 className={posterHeading}>Open the invite</h2>
            {!invite && (
              <p className="text-lead mt-4">
                The invite link is not up right now. Check back soon.
              </p>
            )}
            <div className="mt-7 flex flex-col gap-3 sm:flex-row sm:flex-wrap">
              {invite && (
                <Button
                  href={invite}
                  external
                  className="w-full justify-center sm:w-auto"
                >
                  Join the server
                </Button>
              )}
              <Button
                href="/events"
                variant="frame"
                className="w-full justify-center sm:w-auto"
              >
                See upcoming events
              </Button>
            </div>
            <ul role="list" className="text-body mt-7 grid gap-3 font-semibold">
              {reasons.map((reason) => (
                <li key={reason}>{reason}</li>
              ))}
            </ul>
          </div>

          {/* Nobody scans their own screen: a phone gets the address only. */}
          {qr && (
            <aside
              aria-label="Discord invite"
              className="w-full text-center max-sm:-mt-3 max-sm:text-left sm:mx-auto sm:max-w-72"
            >
              <Eyebrow
                tone="gold"
                rule={false}
                className="justify-center max-sm:hidden"
              >
                Scan on your phone
              </Eyebrow>
              {/* The quiet zone: 36px keeps 4 modules of white above and below. */}
              <div className="px-4 py-9 max-sm:hidden">
                <div
                  role="img"
                  aria-label="QR code that opens the SASE GT Discord invite"
                  className="aspect-square w-full [&>svg]:h-full [&>svg]:w-full"
                  // react-doctor-disable-next-line react-doctor/dangerous-html-sink -- qr is SVG path data generated server-side from the https invite URL
                  dangerouslySetInnerHTML={{ __html: qr }}
                />
              </div>
              <p className="text-body-sm font-mono break-all">
                {invite.replace("https://", "")}
              </p>
            </aside>
          )}
        </div>
      </PageHeader>
    </>
  );
}
