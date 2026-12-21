-- +goose Up
--
-- Go re-encodes uploaded images (internal/imageproc): JPEG, or PNG for a page image with
-- real transparency. The two tables that store an upload allowed only WebP, which sharp
-- wrote. Rows already stored stay WebP, and the public routes serve the stored type.
ALTER TABLE public.buzz_board_photo
    DROP CONSTRAINT buzz_board_photo_type_check,
    ADD CONSTRAINT buzz_board_photo_type_check CHECK ("contentType" IN ('image/webp', 'image/jpeg', 'image/png'));

ALTER TABLE public.buzz_page_image
    DROP CONSTRAINT buzz_page_image_type_check,
    ADD CONSTRAINT buzz_page_image_type_check CHECK ("contentType" IN ('image/webp', 'image/jpeg', 'image/png'));

-- +goose Down
--
-- Fails while a JPEG or PNG row is stored, rather than deleting an upload: remove those
-- rows first if the rollback is wanted.
ALTER TABLE public.buzz_board_photo
    DROP CONSTRAINT buzz_board_photo_type_check,
    ADD CONSTRAINT buzz_board_photo_type_check CHECK ("contentType" = 'image/webp');

ALTER TABLE public.buzz_page_image
    DROP CONSTRAINT buzz_page_image_type_check,
    ADD CONSTRAINT buzz_page_image_type_check CHECK ("contentType" = 'image/webp');
