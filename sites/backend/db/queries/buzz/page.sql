-- name: PageList :many
-- Live pages, newest edit first. The site banner has its own editor, and its
-- slug is a parameter so that it lives in Go once.
SELECT id, slug, title, published, "updatedAt"
FROM buzz_page
WHERE slug <> sqlc.arg(banner_slug)
ORDER BY "updatedAt" DESC;

-- name: PageOpenDrafts :many
-- Every page's open draft: the version nothing has published or replaced.
SELECT "pageId", title, "updatedAt"
FROM buzz_page_version
WHERE "publishedAt" IS NULL AND "supersededAt" IS NULL;

-- name: PageByID :one
SELECT id, slug, title, description, body, published, "createdById", "createdAt", "updatedAt"
FROM buzz_page
WHERE id = sqlc.arg(id) AND slug <> sqlc.arg(banner_slug);

-- name: PageLockByID :one
-- The page, locked until the transaction ends. Every change to a page starts
-- here, so two officers' saves and publishes take turns.
SELECT id, slug, title, description, body, published, "createdById", "createdAt", "updatedAt"
FROM buzz_page
WHERE id = sqlc.arg(id) AND slug <> sqlc.arg(banner_slug)
FOR UPDATE;

-- name: PageOpenDraft :one
SELECT id, "pageId", number, slug, title, description, body, "restoredFrom", "createdById", "createdAt", "updatedAt", "publishedAt", "supersededAt"
FROM buzz_page_version
WHERE "pageId" = $1 AND "publishedAt" IS NULL AND "supersededAt" IS NULL;

-- name: PageTopNumber :one
-- The highest version number of a page, 0 when it has none.
SELECT COALESCE(MAX(number), 0)::int AS top
FROM buzz_page_version
WHERE "pageId" = $1;

-- name: PageVersions :many
SELECT v.number, v.slug, v.title, v."restoredFrom", v."createdAt", v."updatedAt", v."publishedAt", v."supersededAt",
       u.name AS author_name, u.email AS author_email
FROM buzz_page_version v
LEFT JOIN buzz_user u ON u.id = v."createdById"
WHERE v."pageId" = $1
ORDER BY v.number DESC;

-- name: PageIsPublished :one
SELECT published FROM buzz_page WHERE id = $1;

-- name: PageInsert :one
-- A page starts as a draft. Defaults fill the id and both instants.
INSERT INTO buzz_page (slug, title, description, body, published, "createdById")
VALUES ($1, $2, $3, $4, false, $5)
RETURNING id, slug, title, description, body, published, "createdById", "createdAt", "updatedAt";

-- name: PageVersionInsert :exec
INSERT INTO buzz_page_version ("pageId", number, slug, title, description, body, "restoredFrom", "createdById")
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: PageSlugTaken :one
-- Whether a page other than this one holds the slug.
SELECT EXISTS (SELECT 1 FROM buzz_page WHERE slug = $1 AND id <> $2);

-- name: PageEverPublished :one
SELECT EXISTS (SELECT 1 FROM buzz_page_version WHERE "pageId" = $1 AND "publishedAt" IS NOT NULL);

-- name: PageDraftSave :exec
-- Edit the open draft in place.
UPDATE buzz_page_version
SET slug = $2, title = $3, description = $4, body = $5, "updatedAt" = $6, "createdById" = $7
WHERE id = $1;

-- name: PageFollowDraft :exec
-- A page that was never live is only its draft: its row follows the text.
-- Every UPDATE of buzz_page sets "updatedAt" itself, as Drizzle's $onUpdate did.
UPDATE buzz_page
SET slug = $2, title = $3, description = $4, body = $5, "updatedAt" = $6
WHERE id = $1;

-- name: PageRedirectUpsert :exec
INSERT INTO buzz_page_redirect ("fromSlug", "pageId")
VALUES ($1, $2)
ON CONFLICT ("fromSlug") DO UPDATE SET "pageId" = EXCLUDED."pageId";

-- name: PageRedirectDelete :exec
DELETE FROM buzz_page_redirect WHERE "fromSlug" = $1;

-- name: PageRedirectSlugs :many
-- Every old address of the page, whose cached redirect or 404 changes with it.
SELECT "fromSlug" FROM buzz_page_redirect WHERE "pageId" = $1;

-- name: PagePublish :exec
-- The draft's text goes live.
UPDATE buzz_page
SET slug = $2, title = $3, description = $4, body = $5, published = true, "updatedAt" = $6
WHERE id = $1;

-- name: PageVersionPublish :exec
UPDATE buzz_page_version SET "publishedAt" = $2, "updatedAt" = $2 WHERE id = $1;

-- name: PageNewestNumber :one
SELECT number FROM buzz_page_version WHERE "pageId" = $1 ORDER BY number DESC LIMIT 1;

-- name: PageUnpublish :exec
UPDATE buzz_page SET published = false, "updatedAt" = $2 WHERE id = $1;

-- name: PageVersionByNumber :one
SELECT slug, title, description, body, number
FROM buzz_page_version
WHERE "pageId" = $1 AND number = $2;

-- name: PageVersionSupersede :exec
UPDATE buzz_page_version SET "supersededAt" = $2 WHERE id = $1;

-- name: PageDelete :exec
-- Versions and redirects go with it (ON DELETE CASCADE).
DELETE FROM buzz_page WHERE id = $1;

-- name: PageImageInsert :one
-- The id and the instant come from the column defaults.
INSERT INTO buzz_page_image ("contentType", "byteSize", width, height, bytes, etag, "createdById")
VALUES ('image/webp', $1, $2, $3, $4, $5, $6)
RETURNING id;
