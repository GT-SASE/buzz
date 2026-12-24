-- name: SiteContentGet :one
SELECT content, version FROM buzz_site_content WHERE section = $1;

-- name: SiteContentInsert :one
-- The first save of a section. No row comes back when it has been saved already.
INSERT INTO buzz_site_content (section, content, "updatedById")
VALUES ($1, $2, $3)
ON CONFLICT (section) DO NOTHING
RETURNING version;

-- name: SiteContentUpdate :one
-- A later save. No row comes back when someone else saved since version.
UPDATE buzz_site_content
SET content = $2, "updatedById" = $3, version = version + 1, "updatedAt" = now()
WHERE section = $1 AND version = $4
RETURNING version;
