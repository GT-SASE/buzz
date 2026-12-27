-- name: GetAnnouncement :one
-- The site banner: the buzz_page row under the reserved slug (ANNOUNCEMENT_SLUG
-- in sites/web/src/lib/page-slug.ts).
SELECT title, description, body, published, "updatedAt"
FROM buzz_page
WHERE slug = $1;

-- name: SaveAnnouncement :one
-- Every save, the first or a later one, moves updatedAt: it is the version a
-- visitor's dismissal is keyed on. A later save leaves createdById as it was.
-- With the banner the form opened as, a later save replaces only that one, or
-- the same one again (a retry of a save whose answer was lost). Otherwise it
-- writes nothing and returns no row.
INSERT INTO buzz_page (slug, title, description, body, published, "createdById", "updatedAt")
VALUES ($1, $2, $3, $4, $5, sqlc.arg(created_by_id)::text, now())
ON CONFLICT (slug) DO UPDATE SET
  title = EXCLUDED.title,
  description = EXCLUDED.description,
  body = EXCLUDED.body,
  published = EXCLUDED.published,
  "updatedAt" = now()
WHERE sqlc.narg(opened_title)::text IS NULL
  OR (buzz_page.title, buzz_page.description, buzz_page.body, buzz_page.published) = (
    sqlc.narg(opened_title)::text,
    sqlc.narg(opened_description)::text,
    sqlc.narg(opened_body)::text,
    sqlc.narg(opened_published)::boolean
  )
  OR (buzz_page.title, buzz_page.description, buzz_page.body, buzz_page.published)
    = (EXCLUDED.title, EXCLUDED.description, EXCLUDED.body, EXCLUDED.published)
RETURNING "updatedAt";
