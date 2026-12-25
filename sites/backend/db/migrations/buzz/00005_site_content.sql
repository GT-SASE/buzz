-- +goose Up
--
-- The public pages' text that officers edit in the portal: the FAQ, sponsor tiers,
-- sponsors, social links, program descriptions and the trip gallery. One row per
-- save holds a whole section as one document, which Go validates before it stores
-- it (internal/rpc/sitecontent). The highest version of a section is what is live,
-- and the earlier rows are what an officer can load back. No row means no officer
-- has saved the section, and the public site shows the text in the web app's code.
-- A save names the version it started from and adds the next one.
CREATE TABLE public.buzz_site_content (
    section text NOT NULL,
    version integer NOT NULL,
    content jsonb NOT NULL,
    "updatedById" character varying(255),
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_site_content_pkey PRIMARY KEY (section, version),
    CONSTRAINT "buzz_site_content_updatedById_fkey" FOREIGN KEY ("updatedById") REFERENCES public.buzz_user(id) ON DELETE SET NULL
);

-- +goose Down
DROP TABLE public.buzz_site_content;
