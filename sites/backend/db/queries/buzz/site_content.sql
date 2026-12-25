-- name: SiteContentGet :one
-- The newest save of a section, or with before above 0 the newest one older than
-- that version.
SELECT content, version FROM buzz_site_content
WHERE section = sqlc.arg(section) AND (sqlc.arg(before)::int = 0 OR version < sqlc.arg(before)::int)
ORDER BY version DESC
LIMIT 1;

-- name: SiteContentInsert :one
-- Every save adds a row. No row comes back when expected is not the newest
-- version: someone else saved since the caller read the section.
INSERT INTO buzz_site_content (section, version, content, "updatedById")
SELECT sqlc.arg(section)::text, sqlc.arg(expected)::int + 1, sqlc.arg(content)::jsonb, sqlc.arg(updated_by_id)::text
WHERE sqlc.arg(expected)::int = (SELECT coalesce(max(version), 0) FROM buzz_site_content WHERE section = sqlc.arg(section)::text)
ON CONFLICT (section, version) DO NOTHING
RETURNING version;
