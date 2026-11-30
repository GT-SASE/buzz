CREATE TABLE "buzz_parity_diff" (
	"path" varchar(255) NOT NULL,
	"kind" varchar(16) NOT NULL,
	"fields" text[] NOT NULL,
	"count" bigint DEFAULT 1 NOT NULL,
	"firstSeenAt" timestamp with time zone DEFAULT now() NOT NULL,
	"lastSeenAt" timestamp with time zone DEFAULT now() NOT NULL,
	"userId" varchar(255),
	CONSTRAINT "buzz_parity_diff_path_kind_fields_pk" PRIMARY KEY("path","kind","fields"),
	CONSTRAINT "buzz_parity_diff_kind_check" CHECK ("buzz_parity_diff"."kind" in ('output', 'error'))
);
