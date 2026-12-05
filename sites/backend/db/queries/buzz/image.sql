-- name: BoardPhotoByUser :one
-- What GET /board/photo/{id} serves. bytes is base64 text.
SELECT bytes, etag, "contentType"
FROM buzz_board_photo
WHERE "userId" = $1;

-- name: PageImageByID :one
-- What GET /page-image/{id} serves. bytes is base64 text.
SELECT bytes, etag, "contentType"
FROM buzz_page_image
WHERE id = $1;
