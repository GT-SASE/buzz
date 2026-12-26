import { toString as qrSvg } from "qrcode";

import { Button, PageHeader } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet } from "~/components/site/layout";
import { getLinks } from "~/data/site-content";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";
import { cn } from "~/lib/utils";

export const metadata = withOwnShareImage(
  pageMetadata({
    title: "Discord | SASE at Georgia Tech",
    description: "The invite to the SASE at Georgia Tech Discord.",
    path: "/discord",
  }),
);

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
        body="Open to every Georgia Tech student."
      >
        <div
          className={cn(
            mainSheet,
            "grid gap-8 p-6 sm:p-10 lg:grid-cols-[minmax(0,1fr)_20rem] lg:items-center lg:gap-14",
          )}
        >
          <div>
            {!invite && (
              <p className="text-lead mb-7">No invite link right now.</p>
            )}
            <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap">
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
                Upcoming events
              </Button>
            </div>
          </div>

          {/* Nobody scans their own screen: a phone gets the address only. */}
          {qr && (
            <aside
              aria-label="Discord invite"
              className="w-full text-center max-sm:-mt-3 max-sm:text-left sm:mx-auto sm:max-w-72"
            >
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
