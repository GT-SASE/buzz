-- +goose Up
--
-- buzz_parity_diff held what shadow mode found while the TypeScript backend and the
-- Go one answered the same calls: one row per distinct difference, never a value. The
-- TypeScript backend, shadow mode and the parity harness are gone (P34), and nothing
-- reads or writes the table.
DROP TABLE IF EXISTS public.buzz_parity_diff;
