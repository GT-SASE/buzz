CREATE TABLE "buzz_election_announcement" (
	"id" varchar(255) PRIMARY KEY DEFAULT gen_random_uuid()::text NOT NULL,
	"electionId" varchar(255) NOT NULL,
	"phase" varchar(16) NOT NULL,
	"title" varchar(120) NOT NULL,
	"createdAt" timestamp with time zone DEFAULT now() NOT NULL,
	"claimedAt" timestamp with time zone,
	"claimToken" uuid,
	"lastMemberId" varchar(255),
	"sentAt" timestamp with time zone,
	"sent" integer DEFAULT 0 NOT NULL,
	"failed" integer DEFAULT 0 NOT NULL,
	"skipped" integer DEFAULT 0 NOT NULL,
	"channel" varchar(8),
	CONSTRAINT "buzz_election_announcement_phase_check" CHECK ("buzz_election_announcement"."phase" in ('nominating', 'voting', 'published'))
);
--> statement-breakpoint
ALTER TABLE "buzz_election_announcement" ADD CONSTRAINT "buzz_election_announcement_electionId_buzz_election_id_fk" FOREIGN KEY ("electionId") REFERENCES "public"."buzz_election"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "buzz_election_announcement_election_idx" ON "buzz_election_announcement" USING btree ("electionId");--> statement-breakpoint
CREATE INDEX "buzz_election_announcement_owed_idx" ON "buzz_election_announcement" USING btree ("createdAt") WHERE "buzz_election_announcement"."sentAt" is null;