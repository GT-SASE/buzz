-- name: GetAnnouncement :one
-- The site banner: the buzz_page row under the reserved slug (ANNOUNCEMENT_SLUG
-- in sites/web/src/lib/page-slug.ts).
SELECT title, description, body, published, "updatedAt"
FROM buzz_page
WHERE slug = $1;

-- name: SaveAnnouncement :one
-- Every save, the first or a later one, moves updatedAt: it is the version a
-- visitor's dismissal is keyed on. A later save leaves createdById as it was.
INSERT INTO buzz_page (slug, title, description, body, published, "createdById", "updatedAt")
VALUES ($1, $2, $3, $4, $5, sqlc.arg(created_by_id)::text, now())
ON CONFLICT (slug) DO UPDATE SET
  title = EXCLUDED.title,
  description = EXCLUDED.description,
  body = EXCLUDED.body,
  published = EXCLUDED.published,
  "updatedAt" = now()
RETURNING "updatedAt";
