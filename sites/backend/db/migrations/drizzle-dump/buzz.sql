-- What pg_dump writes for a database that the Drizzle migrations 0000 to 0022 built:
-- the public schema production has, which `buzzctl migrate adopt buzz` compares a dump
-- of the database with. Derived, never edited. A test holds the baseline migration to it.
--
-- PostgreSQL database dump
--

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

SET default_table_access_method = heap;

--
-- Name: buzz_account; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_account (
    "userId" character varying(255) NOT NULL,
    type character varying(255) NOT NULL,
    provider character varying(255) NOT NULL,
    "providerAccountId" character varying(255) NOT NULL,
    refresh_token text,
    access_token text,
    expires_at integer,
    token_type character varying(255),
    scope character varying(255),
    id_token text,
    session_state character varying(255)
);

--
-- Name: buzz_audit_log; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_audit_log (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "actorId" character varying(255) NOT NULL,
    action character varying(48) NOT NULL,
    "targetType" character varying(24) NOT NULL,
    "targetId" character varying(255),
    "targetLabel" character varying(255),
    before jsonb,
    after jsonb,
    at timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_board_photo; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_board_photo (
    "userId" character varying(255) NOT NULL,
    "contentType" character varying(16) NOT NULL,
    "byteSize" integer NOT NULL,
    bytes text NOT NULL,
    etag character varying(32) NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_board_photo_size_check CHECK ((("byteSize" > 0) AND ("byteSize" <= 204800))),
    CONSTRAINT buzz_board_photo_type_check CHECK ((("contentType")::text = 'image/webp'::text))
);

--
-- Name: buzz_committee_application; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_committee_application (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "userId" character varying(255) NOT NULL,
    cycle character varying(32) NOT NULL,
    "wantsEvents" boolean DEFAULT false NOT NULL,
    "wantsMarketing" boolean DEFAULT false NOT NULL,
    "wantsTreasury" boolean DEFAULT false NOT NULL,
    "discordHandle" character varying(80) NOT NULL,
    "eventsWhy" character varying(2000),
    "eventsCollabs" character varying(1000),
    "marketingWhy" character varying(2000),
    "marketingConnections" character varying(1000),
    "treasuryWhy" character varying(2000),
    "otherOrgs" character varying(1000),
    comments character varying(1000),
    status character varying(16) DEFAULT 'submitted'::character varying NOT NULL,
    "officerNotes" character varying(4000),
    "submittedAt" timestamp with time zone DEFAULT now() NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone,
    "wantsWebsite" boolean DEFAULT false NOT NULL,
    "websiteWhy" character varying(2000),
    "websiteLinks" character varying(1000),
    CONSTRAINT buzz_committee_app_committee_check CHECK (("wantsEvents" OR "wantsMarketing" OR "wantsTreasury" OR "wantsWebsite")),
    CONSTRAINT buzz_committee_app_status_check CHECK (((status)::text = ANY ((ARRAY['submitted'::character varying, 'interviewing'::character varying, 'accepted'::character varying, 'declined'::character varying, 'withdrawn'::character varying])::text[])))
);

--
-- Name: buzz_committee_cycle; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_committee_cycle (
    id character varying(32) NOT NULL,
    "closesAt" timestamp with time zone NOT NULL,
    "createdById" character varying(255),
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone,
    committees character varying(16)[] DEFAULT ARRAY['events'::character varying(16), 'marketing'::character varying(16), 'treasury'::character varying(16), 'website'::character varying(16)] NOT NULL
);

--
-- Name: buzz_election; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    year character varying(9) NOT NULL,
    title character varying(120) NOT NULL,
    phase character varying(16) DEFAULT 'nominating'::character varying NOT NULL,
    "createdById" character varying(255),
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone,
    "opensAt" timestamp with time zone,
    "closesAt" timestamp with time zone,
    "minCheckIns" integer DEFAULT 1 NOT NULL,
    "rollFrozenAt" timestamp with time zone,
    CONSTRAINT buzz_election_min_check_ins_check CHECK (("minCheckIns" >= 1)),
    CONSTRAINT buzz_election_phase_check CHECK (((phase)::text = ANY ((ARRAY['nominating'::character varying, 'voting'::character varying, 'closed'::character varying, 'published'::character varying])::text[])))
);

--
-- Name: buzz_election_announcement; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election_announcement (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "electionId" character varying(255) NOT NULL,
    phase character varying(16) NOT NULL,
    title character varying(120) NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "claimedAt" timestamp with time zone,
    "claimToken" uuid,
    "lastMemberId" character varying(255),
    "sentAt" timestamp with time zone,
    sent integer DEFAULT 0 NOT NULL,
    failed integer DEFAULT 0 NOT NULL,
    skipped integer DEFAULT 0 NOT NULL,
    channel character varying(8),
    CONSTRAINT buzz_election_announcement_phase_check CHECK (((phase)::text = ANY ((ARRAY['nominating'::character varying, 'voting'::character varying, 'published'::character varying])::text[])))
);

--
-- Name: buzz_election_ballot; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election_ballot (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "positionId" character varying(255) NOT NULL,
    "candidateId" character varying(255) NOT NULL
);

--
-- Name: buzz_election_candidate; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election_candidate (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "positionId" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL,
    statement character varying(1000) NOT NULL,
    status character varying(16) DEFAULT 'pending'::character varying NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_election_candidate_status_check CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'approved'::character varying, 'rejected'::character varying])::text[])))
);

--
-- Name: buzz_election_position; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election_position (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "electionId" character varying(255) NOT NULL,
    title character varying(80) NOT NULL,
    "sortOrder" integer DEFAULT 0 NOT NULL
);

--
-- Name: buzz_election_roll; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election_roll (
    "electionId" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL
);

--
-- Name: buzz_election_voter; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_election_voter (
    "electionId" character varying(255) NOT NULL,
    "positionId" character varying(255) NOT NULL,
    "voterId" character varying(255) NOT NULL
);

--
-- Name: buzz_event; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_event (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    title character varying(200) NOT NULL,
    description text,
    location character varying(200),
    "startsAt" timestamp with time zone NOT NULL,
    "pointsValue" integer DEFAULT 10 NOT NULL,
    "checkInCode" character varying(12) NOT NULL,
    "checkInEnabled" boolean DEFAULT true NOT NULL,
    "maxCheckIns" integer,
    "currentCheckIns" integer DEFAULT 0 NOT NULL,
    "archivedAt" timestamp with time zone,
    "createdById" character varying(255) NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone,
    CONSTRAINT buzz_event_current_check_ins_check CHECK (("currentCheckIns" >= 0)),
    CONSTRAINT buzz_event_max_check_ins_check CHECK ((("maxCheckIns" IS NULL) OR ("maxCheckIns" > 0))),
    CONSTRAINT buzz_event_points_value_check CHECK (("pointsValue" >= 0))
);

--
-- Name: buzz_event_check_in; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_event_check_in (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "eventId" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL,
    method character varying(16) DEFAULT 'code'::character varying NOT NULL,
    "pointsEarned" integer NOT NULL,
    "actedByUserId" character varying(255),
    "checkedInAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_check_in_method_check CHECK (((method)::text = ANY ((ARRAY['code'::character varying, 'manual'::character varying])::text[]))),
    CONSTRAINT buzz_check_in_points_earned_check CHECK (("pointsEarned" >= 0))
);

--
-- Name: buzz_event_rsvp; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_event_rsvp (
    "eventId" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_event_series_member; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_event_series_member (
    "eventId" character varying(255) NOT NULL,
    "seriesId" character varying(255) NOT NULL,
    cadence character varying(12) NOT NULL,
    "position" integer NOT NULL,
    CONSTRAINT buzz_event_series_member_cadence_check CHECK (((cadence)::text = ANY ((ARRAY['weekly'::character varying, 'biweekly'::character varying])::text[]))),
    CONSTRAINT buzz_event_series_member_position_check CHECK (("position" >= 0))
);

--
-- Name: buzz_event_waitlist; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_event_waitlist (
    "eventId" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_kin_group; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_kin_group (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    year character varying(9) NOT NULL,
    name character varying(80) NOT NULL,
    description character varying(600),
    capacity integer,
    "isOpen" boolean DEFAULT true NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone,
    semester character varying(16) NOT NULL,
    CONSTRAINT buzz_kin_group_capacity_check CHECK (((capacity IS NULL) OR (capacity > 0)))
);

--
-- Name: buzz_kin_membership; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_kin_membership (
    "userId" character varying(255) NOT NULL,
    semester character varying(16) NOT NULL,
    "groupId" character varying(255) NOT NULL,
    points integer DEFAULT 0 NOT NULL,
    "joinedAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_kin_membership_points_check CHECK ((points >= 0))
);

--
-- Name: buzz_leaderboard_preference; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_leaderboard_preference (
    "userId" character varying(255) NOT NULL,
    "hideName" boolean DEFAULT false NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_member_profile; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_member_profile (
    "userId" character varying(255) NOT NULL,
    "graduationYear" smallint,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_member_profile_graduation_year_check CHECK ((("graduationYear" IS NULL) OR (("graduationYear" >= 2000) AND ("graduationYear" <= 2100))))
);

--
-- Name: buzz_mentorship_enrollment; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_mentorship_enrollment (
    "userId" character varying(255) NOT NULL,
    role character varying(16) NOT NULL,
    status character varying(16) DEFAULT 'interested'::character varying NOT NULL,
    note character varying(400),
    points integer DEFAULT 0 NOT NULL,
    "enrolledAt" timestamp with time zone,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone,
    year character varying(9) NOT NULL,
    CONSTRAINT buzz_mentorship_points_check CHECK ((points >= 0)),
    CONSTRAINT buzz_mentorship_role_check CHECK (((role)::text = ANY ((ARRAY['mentor'::character varying, 'mentee'::character varying])::text[]))),
    CONSTRAINT buzz_mentorship_status_check CHECK (((status)::text = ANY ((ARRAY['interested'::character varying, 'enrolled'::character varying, 'withdrawn'::character varying])::text[])))
);

--
-- Name: buzz_notification_preference; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_notification_preference (
    "userId" character varying(255) NOT NULL,
    "eventEmails" boolean DEFAULT true NOT NULL,
    "electionEmails" boolean DEFAULT true NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_page; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_page (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    slug character varying(60) NOT NULL,
    title character varying(200) NOT NULL,
    description character varying(300) DEFAULT ''::character varying NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    published boolean DEFAULT false NOT NULL,
    "createdById" character varying(255),
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_page_image; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_page_image (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "contentType" character varying(16) NOT NULL,
    "byteSize" integer NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    bytes text NOT NULL,
    etag character varying(32) NOT NULL,
    "createdById" character varying(255),
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_page_image_dims_check CHECK ((((width >= 1) AND (width <= 1600)) AND ((height >= 1) AND (height <= 10000)))),
    CONSTRAINT buzz_page_image_size_check CHECK ((("byteSize" > 0) AND ("byteSize" <= 1048576))),
    CONSTRAINT buzz_page_image_type_check CHECK ((("contentType")::text = 'image/webp'::text))
);

--
-- Name: buzz_page_redirect; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_page_redirect (
    "fromSlug" character varying(60) NOT NULL,
    "pageId" character varying(255) NOT NULL,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: buzz_page_version; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_page_version (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "pageId" character varying(255) NOT NULL,
    number integer NOT NULL,
    slug character varying(60) NOT NULL,
    title character varying(200) NOT NULL,
    description character varying(300) DEFAULT ''::character varying NOT NULL,
    body text DEFAULT ''::text NOT NULL,
    "restoredFrom" integer,
    "createdById" character varying(255),
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL,
    "publishedAt" timestamp with time zone,
    "supersededAt" timestamp with time zone
);

--
-- Name: buzz_parity_diff; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_parity_diff (
    path character varying(255) NOT NULL,
    kind character varying(16) NOT NULL,
    fields text[] NOT NULL,
    count bigint DEFAULT 1 NOT NULL,
    "firstSeenAt" timestamp with time zone DEFAULT now() NOT NULL,
    "lastSeenAt" timestamp with time zone DEFAULT now() NOT NULL,
    "userId" character varying(255),
    CONSTRAINT buzz_parity_diff_kind_check CHECK (((kind)::text = ANY ((ARRAY['output'::character varying, 'error'::character varying])::text[])))
);

--
-- Name: buzz_points_ledger; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_points_ledger (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    "userId" character varying(255) NOT NULL,
    delta integer NOT NULL,
    reason character varying(255) NOT NULL,
    source character varying(24) NOT NULL,
    "eventId" character varying(255),
    "actedByUserId" character varying(255),
    at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_points_ledger_source_check CHECK (((source)::text = ANY ((ARRAY['check_in'::character varying, 'manual_check_in'::character varying, 'check_in_removed'::character varying, 'kin_award'::character varying, 'kin_group_award'::character varying, 'opening_balance'::character varying])::text[])))
);

--
-- Name: buzz_rate_limit; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_rate_limit (
    key character varying(255) NOT NULL,
    "windowStart" timestamp with time zone NOT NULL,
    count integer NOT NULL
);

--
-- Name: buzz_resume; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_resume (
    "userId" character varying(255) NOT NULL,
    "fileName" character varying(180) NOT NULL,
    "mimeType" character varying(80) NOT NULL,
    "byteSize" integer NOT NULL,
    "fileBytes" text NOT NULL,
    "uploadedAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT buzz_resume_mime_check CHECK ((("mimeType")::text = 'application/pdf'::text)),
    CONSTRAINT buzz_resume_size_check CHECK ((("byteSize" > 0) AND ("byteSize" <= 2097152)))
);

--
-- Name: buzz_session; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_session (
    "sessionToken" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL,
    expires timestamp with time zone NOT NULL
);

--
-- Name: buzz_user; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_user (
    id character varying(255) DEFAULT (gen_random_uuid())::text NOT NULL,
    name character varying(255),
    email character varying(255) NOT NULL,
    "emailVerified" timestamp with time zone,
    image character varying(255),
    role character varying(16) DEFAULT 'MEMBER'::character varying NOT NULL,
    CONSTRAINT buzz_user_role_check CHECK (((role)::text = ANY ((ARRAY['MEMBER'::character varying, 'ADMIN'::character varying, 'SUPER_ADMIN'::character varying])::text[])))
);

--
-- Name: buzz_verification_token; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.buzz_verification_token (
    identifier character varying(255) NOT NULL,
    token character varying(255) NOT NULL,
    expires timestamp with time zone NOT NULL
);

--
-- Name: buzz_account buzz_account_provider_providerAccountId_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_account
    ADD CONSTRAINT "buzz_account_provider_providerAccountId_pk" PRIMARY KEY (provider, "providerAccountId");

--
-- Name: buzz_audit_log buzz_audit_log_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_audit_log
    ADD CONSTRAINT buzz_audit_log_pkey PRIMARY KEY (id);

--
-- Name: buzz_board_photo buzz_board_photo_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_board_photo
    ADD CONSTRAINT buzz_board_photo_pkey PRIMARY KEY ("userId");

--
-- Name: buzz_committee_application buzz_committee_app_user_cycle; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_committee_application
    ADD CONSTRAINT buzz_committee_app_user_cycle UNIQUE ("userId", cycle);

--
-- Name: buzz_committee_application buzz_committee_application_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_committee_application
    ADD CONSTRAINT buzz_committee_application_pkey PRIMARY KEY (id);

--
-- Name: buzz_committee_cycle buzz_committee_cycle_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_committee_cycle
    ADD CONSTRAINT buzz_committee_cycle_pkey PRIMARY KEY (id);

--
-- Name: buzz_election_announcement buzz_election_announcement_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_announcement
    ADD CONSTRAINT buzz_election_announcement_pkey PRIMARY KEY (id);

--
-- Name: buzz_election_ballot buzz_election_ballot_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_ballot
    ADD CONSTRAINT buzz_election_ballot_pkey PRIMARY KEY (id);

--
-- Name: buzz_election_candidate buzz_election_candidate_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_candidate
    ADD CONSTRAINT buzz_election_candidate_pkey PRIMARY KEY (id);

--
-- Name: buzz_election_candidate buzz_election_candidate_unique; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_candidate
    ADD CONSTRAINT buzz_election_candidate_unique UNIQUE ("positionId", "userId");

--
-- Name: buzz_election buzz_election_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election
    ADD CONSTRAINT buzz_election_pkey PRIMARY KEY (id);

--
-- Name: buzz_election_position buzz_election_position_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_position
    ADD CONSTRAINT buzz_election_position_pkey PRIMARY KEY (id);

--
-- Name: buzz_election_roll buzz_election_roll_electionId_userId_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_roll
    ADD CONSTRAINT "buzz_election_roll_electionId_userId_pk" PRIMARY KEY ("electionId", "userId");

--
-- Name: buzz_election_voter buzz_election_voter_positionId_voterId_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_voter
    ADD CONSTRAINT "buzz_election_voter_positionId_voterId_pk" PRIMARY KEY ("positionId", "voterId");

--
-- Name: buzz_event_check_in buzz_event_check_in_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_check_in
    ADD CONSTRAINT buzz_event_check_in_pkey PRIMARY KEY (id);

--
-- Name: buzz_event_check_in buzz_event_check_in_unique; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_check_in
    ADD CONSTRAINT buzz_event_check_in_unique UNIQUE ("eventId", "userId");

--
-- Name: buzz_event buzz_event_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event
    ADD CONSTRAINT buzz_event_pkey PRIMARY KEY (id);

--
-- Name: buzz_event_rsvp buzz_event_rsvp_eventId_userId_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_rsvp
    ADD CONSTRAINT "buzz_event_rsvp_eventId_userId_pk" PRIMARY KEY ("eventId", "userId");

--
-- Name: buzz_event_series_member buzz_event_series_member_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_series_member
    ADD CONSTRAINT buzz_event_series_member_pkey PRIMARY KEY ("eventId");

--
-- Name: buzz_event_waitlist buzz_event_waitlist_eventId_userId_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_waitlist
    ADD CONSTRAINT "buzz_event_waitlist_eventId_userId_pk" PRIMARY KEY ("eventId", "userId");

--
-- Name: buzz_kin_group buzz_kin_group_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_kin_group
    ADD CONSTRAINT buzz_kin_group_pkey PRIMARY KEY (id);

--
-- Name: buzz_kin_membership buzz_kin_membership_userId_semester_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_kin_membership
    ADD CONSTRAINT "buzz_kin_membership_userId_semester_pk" PRIMARY KEY ("userId", semester);

--
-- Name: buzz_leaderboard_preference buzz_leaderboard_preference_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_leaderboard_preference
    ADD CONSTRAINT buzz_leaderboard_preference_pkey PRIMARY KEY ("userId");

--
-- Name: buzz_member_profile buzz_member_profile_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_member_profile
    ADD CONSTRAINT buzz_member_profile_pkey PRIMARY KEY ("userId");

--
-- Name: buzz_mentorship_enrollment buzz_mentorship_enrollment_userId_year_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_mentorship_enrollment
    ADD CONSTRAINT "buzz_mentorship_enrollment_userId_year_pk" PRIMARY KEY ("userId", year);

--
-- Name: buzz_notification_preference buzz_notification_preference_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_notification_preference
    ADD CONSTRAINT buzz_notification_preference_pkey PRIMARY KEY ("userId");

--
-- Name: buzz_page_image buzz_page_image_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_image
    ADD CONSTRAINT buzz_page_image_pkey PRIMARY KEY (id);

--
-- Name: buzz_page buzz_page_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page
    ADD CONSTRAINT buzz_page_pkey PRIMARY KEY (id);

--
-- Name: buzz_page_redirect buzz_page_redirect_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_redirect
    ADD CONSTRAINT buzz_page_redirect_pkey PRIMARY KEY ("fromSlug");

--
-- Name: buzz_page_version buzz_page_version_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_version
    ADD CONSTRAINT buzz_page_version_pkey PRIMARY KEY (id);

--
-- Name: buzz_parity_diff buzz_parity_diff_path_kind_fields_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_parity_diff
    ADD CONSTRAINT buzz_parity_diff_path_kind_fields_pk PRIMARY KEY (path, kind, fields);

--
-- Name: buzz_points_ledger buzz_points_ledger_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_points_ledger
    ADD CONSTRAINT buzz_points_ledger_pkey PRIMARY KEY (id);

--
-- Name: buzz_rate_limit buzz_rate_limit_key_windowStart_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_rate_limit
    ADD CONSTRAINT "buzz_rate_limit_key_windowStart_pk" PRIMARY KEY (key, "windowStart");

--
-- Name: buzz_resume buzz_resume_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_resume
    ADD CONSTRAINT buzz_resume_pkey PRIMARY KEY ("userId");

--
-- Name: buzz_session buzz_session_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_session
    ADD CONSTRAINT buzz_session_pkey PRIMARY KEY ("sessionToken");

--
-- Name: buzz_user buzz_user_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_user
    ADD CONSTRAINT buzz_user_pkey PRIMARY KEY (id);

--
-- Name: buzz_verification_token buzz_verification_token_identifier_token_pk; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_verification_token
    ADD CONSTRAINT buzz_verification_token_identifier_token_pk PRIMARY KEY (identifier, token);

--
-- Name: buzz_account_user_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_account_user_id_idx ON public.buzz_account USING btree ("userId");

--
-- Name: buzz_audit_log_action_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_audit_log_action_at_idx ON public.buzz_audit_log USING btree (action, at DESC NULLS LAST);

--
-- Name: buzz_audit_log_actor_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_audit_log_actor_at_idx ON public.buzz_audit_log USING btree ("actorId", at DESC NULLS LAST);

--
-- Name: buzz_audit_log_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_audit_log_at_idx ON public.buzz_audit_log USING btree (at DESC NULLS LAST);

--
-- Name: buzz_committee_app_cycle_status_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_committee_app_cycle_status_idx ON public.buzz_committee_application USING btree (cycle, status);

--
-- Name: buzz_election_announcement_election_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_announcement_election_idx ON public.buzz_election_announcement USING btree ("electionId");

--
-- Name: buzz_election_announcement_owed_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_announcement_owed_idx ON public.buzz_election_announcement USING btree ("createdAt") WHERE ("sentAt" IS NULL);

--
-- Name: buzz_election_ballot_candidate_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_ballot_candidate_idx ON public.buzz_election_ballot USING btree ("candidateId");

--
-- Name: buzz_election_ballot_position_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_ballot_position_idx ON public.buzz_election_ballot USING btree ("positionId");

--
-- Name: buzz_election_position_election_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_position_election_idx ON public.buzz_election_position USING btree ("electionId");

--
-- Name: buzz_election_voter_election_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_voter_election_idx ON public.buzz_election_voter USING btree ("electionId");

--
-- Name: buzz_election_year_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_election_year_idx ON public.buzz_election USING btree (year);

--
-- Name: buzz_event_check_in_code_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX buzz_event_check_in_code_idx ON public.buzz_event USING btree ("checkInCode");

--
-- Name: buzz_event_check_in_event_checked_in_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_check_in_event_checked_in_idx ON public.buzz_event_check_in USING btree ("eventId", "checkedInAt" DESC NULLS LAST);

--
-- Name: buzz_event_check_in_user_checked_in_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_check_in_user_checked_in_idx ON public.buzz_event_check_in USING btree ("userId", "checkedInAt" DESC NULLS LAST);

--
-- Name: buzz_event_created_by_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_created_by_idx ON public.buzz_event USING btree ("createdById");

--
-- Name: buzz_event_rsvp_user_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_rsvp_user_idx ON public.buzz_event_rsvp USING btree ("userId");

--
-- Name: buzz_event_series_member_series_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_series_member_series_idx ON public.buzz_event_series_member USING btree ("seriesId", "position");

--
-- Name: buzz_event_starts_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_starts_at_idx ON public.buzz_event USING btree ("startsAt");

--
-- Name: buzz_event_waitlist_queue_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_waitlist_queue_idx ON public.buzz_event_waitlist USING btree ("eventId", "createdAt");

--
-- Name: buzz_event_waitlist_user_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_event_waitlist_user_idx ON public.buzz_event_waitlist USING btree ("userId");

--
-- Name: buzz_kin_group_semester_name_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX buzz_kin_group_semester_name_idx ON public.buzz_kin_group USING btree (semester, lower((name)::text));

--
-- Name: buzz_kin_group_year_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_kin_group_year_idx ON public.buzz_kin_group USING btree (year);

--
-- Name: buzz_kin_membership_group_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_kin_membership_group_idx ON public.buzz_kin_membership USING btree ("groupId");

--
-- Name: buzz_mentorship_status_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_mentorship_status_idx ON public.buzz_mentorship_enrollment USING btree (status);

--
-- Name: buzz_mentorship_year_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_mentorship_year_idx ON public.buzz_mentorship_enrollment USING btree (year);

--
-- Name: buzz_page_redirect_page_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_page_redirect_page_idx ON public.buzz_page_redirect USING btree ("pageId");

--
-- Name: buzz_page_slug_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX buzz_page_slug_idx ON public.buzz_page USING btree (slug);

--
-- Name: buzz_page_updated_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_page_updated_at_idx ON public.buzz_page USING btree ("updatedAt");

--
-- Name: buzz_page_version_number_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX buzz_page_version_number_idx ON public.buzz_page_version USING btree ("pageId", number);

--
-- Name: buzz_page_version_open_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX buzz_page_version_open_idx ON public.buzz_page_version USING btree ("pageId") WHERE (("publishedAt" IS NULL) AND ("supersededAt" IS NULL));

--
-- Name: buzz_points_ledger_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_points_ledger_at_idx ON public.buzz_points_ledger USING btree (at DESC NULLS LAST);

--
-- Name: buzz_points_ledger_event_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_points_ledger_event_idx ON public.buzz_points_ledger USING btree ("eventId");

--
-- Name: buzz_points_ledger_source_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_points_ledger_source_at_idx ON public.buzz_points_ledger USING btree (source, at DESC NULLS LAST);

--
-- Name: buzz_points_ledger_user_at_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_points_ledger_user_at_idx ON public.buzz_points_ledger USING btree ("userId", at DESC NULLS LAST);

--
-- Name: buzz_rate_limit_window_start_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_rate_limit_window_start_idx ON public.buzz_rate_limit USING btree ("windowStart");

--
-- Name: buzz_session_user_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX buzz_session_user_id_idx ON public.buzz_session USING btree ("userId");

--
-- Name: buzz_user_email_lower_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX buzz_user_email_lower_idx ON public.buzz_user USING btree (lower((email)::text));

--
-- Name: buzz_account buzz_account_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_account
    ADD CONSTRAINT "buzz_account_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_board_photo buzz_board_photo_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_board_photo
    ADD CONSTRAINT "buzz_board_photo_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_committee_application buzz_committee_application_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_committee_application
    ADD CONSTRAINT "buzz_committee_application_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_committee_cycle buzz_committee_cycle_createdById_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_committee_cycle
    ADD CONSTRAINT "buzz_committee_cycle_createdById_buzz_user_id_fk" FOREIGN KEY ("createdById") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_election_announcement buzz_election_announcement_electionId_buzz_election_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_announcement
    ADD CONSTRAINT "buzz_election_announcement_electionId_buzz_election_id_fk" FOREIGN KEY ("electionId") REFERENCES public.buzz_election(id) ON DELETE CASCADE;

--
-- Name: buzz_election_ballot buzz_election_ballot_candidateId_buzz_election_candidate_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_ballot
    ADD CONSTRAINT "buzz_election_ballot_candidateId_buzz_election_candidate_id_fk" FOREIGN KEY ("candidateId") REFERENCES public.buzz_election_candidate(id) ON DELETE CASCADE;

--
-- Name: buzz_election_ballot buzz_election_ballot_positionId_buzz_election_position_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_ballot
    ADD CONSTRAINT "buzz_election_ballot_positionId_buzz_election_position_id_fk" FOREIGN KEY ("positionId") REFERENCES public.buzz_election_position(id) ON DELETE CASCADE;

--
-- Name: buzz_election_candidate buzz_election_candidate_positionId_buzz_election_position_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_candidate
    ADD CONSTRAINT "buzz_election_candidate_positionId_buzz_election_position_id_fk" FOREIGN KEY ("positionId") REFERENCES public.buzz_election_position(id) ON DELETE CASCADE;

--
-- Name: buzz_election_candidate buzz_election_candidate_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_candidate
    ADD CONSTRAINT "buzz_election_candidate_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_election buzz_election_createdById_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election
    ADD CONSTRAINT "buzz_election_createdById_buzz_user_id_fk" FOREIGN KEY ("createdById") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_election_position buzz_election_position_electionId_buzz_election_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_position
    ADD CONSTRAINT "buzz_election_position_electionId_buzz_election_id_fk" FOREIGN KEY ("electionId") REFERENCES public.buzz_election(id) ON DELETE CASCADE;

--
-- Name: buzz_election_roll buzz_election_roll_electionId_buzz_election_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_roll
    ADD CONSTRAINT "buzz_election_roll_electionId_buzz_election_id_fk" FOREIGN KEY ("electionId") REFERENCES public.buzz_election(id) ON DELETE CASCADE;

--
-- Name: buzz_election_roll buzz_election_roll_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_roll
    ADD CONSTRAINT "buzz_election_roll_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_election_voter buzz_election_voter_electionId_buzz_election_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_voter
    ADD CONSTRAINT "buzz_election_voter_electionId_buzz_election_id_fk" FOREIGN KEY ("electionId") REFERENCES public.buzz_election(id) ON DELETE CASCADE;

--
-- Name: buzz_election_voter buzz_election_voter_positionId_buzz_election_position_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_voter
    ADD CONSTRAINT "buzz_election_voter_positionId_buzz_election_position_id_fk" FOREIGN KEY ("positionId") REFERENCES public.buzz_election_position(id) ON DELETE CASCADE;

--
-- Name: buzz_election_voter buzz_election_voter_voterId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_election_voter
    ADD CONSTRAINT "buzz_election_voter_voterId_buzz_user_id_fk" FOREIGN KEY ("voterId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_event_check_in buzz_event_check_in_actedByUserId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_check_in
    ADD CONSTRAINT "buzz_event_check_in_actedByUserId_buzz_user_id_fk" FOREIGN KEY ("actedByUserId") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_event_check_in buzz_event_check_in_eventId_buzz_event_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_check_in
    ADD CONSTRAINT "buzz_event_check_in_eventId_buzz_event_id_fk" FOREIGN KEY ("eventId") REFERENCES public.buzz_event(id) ON DELETE CASCADE;

--
-- Name: buzz_event_check_in buzz_event_check_in_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_check_in
    ADD CONSTRAINT "buzz_event_check_in_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_event buzz_event_createdById_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event
    ADD CONSTRAINT "buzz_event_createdById_buzz_user_id_fk" FOREIGN KEY ("createdById") REFERENCES public.buzz_user(id);

--
-- Name: buzz_event_rsvp buzz_event_rsvp_eventId_buzz_event_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_rsvp
    ADD CONSTRAINT "buzz_event_rsvp_eventId_buzz_event_id_fk" FOREIGN KEY ("eventId") REFERENCES public.buzz_event(id) ON DELETE CASCADE;

--
-- Name: buzz_event_rsvp buzz_event_rsvp_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_rsvp
    ADD CONSTRAINT "buzz_event_rsvp_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_event_series_member buzz_event_series_member_eventId_buzz_event_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_series_member
    ADD CONSTRAINT "buzz_event_series_member_eventId_buzz_event_id_fk" FOREIGN KEY ("eventId") REFERENCES public.buzz_event(id) ON DELETE CASCADE;

--
-- Name: buzz_event_waitlist buzz_event_waitlist_eventId_buzz_event_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_waitlist
    ADD CONSTRAINT "buzz_event_waitlist_eventId_buzz_event_id_fk" FOREIGN KEY ("eventId") REFERENCES public.buzz_event(id) ON DELETE CASCADE;

--
-- Name: buzz_event_waitlist buzz_event_waitlist_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_event_waitlist
    ADD CONSTRAINT "buzz_event_waitlist_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_kin_membership buzz_kin_membership_groupId_buzz_kin_group_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_kin_membership
    ADD CONSTRAINT "buzz_kin_membership_groupId_buzz_kin_group_id_fk" FOREIGN KEY ("groupId") REFERENCES public.buzz_kin_group(id) ON DELETE CASCADE;

--
-- Name: buzz_kin_membership buzz_kin_membership_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_kin_membership
    ADD CONSTRAINT "buzz_kin_membership_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_leaderboard_preference buzz_leaderboard_preference_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_leaderboard_preference
    ADD CONSTRAINT "buzz_leaderboard_preference_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_member_profile buzz_member_profile_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_member_profile
    ADD CONSTRAINT "buzz_member_profile_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_mentorship_enrollment buzz_mentorship_enrollment_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_mentorship_enrollment
    ADD CONSTRAINT "buzz_mentorship_enrollment_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_notification_preference buzz_notification_preference_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_notification_preference
    ADD CONSTRAINT "buzz_notification_preference_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_page buzz_page_createdById_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page
    ADD CONSTRAINT "buzz_page_createdById_buzz_user_id_fk" FOREIGN KEY ("createdById") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_page_image buzz_page_image_createdById_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_image
    ADD CONSTRAINT "buzz_page_image_createdById_buzz_user_id_fk" FOREIGN KEY ("createdById") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_page_redirect buzz_page_redirect_pageId_buzz_page_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_redirect
    ADD CONSTRAINT "buzz_page_redirect_pageId_buzz_page_id_fk" FOREIGN KEY ("pageId") REFERENCES public.buzz_page(id) ON DELETE CASCADE;

--
-- Name: buzz_page_version buzz_page_version_createdById_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_version
    ADD CONSTRAINT "buzz_page_version_createdById_buzz_user_id_fk" FOREIGN KEY ("createdById") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_page_version buzz_page_version_pageId_buzz_page_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_page_version
    ADD CONSTRAINT "buzz_page_version_pageId_buzz_page_id_fk" FOREIGN KEY ("pageId") REFERENCES public.buzz_page(id) ON DELETE CASCADE;

--
-- Name: buzz_points_ledger buzz_points_ledger_actedByUserId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_points_ledger
    ADD CONSTRAINT "buzz_points_ledger_actedByUserId_buzz_user_id_fk" FOREIGN KEY ("actedByUserId") REFERENCES public.buzz_user(id) ON DELETE SET NULL;

--
-- Name: buzz_points_ledger buzz_points_ledger_eventId_buzz_event_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_points_ledger
    ADD CONSTRAINT "buzz_points_ledger_eventId_buzz_event_id_fk" FOREIGN KEY ("eventId") REFERENCES public.buzz_event(id) ON DELETE CASCADE;

--
-- Name: buzz_points_ledger buzz_points_ledger_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_points_ledger
    ADD CONSTRAINT "buzz_points_ledger_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_resume buzz_resume_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_resume
    ADD CONSTRAINT "buzz_resume_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- Name: buzz_session buzz_session_userId_buzz_user_id_fk; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.buzz_session
    ADD CONSTRAINT "buzz_session_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE;

--
-- PostgreSQL database dump complete
--
