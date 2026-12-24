import { toString as qrSvg } from "qrcode";

import { Button, Eyebrow, PageHeader, Section } from "~/components/site";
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
  {
    title: "Where the meeting is",
    body: "Day, time, and room for each general body meeting go out here every week.",
  },
  {
    title: "Project teams",
    body: "Each build team has its own channel for planning and questions between meetings.",
  },
  {
    title: "Conference rides",
    body: "Ride shares and room plans for the regional and national conventions.",
  },
  {
    title: "Ask the board",
    body: "Committee chairs and officers answer questions here.",
  },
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
        title="Join the Discord."
        body="Open to every Georgia Tech student. You do not need to be a member."
      >
        <div
          className={cn(
            mainSheet,
            "grid gap-8 p-6 sm:p-10 lg:grid-cols-[minmax(0,1fr)_20rem] lg:items-center lg:gap-14",
          )}
        >
          <div className="@container">
            <h2 className={posterHeading}>Open the invite.</h2>
            <p className="text-lead mt-4">
              {invite
                ? "Tap the button on your phone, or scan the code."
                : "The invite link is not up right now. Check back soon."}
            </p>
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
          </div>

          {qr && (
            <aside
              aria-label="Discord invite QR code"
              className="mx-auto w-full max-w-72 text-center"
            >
              <Eyebrow tone="gold" rule={false} className="justify-center">
                Scan on your phone
              </Eyebrow>
              {/* The quiet zone: 36px keeps 4 modules of white above and below. */}
              <div className="px-4 py-9">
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

      <Section>
        <ul role="list" className="text-navy-deep grid gap-x-14 sm:grid-cols-2">
          {reasons.map((reason) => (
            <li
              key={reason.title}
              className="border-navy-deep border-t-[3px] pt-5 pb-8"
            >
              <h3 className="text-2xl leading-tight font-black tracking-tight">
                {reason.title}
              </h3>
              <p className="text-body mt-2">{reason.body}</p>
            </li>
          ))}
        </ul>
      </Section>
    </>
  );
}
