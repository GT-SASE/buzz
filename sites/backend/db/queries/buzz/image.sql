-- name: BoardPhotoByUser :one
-- What GET /board/photo/{id} serves. bytes is base64 text, stored out of line
-- and so the one costly column: it comes back empty, and is never fetched, when
-- the request needs no body. A stored image is never empty (byteSize > 0), so
-- empty means left out. held is the quoted etags the caller sent in
-- If-None-Match, and a row whose etag is one of them is a 304; head is a HEAD,
-- which answers with the headers (byteSize is its Content-Length).
SELECT
  etag,
  "contentType",
  "byteSize",
  (CASE WHEN @head::boolean OR '"' || etag || '"' = ANY(@held::text[]) THEN '' ELSE bytes END)::text AS bytes
FROM buzz_board_photo
WHERE "userId" = @id;

-- name: PageImageByID :one
-- What GET /page-image/{id} serves. Its arguments and the empty bytes are those
-- of BoardPhotoByUser.
SELECT
  etag,
  "contentType",
  "byteSize",
  (CASE WHEN @head::boolean OR '"' || etag || '"' = ANY(@held::text[]) THEN '' ELSE bytes END)::text AS bytes
FROM buzz_page_image
WHERE id = @id;
