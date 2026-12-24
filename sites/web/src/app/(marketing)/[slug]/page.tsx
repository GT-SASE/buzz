import type { Metadata } from "next";
import { notFound, permanentRedirect } from "next/navigation";

import { PageHeader, Section, TextLink } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { Markdown } from "~/components/site/markdown";
import { getPageRedirect, getPublishedPage } from "~/data/pages";
import { withOwnShareImage } from "~/lib/own-share-image";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { site } from "~/data/site";

type Params = { params: Promise<{ slug: string }> };

export async function generateMetadata({ params }: Params): Promise<Metadata> {
  const { slug } = await params;
  const page = await getPublishedPage(slug);
  if (!page) return {};
  return withOwnShareImage(
    pageMetadata({
      title: `${page.title} | ${site.name}`,
      description: page.description || site.description,
      path: `/${slug}`,
    }),
  );
}

export default async function PublishedPage({ params }: Params) {
  const { slug } = await params;
  const page = await getPublishedPage(slug);
  if (!page) {
    // A page that moved: its old address answers 308 to the new one.
    const moved = await getPageRedirect(slug);
    if (moved) permanentRedirect(`/${moved}`);
    notFound();
  }

  return (
    <>
      <JsonLd data={breadcrumbSchema(page.title, `/${slug}`)} />
      <PageHeader title={page.title} body={page.description || undefined} />
      <Section>
        <article>
          <Markdown className="max-w-narrow [&_img]:border-navy-deep [&_img]:rounded-[1.125rem] [&_img]:border-2">
            {page.body}
          </Markdown>
        </article>
        <nav
          aria-label="Chapter pages"
          className="border-navy-deep max-w-narrow mt-12 flex flex-wrap items-center gap-x-8 gap-y-2 border-t-[3px] pt-5"
        >
          <TextLink href="/" className="text-navy-deep font-bold">
            Back to home
          </TextLink>
          <TextLink href="/events" className="text-navy-deep font-bold">
            Upcoming events
          </TextLink>
          <TextLink href="/contact" className="text-navy-deep font-bold">
            Contact the chapter
          </TextLink>
        </nav>
      </Section>
    </>
  );
}
