import { toString as qrSvg } from "qrcode";

import { Button, Eyebrow, PageHeader, Section } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { discord } from "~/data/site";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { withOwnShareImage } from "~/lib/own-share-image";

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
    body: "The fastest way to get an answer from a chair or an officer.",
  },
];

export default async function DiscordPage() {
  const invite = discord?.href ?? "";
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
        body="Where the chapter talks between meetings. Open to every Georgia Tech student, no membership needed."
      />

      <Section
        size="sm"
        title="Get in."
        lead="One tap on your phone, or scan the code from a slide or flyer."
      >
        <div className="grid gap-10 lg:grid-cols-[1fr_18rem] lg:items-start lg:gap-16">
          <div>
            <div className="flex flex-col items-start gap-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-8">
              {invite && (
                <Button
                  href={invite}
                  variant="primary"
                  external
                  className="w-full justify-center sm:w-auto"
                >
                  Join the server
                </Button>
              )}
              <Button href="/events" variant="outline">
                See upcoming events
              </Button>
            </div>

            <ul
              role="list"
              className="mt-10 grid gap-x-8 gap-y-6 sm:grid-cols-2"
            >
              {reasons.map((reason) => (
                <li
                  key={reason.title}
                  className="border-hairline border-t pt-5"
                >
                  <h3 className="font-display text-navy text-h3 font-bold">
                    {reason.title}
                  </h3>
                  <p className="text-ink-muted text-body-sm mt-2 leading-relaxed">
                    {reason.body}
                  </p>
                </li>
              ))}
            </ul>
          </div>

          {qr && (
            <aside
              aria-label="Discord invite QR code"
              className="border-hairline border-t-gold bg-cream mx-auto w-full max-w-72 rounded-xl border border-t-2 p-6 lg:mx-0"
            >
              <Eyebrow tone="gold" rule={false} className="justify-center">
                Scan on your phone
              </Eyebrow>
              <div className="border-hairline bg-paper mt-4 rounded-lg border p-4">
                <div
                  role="img"
                  aria-label="QR code that opens the SASE GT Discord invite"
                  className="aspect-square w-full [&>svg]:h-full [&>svg]:w-full"
                  // react-doctor-disable-next-line react-doctor/dangerous-html-sink -- qr is SVG generated server-side from the constant invite URL
                  dangerouslySetInnerHTML={{ __html: qr }}
                />
              </div>
              <p className="text-ink-muted text-body-sm mt-4 text-center font-mono break-all">
                {invite.replace("https://", "")}
              </p>
            </aside>
          )}
        </div>
      </Section>
    </>
  );
}
