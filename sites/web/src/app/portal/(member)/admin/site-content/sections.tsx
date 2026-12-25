"use client";

import Image from "next/image";
import type { Dispatch, SetStateAction } from "react";

import { Field, inputClass } from "~/app/portal/_components/controls";
import { programs } from "~/data/content";
import {
  isUploadedImage,
  SITE_LIMITS,
  type FaqItem,
  type GalleryImage,
  type ProgramText,
  type SocialLink,
  type SponsorRow,
} from "~/lib/site-content";
import { ImagePicker } from "./image-picker";
import { keyed, ListEditor, type ChangeList, type Keyed } from "./list-editor";
import type { SectionSpec } from "./section-editor";

type Props<D> = { draft: D; setDraft: Dispatch<SetStateAction<D>> };

/** The list `name` of a draft, as a ListEditor changes it. */
function listOf<D, K extends keyof D>(
  setDraft: Dispatch<SetStateAction<D>>,
  name: K,
): ChangeList<D[K] extends (infer T)[] ? T : never> {
  return (change) =>
    setDraft((draft) => ({
      ...draft,
      [name]: change(draft[name] as never),
    }));
}

function Check({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className="text-navy-deep flex min-h-11 items-center gap-3 text-sm font-semibold">
      <input
        type="checkbox"
        checked={checked}
        onChange={(event) => onChange(event.target.checked)}
        className="size-5"
      />
      {label}
    </label>
  );
}

/** Decorative here: the description field beside it says what it shows. */
function Preview({ src }: { src: string }) {
  return (
    <Image
      src={src}
      alt=""
      width={160}
      height={120}
      unoptimized={isUploadedImage(src) || src.endsWith(".svg")}
      className="bg-sand h-24 w-40 rounded-lg object-contain"
    />
  );
}

type FaqDraft = { items: Keyed<FaqItem>[] };

function FaqFields({ draft, setDraft }: Props<FaqDraft>) {
  return (
    <>
      <p className="text-ink-muted text-body-sm">
        Once saved, point thresholds and the email address here no longer update
        by themselves.
      </p>
      <ListEditor
        items={draft.items}
        setItems={listOf(setDraft, "items")}
        noun="question"
        max={SITE_LIMITS.questions}
        blank={() => ({
          // The anchor on /faq. It never changes, so links to it keep working.
          id: `q-${crypto.randomUUID().slice(0, 8)}`,
          q: "",
          a: "",
          group: "joining",
          onJoin: false,
        })}
      >
        {(item, update, i) => (
          <>
            <Field label="Question" htmlFor={`faq-q-${i}`}>
              <input
                id={`faq-q-${i}`}
                required
                maxLength={SITE_LIMITS.question}
                value={item.q}
                onChange={(event) => update({ q: event.target.value })}
                className={inputClass}
              />
            </Field>
            <Field label="Answer" htmlFor={`faq-a-${i}`}>
              <textarea
                id={`faq-a-${i}`}
                required
                rows={4}
                maxLength={SITE_LIMITS.answer}
                value={item.a}
                onChange={(event) => update({ a: event.target.value })}
                className={inputClass}
              />
            </Field>
            <Field label="Heading on the FAQ page" htmlFor={`faq-group-${i}`}>
              <select
                id={`faq-group-${i}`}
                value={item.group}
                onChange={(event) => update({ group: event.target.value })}
                className={inputClass}
              >
                <option value="joining">Joining &amp; membership</option>
                <option value="chapter">Meetings, points &amp; updates</option>
              </select>
            </Field>
            <Check
              label="Also show on the Join page"
              checked={item.onJoin}
              onChange={(onJoin) => update({ onJoin })}
            />
          </>
        )}
      </ListEditor>
    </>
  );
}

export const faqSpec: SectionSpec<"faq", FaqDraft> = {
  section: "faq",
  name: "FAQ",
  toDraft: ({ items }) => ({ items: keyed(items) }),
  toContent: (draft) => ({ case: "faq", value: draft }),
  Fields: FaqFields,
};

type Perk = { text: string };
type Tier = { tier: string; amount: string; perks: Keyed<Perk>[] };
type TierDraft = { tiers: Keyed<Tier>[] };

function TierFields({ draft, setDraft }: Props<TierDraft>) {
  const setTiers: ChangeList<Keyed<Tier>> = listOf(setDraft, "tiers");
  return (
    <ListEditor
      items={draft.tiers}
      setItems={setTiers}
      noun="tier"
      max={SITE_LIMITS.tiers}
      blank={() => ({ tier: "", amount: "", perks: [] })}
    >
      {(item, update, i) => (
        <>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Tier name" htmlFor={`tier-name-${i}`}>
              <input
                id={`tier-name-${i}`}
                required
                maxLength={SITE_LIMITS.tier}
                value={item.tier}
                onChange={(event) => update({ tier: event.target.value })}
                className={inputClass}
              />
            </Field>
            <Field label="Amount" htmlFor={`tier-amount-${i}`}>
              <input
                id={`tier-amount-${i}`}
                required
                maxLength={SITE_LIMITS.amount}
                value={item.amount}
                onChange={(event) => update({ amount: event.target.value })}
                className={inputClass}
              />
            </Field>
          </div>
          <ListEditor
            items={item.perks}
            setItems={(change) =>
              setTiers((tiers) =>
                tiers.map((tier) =>
                  tier.key === item.key
                    ? { ...tier, perks: change(tier.perks) }
                    : tier,
                ),
              )
            }
            noun="perk"
            max={SITE_LIMITS.perks}
            blank={() => ({ text: "" })}
          >
            {(perk, updatePerk, j) => (
              <Field label="What it includes" htmlFor={`tier-${i}-perk-${j}`}>
                <input
                  id={`tier-${i}-perk-${j}`}
                  required
                  maxLength={SITE_LIMITS.perk}
                  value={perk.text}
                  onChange={(event) => updatePerk({ text: event.target.value })}
                  className={inputClass}
                />
              </Field>
            )}
          </ListEditor>
        </>
      )}
    </ListEditor>
  );
}

export const tierSpec: SectionSpec<"sponsorTiers", TierDraft> = {
  section: "sponsorTiers",
  name: "tiers",
  toDraft: ({ tiers }) => ({
    tiers: keyed(
      tiers.map(({ tier, amount, perks }) => ({
        tier,
        amount,
        perks: keyed(perks.map((text) => ({ text }))),
      })),
    ),
  }),
  toContent: ({ tiers }) => ({
    case: "sponsorTiers",
    value: {
      tiers: tiers.map(({ tier, amount, perks }) => ({
        tier,
        amount,
        perks: perks.map((perk) => perk.text),
      })),
    },
  }),
  Fields: TierFields,
};

type SponsorDraft = { sponsors: Keyed<SponsorRow>[]; packet: string };

function SponsorFields({ draft, setDraft }: Props<SponsorDraft>) {
  return (
    <>
      <ListEditor
        items={draft.sponsors}
        setItems={listOf(setDraft, "sponsors")}
        noun="sponsor"
        max={SITE_LIMITS.sponsors}
        blank={() => ({ name: "", logo: "", href: "" })}
      >
        {(item, update, i) => (
          <>
            <Field
              label="Company name"
              htmlFor={`sponsor-name-${i}`}
              hint="Also read aloud as the logo's description."
            >
              <input
                id={`sponsor-name-${i}`}
                required
                maxLength={SITE_LIMITS.sponsorName}
                value={item.name}
                onChange={(event) => update({ name: event.target.value })}
                className={inputClass}
              />
            </Field>
            <div className="flex flex-wrap items-center gap-3">
              {item.logo && <Preview src={item.logo} />}
              <ImagePicker
                label={item.logo ? "Replace logo" : "Upload logo"}
                onUploaded={(logo) => update({ logo })}
              />
            </div>
            <Field
              label="Website"
              htmlFor={`sponsor-href-${i}`}
              hint="Optional. A full https:// address."
            >
              <input
                id={`sponsor-href-${i}`}
                type="url"
                maxLength={SITE_LIMITS.href}
                value={item.href}
                onChange={(event) => update({ href: event.target.value })}
                className={inputClass}
              />
            </Field>
          </>
        )}
      </ListEditor>
      <Field
        label="Sponsorship packet link"
        htmlFor="sponsor-packet"
        hint="An https:// address of the PDF. Left empty, every packet link opens an email to the chapter."
      >
        <input
          id="sponsor-packet"
          maxLength={SITE_LIMITS.href}
          value={draft.packet}
          onChange={(event) => {
            const packet = event.target.value;
            setDraft((current) => ({ ...current, packet }));
          }}
          className={inputClass}
        />
      </Field>
    </>
  );
}

export const sponsorSpec: SectionSpec<"sponsors", SponsorDraft> = {
  section: "sponsors",
  name: "sponsors",
  toDraft: ({ sponsors, packet }) => ({ sponsors: keyed(sponsors), packet }),
  toContent: (draft) => ({ case: "sponsors", value: draft }),
  Fields: SponsorFields,
};

const linkKinds = [
  ["instagram", "Instagram"],
  ["linkedin", "LinkedIn"],
  ["discord", "Discord"],
  ["engage", "Engage"],
  ["national", "National SASE"],
  ["other", "Other"],
] as const;

type LinkDraft = { socials: Keyed<SocialLink>[]; committeeDiscord: string };

function LinkFields({ draft, setDraft }: Props<LinkDraft>) {
  return (
    <>
      <ListEditor
        items={draft.socials}
        setItems={listOf(setDraft, "socials")}
        noun="link"
        max={SITE_LIMITS.links}
        blank={() => ({ id: "", label: "", href: "" })}
      >
        {(item, update, i) => (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Kind" htmlFor={`link-kind-${i}`}>
                <select
                  id={`link-kind-${i}`}
                  required
                  value={item.id}
                  onChange={(event) => update({ id: event.target.value })}
                  className={inputClass}
                >
                  <option value="" disabled>
                    Choose a kind
                  </option>
                  {linkKinds.map(([id, label]) => (
                    <option key={id} value={id}>
                      {label}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Label" htmlFor={`link-label-${i}`}>
                <input
                  id={`link-label-${i}`}
                  required
                  maxLength={SITE_LIMITS.linkLabel}
                  value={item.label}
                  onChange={(event) => update({ label: event.target.value })}
                  className={inputClass}
                />
              </Field>
            </div>
            <Field label="Address" htmlFor={`link-href-${i}`}>
              <input
                id={`link-href-${i}`}
                type="url"
                required
                maxLength={SITE_LIMITS.href}
                value={item.href}
                onChange={(event) => update({ href: event.target.value })}
                className={inputClass}
              />
            </Field>
          </>
        )}
      </ListEditor>
      <Field
        label="Committee Discord invite"
        htmlFor="committee-discord-invite"
        hint="Shown on the committee application in the portal. Leave empty to hide it."
      >
        <input
          id="committee-discord-invite"
          type="url"
          maxLength={SITE_LIMITS.href}
          value={draft.committeeDiscord}
          onChange={(event) => {
            const committeeDiscord = event.target.value;
            setDraft((current) => ({ ...current, committeeDiscord }));
          }}
          className={inputClass}
        />
      </Field>
    </>
  );
}

export const linkSpec: SectionSpec<"links", LinkDraft> = {
  section: "links",
  name: "links",
  toDraft: ({ socials, committeeDiscord }) => ({
    socials: keyed(socials),
    committeeDiscord,
  }),
  toContent: (draft) => ({ case: "links", value: draft }),
  Fields: LinkFields,
};

type ProgramDraft = { programs: ProgramText[] };

function ProgramFields({ draft, setDraft }: Props<ProgramDraft>) {
  const update = (slug: string, change: Partial<ProgramText>) =>
    setDraft((current) => ({
      programs: current.programs.map((text) =>
        text.slug === slug ? { ...text, ...change } : text,
      ),
    }));

  return (
    <>
      {draft.programs.map((text) => (
        <fieldset
          key={text.slug}
          className="border-navy-deep grid min-w-0 gap-4 rounded-[1.125rem] border-2 p-4"
        >
          <legend className="text-navy-deep px-1 font-bold">
            {programs.find((program) => program.slug === text.slug)?.title}
          </legend>
          <Field
            label="Summary"
            htmlFor={`program-body-${text.slug}`}
            hint="On the home page."
          >
            <textarea
              id={`program-body-${text.slug}`}
              required
              rows={2}
              maxLength={SITE_LIMITS.programBody}
              value={text.body}
              onChange={(event) =>
                update(text.slug, { body: event.target.value })
              }
              className={inputClass}
            />
          </Field>
          <Field
            label="Details"
            htmlFor={`program-detail-${text.slug}`}
            hint="On the programs page."
          >
            <textarea
              id={`program-detail-${text.slug}`}
              required
              rows={5}
              maxLength={SITE_LIMITS.programDetail}
              value={text.detail}
              onChange={(event) =>
                update(text.slug, { detail: event.target.value })
              }
              className={inputClass}
            />
          </Field>
        </fieldset>
      ))}
    </>
  );
}

export const programSpec: SectionSpec<"programs", ProgramDraft> = {
  section: "programs",
  name: "programs",
  // One row for each program the code names, in its order.
  toDraft: (saved) => ({
    programs: programs.map((program) => {
      const text = saved.programs.find((other) => other.slug === program.slug);
      return {
        slug: program.slug,
        body: text?.body ?? program.body,
        detail: text?.detail ?? program.detail,
      };
    }),
  }),
  toContent: (draft) => ({ case: "programs", value: draft }),
  Fields: ProgramFields,
};

type GalleryDraft = {
  heading: string;
  lead: string;
  photos: Keyed<GalleryImage>[];
};

function GalleryFields({ draft, setDraft }: Props<GalleryDraft>) {
  return (
    <>
      <Field label="Heading" htmlFor="gallery-heading">
        <input
          id="gallery-heading"
          required
          maxLength={SITE_LIMITS.heading}
          value={draft.heading}
          onChange={(event) => {
            const heading = event.target.value;
            setDraft((current) => ({ ...current, heading }));
          }}
          className={inputClass}
        />
      </Field>
      <Field
        label="Line under the heading"
        htmlFor="gallery-lead"
        hint="Optional."
      >
        <textarea
          id="gallery-lead"
          rows={2}
          maxLength={SITE_LIMITS.lead}
          value={draft.lead}
          onChange={(event) => {
            const lead = event.target.value;
            setDraft((current) => ({ ...current, lead }));
          }}
          className={inputClass}
        />
      </Field>
      <ListEditor
        items={draft.photos}
        setItems={listOf(setDraft, "photos")}
        noun="photo"
        max={SITE_LIMITS.photos}
        adder={(add, full) => (
          <ImagePicker
            label="Add photo"
            disabled={full}
            onUploaded={(src) => add({ src, alt: "" })}
          />
        )}
      >
        {(item, update, i) => (
          <>
            <Preview src={item.src} />
            <Field
              label="Description"
              htmlFor={`photo-alt-${i}`}
              hint="Say what is in the picture, for people who cannot see it."
            >
              <textarea
                id={`photo-alt-${i}`}
                required
                rows={2}
                maxLength={SITE_LIMITS.alt}
                value={item.alt}
                onChange={(event) => update({ alt: event.target.value })}
                className={inputClass}
              />
            </Field>
          </>
        )}
      </ListEditor>
    </>
  );
}

export const gallerySpec: SectionSpec<"gallery", GalleryDraft> = {
  section: "gallery",
  name: "gallery",
  toDraft: ({ heading, lead, photos }) => ({
    heading,
    lead,
    photos: keyed(photos),
  }),
  toContent: (draft) => ({ case: "gallery", value: draft }),
  Fields: GalleryFields,
};
