import { JsonLd } from "~/components/site/json-ld";
import { SiteFooter } from "~/components/site/site-footer";
import { getLinks, getSponsors } from "~/data/site-content";
import { organizationSchema } from "~/lib/seo";

/**
 * The footer with the links and the packet officers edit, and the chapter's own
 * JSON-LD, which lists the same links. A server component that reads no
 * session, so the pages that carry it stay static.
 */
export async function SiteFooterSlot({ dino }: { dino?: boolean }) {
  const [{ socials }, { packet }] = await Promise.all([
    getLinks(),
    getSponsors(),
  ]);
  return (
    <>
      <JsonLd data={organizationSchema(socials)} />
      <SiteFooter dino={dino} socials={socials} packet={packet} />
    </>
  );
}
