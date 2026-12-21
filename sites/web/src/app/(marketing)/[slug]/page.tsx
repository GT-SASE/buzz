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
      <Section size="sm">
        <article>
          <Markdown className="max-w-narrow [&_img]:border-hairline [&_img]:rounded-xl [&_img]:border">
            {page.body}
          </Markdown>
        </article>
        <nav
          aria-label="Chapter pages"
          className="border-hairline max-w-narrow mt-12 flex flex-wrap items-center gap-x-8 gap-y-2 border-t pt-5"
        >
          <TextLink href="/">Back to home</TextLink>
          <TextLink href="/events">Upcoming events</TextLink>
          <TextLink href="/contact">Contact the chapter</TextLink>
        </nav>
      </Section>
    </>
  );
}
