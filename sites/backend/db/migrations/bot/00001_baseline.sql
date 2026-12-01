-- +goose Up
--
-- The bot's schema as the bot's Drizzle migrations 0000 to 0005 left it, grants
-- and row policies included: the discord_bot schema, taken from a pg_dump of a
-- database those migrations built (kept whole in ../drizzle-dump/bot.sql), less the
-- session settings the dump begins with. A database that Drizzle built already has
-- all of this: `buzzctl migrate adopt bot` checks that and records this migration as
-- applied without running it.
--
-- The role comes first. It is made when it is missing, with no password, which the
-- operator sets once with ALTER ROLE (docs/SETUP.md), so no credential is ever in this
-- repository. The operator may have made it first, as SETUP.md has it: then it is
-- checked, not trusted, and refused if it has more power than the bot may (the login
-- the grants below are written for owns nothing and bypasses nothing). Its bounds on
-- whatever the bot starts are set either way; that takes the role's creator, which
-- the owner running this is.

-- +goose StatementBegin
DO $$
DECLARE
  too_much boolean;
BEGIN
  SELECT rolsuper OR rolbypassrls OR rolinherit OR rolcreaterole INTO too_much
    FROM pg_catalog.pg_roles WHERE rolname = 'bot_app';
  IF NOT FOUND THEN
    CREATE ROLE bot_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
  ELSIF too_much THEN
    RAISE EXCEPTION 'role bot_app has more power than the bot may (superuser, bypassrls, inherit or createrole): make it as docs/SETUP.md does, or drop it'
      USING ERRCODE = '42501';
  END IF;
  ALTER ROLE bot_app SET statement_timeout = '10s';
  ALTER ROLE bot_app SET idle_in_transaction_session_timeout = '15s';
  ALTER ROLE bot_app SET timezone = 'UTC';
END;
$$;
-- +goose StatementEnd

--
-- PostgreSQL database dump
--

--
-- Name: discord_bot; Type: SCHEMA; Schema: -; Owner: -
--

CREATE SCHEMA IF NOT EXISTS discord_bot;

--
-- Name: discord_id; Type: DOMAIN; Schema: discord_bot; Owner: -
--

CREATE DOMAIN discord_bot.discord_id AS text
	CONSTRAINT discord_id_check CHECK ((VALUE ~ '^[0-9]{17,20}$'::text));

--
-- Name: event_reminder_kind; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.event_reminder_kind AS ENUM (
    'daily_steps',
    'pickup_before',
    'pickup_day',
    'steps_unassigned',
    'budget_due',
    'engage_due',
    'budget_overdue',
    'engage_overdue',
    'engage_picture_late',
    'marketing_week',
    'slides_unassigned',
    'pickup_unset',
    'marketing_saturday',
    'slides_due',
    'slides_tomorrow',
    'event_today'
);

--
-- Name: event_status; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.event_status AS ENUM (
    'active',
    'closed'
);

--
-- Name: event_step_kind; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.event_step_kind AS ENUM (
    'budget_sheet',
    'engage_post',
    'engage_picture',
    'budget_approved',
    'slides',
    'food_pickup'
);

--
-- Name: job_run_status; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.job_run_status AS ENUM (
    'running',
    'succeeded',
    'failed'
);

--
-- Name: managed_channel_status; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.managed_channel_status AS ENUM (
    'active',
    'unavailable',
    'removed'
);

--
-- Name: reminder_kind; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.reminder_kind AS ENUM (
    'three_days',
    'one_day',
    'due_day',
    'overdue'
);

--
-- Name: reminder_state; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.reminder_state AS ENUM (
    'claimed',
    'sent',
    'skipped'
);

--
-- Name: task_status; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.task_status AS ENUM (
    'open',
    'done'
);

--
-- Name: thread_status; Type: TYPE; Schema: discord_bot; Owner: -
--

CREATE TYPE discord_bot.thread_status AS ENUM (
    'pending',
    'active',
    'missing'
);

--
-- Name: config_audit; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.config_audit (
    id bigint NOT NULL,
    guild_id discord_bot.discord_id NOT NULL,
    actor_id discord_bot.discord_id NOT NULL,
    action text NOT NULL,
    old_values jsonb,
    new_values jsonb NOT NULL,
    version_after integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT config_audit_action_known CHECK ((action = ANY (ARRAY['role_bindings'::text, 'settings'::text])))
);

--
-- Name: config_audit_id_seq; Type: SEQUENCE; Schema: discord_bot; Owner: -
--

ALTER TABLE discord_bot.config_audit ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME discord_bot.config_audit_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: event_reminder_log; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.event_reminder_log (
    event_id uuid NOT NULL,
    kind discord_bot.event_reminder_kind NOT NULL,
    reminder_date date NOT NULL,
    state discord_bot.reminder_state DEFAULT 'claimed'::discord_bot.reminder_state NOT NULL,
    claim_token uuid DEFAULT gen_random_uuid() NOT NULL,
    attempts integer DEFAULT 1 NOT NULL,
    claimed_at timestamp with time zone DEFAULT now() NOT NULL,
    sent_at timestamp with time zone,
    message_id discord_bot.discord_id,
    CONSTRAINT event_reminder_log_attempts_positive CHECK ((attempts >= 1)),
    CONSTRAINT event_reminder_log_date_range CHECK (((reminder_date >= '2000-01-01'::date) AND (reminder_date <= '9999-12-31'::date))),
    CONSTRAINT event_reminder_log_message_only_when_sent CHECK (((message_id IS NULL) OR (state = 'sent'::discord_bot.reminder_state))),
    CONSTRAINT event_reminder_log_sent_at_matches_state CHECK (((sent_at IS NOT NULL) = (state = 'sent'::discord_bot.reminder_state)))
);

--
-- Name: event_step_assignees; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.event_step_assignees (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    event_id uuid NOT NULL,
    guild_id discord_bot.discord_id NOT NULL,
    kind discord_bot.event_step_kind NOT NULL,
    user_id discord_bot.discord_id NOT NULL,
    assigned_by discord_bot.discord_id NOT NULL,
    removed_at timestamp with time zone,
    removed_by discord_bot.discord_id,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT event_step_assignees_kind_assignable CHECK ((kind <> ALL (ARRAY['budget_approved'::discord_bot.event_step_kind, 'engage_picture'::discord_bot.event_step_kind]))),
    CONSTRAINT event_step_assignees_removed_together CHECK (((removed_at IS NULL) = (removed_by IS NULL)))
);

--
-- Name: event_steps; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.event_steps (
    event_id uuid NOT NULL,
    guild_id discord_bot.discord_id NOT NULL,
    kind discord_bot.event_step_kind NOT NULL,
    status discord_bot.task_status DEFAULT 'open'::discord_bot.task_status NOT NULL,
    completed_at timestamp with time zone,
    completed_by discord_bot.discord_id,
    handoff_claimed_at timestamp with time zone,
    handoff_sent_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    not_needed_at timestamp with time zone,
    not_needed_by discord_bot.discord_id,
    CONSTRAINT event_steps_completed_by_matches_status CHECK (((completed_by IS NOT NULL) = (status = 'done'::discord_bot.task_status))),
    CONSTRAINT event_steps_completed_matches_status CHECK (((completed_at IS NOT NULL) = (status = 'done'::discord_bot.task_status))),
    CONSTRAINT event_steps_handoff_only_when_done CHECK (((handoff_claimed_at IS NULL) OR ((status = 'done'::discord_bot.task_status) AND (kind <> 'food_pickup'::discord_bot.event_step_kind)))),
    CONSTRAINT event_steps_handoff_sent_after_claim CHECK (((handoff_sent_at IS NULL) OR (handoff_claimed_at IS NOT NULL))),
    CONSTRAINT event_steps_not_needed_only_open_slides CHECK (((not_needed_at IS NULL) OR ((kind = 'slides'::discord_bot.event_step_kind) AND (status = 'open'::discord_bot.task_status)))),
    CONSTRAINT event_steps_not_needed_together CHECK (((not_needed_at IS NULL) = (not_needed_by IS NULL)))
);

--
-- Name: events; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.events (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    guild_id discord_bot.discord_id NOT NULL,
    channel_id discord_bot.discord_id NOT NULL,
    name text NOT NULL,
    event_date date NOT NULL,
    thread_id discord_bot.discord_id,
    overview_message_id discord_bot.discord_id,
    status discord_bot.event_status DEFAULT 'active'::discord_bot.event_status NOT NULL,
    thread_status discord_bot.thread_status DEFAULT 'pending'::discord_bot.thread_status NOT NULL,
    created_by discord_bot.discord_id NOT NULL,
    deleted_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    post_attempt_at timestamp with time zone,
    pickup_time time without time zone,
    CONSTRAINT events_event_date_range CHECK (((event_date >= '2000-01-01'::date) AND (event_date <= '9999-12-31'::date))),
    CONSTRAINT events_name_length CHECK ((char_length(name) >= 1)),
    CONSTRAINT events_thread_matches_status CHECK (((thread_id IS NULL) = (thread_status = 'pending'::discord_bot.thread_status)))
);

--
-- Name: guild_config; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.guild_config (
    guild_id discord_bot.discord_id NOT NULL,
    officer_role_id discord_bot.discord_id NOT NULL,
    admin_role_id discord_bot.discord_id NOT NULL,
    timezone text DEFAULT 'America/New_York'::text NOT NULL,
    reminders_enabled boolean DEFAULT true NOT NULL,
    version integer DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    eboard_role_id discord_bot.discord_id,
    events_committee_role_id discord_bot.discord_id,
    treasury_role_id discord_bot.discord_id,
    marketing_role_id discord_bot.discord_id,
    CONSTRAINT guild_config_admin_not_everyone CHECK (((admin_role_id)::text <> (guild_id)::text)),
    CONSTRAINT guild_config_eboard_not_everyone CHECK (((eboard_role_id)::text <> (guild_id)::text)),
    CONSTRAINT guild_config_events_committee_not_everyone CHECK (((events_committee_role_id)::text <> (guild_id)::text)),
    CONSTRAINT guild_config_marketing_not_everyone CHECK (((marketing_role_id)::text <> (guild_id)::text)),
    CONSTRAINT guild_config_officer_not_everyone CHECK (((officer_role_id)::text <> (guild_id)::text)),
    CONSTRAINT guild_config_treasury_not_everyone CHECK (((treasury_role_id)::text <> (guild_id)::text)),
    CONSTRAINT guild_config_version_positive CHECK ((version >= 1))
);

--
-- Name: interaction_claims; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.interaction_claims (
    interaction_id discord_bot.discord_id NOT NULL,
    claimed_at timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: job_runs; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.job_runs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    job_name text NOT NULL,
    status discord_bot.job_run_status DEFAULT 'running'::discord_bot.job_run_status NOT NULL,
    started_at timestamp with time zone DEFAULT now() NOT NULL,
    heartbeat_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    results jsonb DEFAULT '{}'::jsonb NOT NULL,
    error text,
    CONSTRAINT job_runs_error_size CHECK ((char_length(error) <= 4000)),
    CONSTRAINT job_runs_finished_matches_status CHECK (((finished_at IS NULL) = (status = 'running'::discord_bot.job_run_status))),
    CONSTRAINT job_runs_job_name_length CHECK (((char_length(job_name) >= 1) AND (char_length(job_name) <= 64))),
    CONSTRAINT job_runs_results_size CHECK ((char_length((results)::text) <= 16000))
);

--
-- Name: managed_channels; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.managed_channels (
    guild_id discord_bot.discord_id NOT NULL,
    channel_id discord_bot.discord_id NOT NULL,
    status discord_bot.managed_channel_status DEFAULT 'active'::discord_bot.managed_channel_status NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: reminder_log; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.reminder_log (
    task_id uuid NOT NULL,
    kind discord_bot.reminder_kind NOT NULL,
    due_date date NOT NULL,
    state discord_bot.reminder_state DEFAULT 'claimed'::discord_bot.reminder_state NOT NULL,
    claim_token uuid DEFAULT gen_random_uuid() NOT NULL,
    attempts integer DEFAULT 1 NOT NULL,
    claimed_at timestamp with time zone DEFAULT now() NOT NULL,
    sent_at timestamp with time zone,
    message_id discord_bot.discord_id,
    refused_attempts integer DEFAULT 0 NOT NULL,
    CONSTRAINT reminder_log_attempts_positive CHECK ((attempts >= 1)),
    CONSTRAINT reminder_log_due_date_range CHECK (((due_date >= '2000-01-01'::date) AND (due_date <= '9999-12-31'::date))),
    CONSTRAINT reminder_log_message_only_when_sent CHECK (((message_id IS NULL) OR (state = 'sent'::discord_bot.reminder_state))),
    CONSTRAINT reminder_log_refused_attempts_range CHECK (((refused_attempts >= 0) AND (refused_attempts <= attempts))),
    CONSTRAINT reminder_log_sent_at_matches_state CHECK (((sent_at IS NOT NULL) = (state = 'sent'::discord_bot.reminder_state)))
);

--
-- Name: row_versions; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.row_versions (
    id bigint NOT NULL,
    source_table text NOT NULL,
    operation text NOT NULL,
    row_id text NOT NULL,
    old_row jsonb NOT NULL,
    changed_at timestamp with time zone DEFAULT now() NOT NULL,
    xid text DEFAULT (pg_current_xact_id())::text,
    CONSTRAINT row_versions_operation_known CHECK ((operation = ANY (ARRAY['UPDATE'::text, 'DELETE'::text])))
);

--
-- Name: row_versions_id_seq; Type: SEQUENCE; Schema: discord_bot; Owner: -
--

ALTER TABLE discord_bot.row_versions ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME discord_bot.row_versions_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: setup_drafts; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.setup_drafts (
    guild_id discord_bot.discord_id NOT NULL,
    actor_id discord_bot.discord_id NOT NULL,
    officer_role_id discord_bot.discord_id NOT NULL,
    admin_role_id discord_bot.discord_id NOT NULL,
    eboard_role_id discord_bot.discord_id NOT NULL,
    events_committee_role_id discord_bot.discord_id NOT NULL,
    treasury_role_id discord_bot.discord_id NOT NULL,
    marketing_role_id discord_bot.discord_id NOT NULL,
    fingerprint text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT setup_drafts_admin_not_everyone CHECK (((admin_role_id)::text <> (guild_id)::text)),
    CONSTRAINT setup_drafts_eboard_not_everyone CHECK (((eboard_role_id)::text <> (guild_id)::text)),
    CONSTRAINT setup_drafts_events_committee_not_everyone CHECK (((events_committee_role_id)::text <> (guild_id)::text)),
    CONSTRAINT setup_drafts_fingerprint_shape CHECK ((fingerprint ~ '^[A-Za-z0-9_-]{8,64}$'::text)),
    CONSTRAINT setup_drafts_marketing_not_everyone CHECK (((marketing_role_id)::text <> (guild_id)::text)),
    CONSTRAINT setup_drafts_officer_not_everyone CHECK (((officer_role_id)::text <> (guild_id)::text)),
    CONSTRAINT setup_drafts_treasury_not_everyone CHECK (((treasury_role_id)::text <> (guild_id)::text))
);

--
-- Name: task_reassignments; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.task_reassignments (
    id bigint NOT NULL,
    guild_id discord_bot.discord_id NOT NULL,
    actor_id discord_bot.discord_id NOT NULL,
    task_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

--
-- Name: task_reassignments_id_seq; Type: SEQUENCE; Schema: discord_bot; Owner: -
--

ALTER TABLE discord_bot.task_reassignments ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME discord_bot.task_reassignments_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

--
-- Name: tasks; Type: TABLE; Schema: discord_bot; Owner: -
--

CREATE TABLE discord_bot.tasks (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    event_id uuid NOT NULL,
    guild_id discord_bot.discord_id NOT NULL,
    assignee_id discord_bot.discord_id NOT NULL,
    description text NOT NULL,
    due_date date NOT NULL,
    status discord_bot.task_status DEFAULT 'open'::discord_bot.task_status NOT NULL,
    completed_at timestamp with time zone,
    created_by discord_bot.discord_id NOT NULL,
    deleted_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT tasks_completed_matches_status CHECK (((completed_at IS NOT NULL) = (status = 'done'::discord_bot.task_status))),
    CONSTRAINT tasks_description_length CHECK ((char_length(description) >= 1)),
    CONSTRAINT tasks_due_date_range CHECK (((due_date >= '2000-01-01'::date) AND (due_date <= '9999-12-31'::date)))
);

--
-- Name: config_audit config_audit_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.config_audit
    ADD CONSTRAINT config_audit_pkey PRIMARY KEY (id);

--
-- Name: event_reminder_log event_reminder_log_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.event_reminder_log
    ADD CONSTRAINT event_reminder_log_pkey PRIMARY KEY (event_id, kind, reminder_date);

--
-- Name: event_step_assignees event_step_assignees_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.event_step_assignees
    ADD CONSTRAINT event_step_assignees_pkey PRIMARY KEY (id);

--
-- Name: event_steps event_steps_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.event_steps
    ADD CONSTRAINT event_steps_pkey PRIMARY KEY (event_id, kind);

--
-- Name: events events_id_guild_unique; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.events
    ADD CONSTRAINT events_id_guild_unique UNIQUE (id, guild_id);

--
-- Name: events events_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.events
    ADD CONSTRAINT events_pkey PRIMARY KEY (id);

--
-- Name: guild_config guild_config_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.guild_config
    ADD CONSTRAINT guild_config_pkey PRIMARY KEY (guild_id);

--
-- Name: interaction_claims interaction_claims_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.interaction_claims
    ADD CONSTRAINT interaction_claims_pkey PRIMARY KEY (interaction_id);

--
-- Name: job_runs job_runs_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.job_runs
    ADD CONSTRAINT job_runs_pkey PRIMARY KEY (id);

--
-- Name: managed_channels managed_channels_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.managed_channels
    ADD CONSTRAINT managed_channels_pkey PRIMARY KEY (guild_id, channel_id);

--
-- Name: reminder_log reminder_log_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.reminder_log
    ADD CONSTRAINT reminder_log_pkey PRIMARY KEY (task_id, kind, due_date);

--
-- Name: row_versions row_versions_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.row_versions
    ADD CONSTRAINT row_versions_pkey PRIMARY KEY (id);

--
-- Name: setup_drafts setup_drafts_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.setup_drafts
    ADD CONSTRAINT setup_drafts_pkey PRIMARY KEY (guild_id);

--
-- Name: task_reassignments task_reassignments_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.task_reassignments
    ADD CONSTRAINT task_reassignments_pkey PRIMARY KEY (id);

--
-- Name: tasks tasks_pkey; Type: CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.tasks
    ADD CONSTRAINT tasks_pkey PRIMARY KEY (id);

--
-- Name: config_audit_guild_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX config_audit_guild_idx ON discord_bot.config_audit USING btree (guild_id, id DESC);

--
-- Name: event_reminder_log_open_claims_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX event_reminder_log_open_claims_idx ON discord_bot.event_reminder_log USING btree (claimed_at) WHERE (state = 'claimed'::discord_bot.reminder_state);

--
-- Name: event_step_assignees_by_user_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX event_step_assignees_by_user_idx ON discord_bot.event_step_assignees USING btree (guild_id, user_id) WHERE (removed_at IS NULL);

--
-- Name: event_step_assignees_live_uq; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE UNIQUE INDEX event_step_assignees_live_uq ON discord_bot.event_step_assignees USING btree (event_id, kind, user_id) WHERE (removed_at IS NULL);

--
-- Name: events_by_thread_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX events_by_thread_idx ON discord_bot.events USING btree (guild_id, thread_id) WHERE (thread_id IS NOT NULL);

--
-- Name: events_channel_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX events_channel_idx ON discord_bot.events USING btree (guild_id, channel_id);

--
-- Name: events_live_by_date_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX events_live_by_date_idx ON discord_bot.events USING btree (guild_id, event_date) WHERE (deleted_at IS NULL);

--
-- Name: events_live_thread_uq; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE UNIQUE INDEX events_live_thread_uq ON discord_bot.events USING btree (thread_id) WHERE ((deleted_at IS NULL) AND (thread_id IS NOT NULL));

--
-- Name: events_one_pending_create_uq; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE UNIQUE INDEX events_one_pending_create_uq ON discord_bot.events USING btree (guild_id, channel_id, created_by, name, event_date) WHERE ((deleted_at IS NULL) AND (thread_status = 'pending'::discord_bot.thread_status));

--
-- Name: events_open_by_date_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX events_open_by_date_idx ON discord_bot.events USING btree (status, event_date) WHERE (deleted_at IS NULL);

--
-- Name: job_runs_latest_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX job_runs_latest_idx ON discord_bot.job_runs USING btree (job_name, started_at DESC);

--
-- Name: job_runs_one_running_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE UNIQUE INDEX job_runs_one_running_idx ON discord_bot.job_runs USING btree (job_name) WHERE (status = 'running'::discord_bot.job_run_status);

--
-- Name: reminder_log_open_claims_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX reminder_log_open_claims_idx ON discord_bot.reminder_log USING btree (claimed_at) WHERE (state = 'claimed'::discord_bot.reminder_state);

--
-- Name: row_versions_change_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX row_versions_change_idx ON discord_bot.row_versions USING btree (xid, source_table, row_id);

--
-- Name: row_versions_lookup_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX row_versions_lookup_idx ON discord_bot.row_versions USING btree (source_table, row_id, id DESC);

--
-- Name: task_reassignments_by_actor_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX task_reassignments_by_actor_idx ON discord_bot.task_reassignments USING btree (guild_id, actor_id, created_at);

--
-- Name: tasks_by_creator_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX tasks_by_creator_idx ON discord_bot.tasks USING btree (guild_id, created_by, created_at);

--
-- Name: tasks_event_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX tasks_event_idx ON discord_bot.tasks USING btree (event_id);

--
-- Name: tasks_open_by_assignee_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX tasks_open_by_assignee_idx ON discord_bot.tasks USING btree (guild_id, assignee_id, due_date) WHERE ((status = 'open'::discord_bot.task_status) AND (deleted_at IS NULL));

--
-- Name: tasks_open_by_due_date_idx; Type: INDEX; Schema: discord_bot; Owner: -
--

CREATE INDEX tasks_open_by_due_date_idx ON discord_bot.tasks USING btree (due_date, guild_id) WHERE ((status = 'open'::discord_bot.task_status) AND (deleted_at IS NULL));

--
-- Name: config_audit config_audit_guild_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.config_audit
    ADD CONSTRAINT config_audit_guild_id_fkey FOREIGN KEY (guild_id) REFERENCES discord_bot.guild_config(guild_id);

--
-- Name: event_reminder_log event_reminder_log_event_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.event_reminder_log
    ADD CONSTRAINT event_reminder_log_event_id_fkey FOREIGN KEY (event_id) REFERENCES discord_bot.events(id);

--
-- Name: event_step_assignees event_step_assignees_event_id_guild_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.event_step_assignees
    ADD CONSTRAINT event_step_assignees_event_id_guild_id_fkey FOREIGN KEY (event_id, guild_id) REFERENCES discord_bot.events(id, guild_id);

--
-- Name: event_steps event_steps_event_id_guild_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.event_steps
    ADD CONSTRAINT event_steps_event_id_guild_id_fkey FOREIGN KEY (event_id, guild_id) REFERENCES discord_bot.events(id, guild_id);

--
-- Name: events events_guild_id_channel_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.events
    ADD CONSTRAINT events_guild_id_channel_id_fkey FOREIGN KEY (guild_id, channel_id) REFERENCES discord_bot.managed_channels(guild_id, channel_id);

--
-- Name: managed_channels managed_channels_guild_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.managed_channels
    ADD CONSTRAINT managed_channels_guild_id_fkey FOREIGN KEY (guild_id) REFERENCES discord_bot.guild_config(guild_id);

--
-- Name: reminder_log reminder_log_task_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.reminder_log
    ADD CONSTRAINT reminder_log_task_id_fkey FOREIGN KEY (task_id) REFERENCES discord_bot.tasks(id);

--
-- Name: task_reassignments task_reassignments_guild_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.task_reassignments
    ADD CONSTRAINT task_reassignments_guild_id_fkey FOREIGN KEY (guild_id) REFERENCES discord_bot.guild_config(guild_id);

--
-- Name: task_reassignments task_reassignments_task_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.task_reassignments
    ADD CONSTRAINT task_reassignments_task_id_fkey FOREIGN KEY (task_id) REFERENCES discord_bot.tasks(id);

--
-- Name: tasks tasks_event_id_guild_id_fkey; Type: FK CONSTRAINT; Schema: discord_bot; Owner: -
--

ALTER TABLE ONLY discord_bot.tasks
    ADD CONSTRAINT tasks_event_id_guild_id_fkey FOREIGN KEY (event_id, guild_id) REFERENCES discord_bot.events(id, guild_id);

--
-- Name: interaction_claims; Type: ROW SECURITY; Schema: discord_bot; Owner: -
--

ALTER TABLE discord_bot.interaction_claims ENABLE ROW LEVEL SECURITY;

--
-- Name: interaction_claims interaction_claims_expire; Type: POLICY; Schema: discord_bot; Owner: -
--

CREATE POLICY interaction_claims_expire ON discord_bot.interaction_claims FOR DELETE TO bot_app USING ((claimed_at < (now() - '1 day'::interval)));

--
-- Name: interaction_claims interaction_claims_insert; Type: POLICY; Schema: discord_bot; Owner: -
--

CREATE POLICY interaction_claims_insert ON discord_bot.interaction_claims FOR INSERT TO bot_app WITH CHECK (true);

--
-- Name: interaction_claims interaction_claims_read; Type: POLICY; Schema: discord_bot; Owner: -
--

CREATE POLICY interaction_claims_read ON discord_bot.interaction_claims FOR SELECT TO bot_app USING (true);

--
-- Name: SCHEMA discord_bot; Type: ACL; Schema: -; Owner: -
--

GRANT USAGE ON SCHEMA discord_bot TO bot_app;

--
-- Name: TYPE discord_id; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.discord_id FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.discord_id TO bot_app;

--
-- Name: TYPE event_reminder_kind; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.event_reminder_kind FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.event_reminder_kind TO bot_app;

--
-- Name: TYPE event_status; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.event_status FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.event_status TO bot_app;

--
-- Name: TYPE event_step_kind; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.event_step_kind FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.event_step_kind TO bot_app;

--
-- Name: TYPE job_run_status; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.job_run_status FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.job_run_status TO bot_app;

--
-- Name: TYPE managed_channel_status; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.managed_channel_status FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.managed_channel_status TO bot_app;

--
-- Name: TYPE reminder_kind; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.reminder_kind FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.reminder_kind TO bot_app;

--
-- Name: TYPE reminder_state; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.reminder_state FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.reminder_state TO bot_app;

--
-- Name: TYPE task_status; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.task_status FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.task_status TO bot_app;

--
-- Name: TYPE thread_status; Type: ACL; Schema: discord_bot; Owner: -
--

REVOKE ALL ON TYPE discord_bot.thread_status FROM PUBLIC;
GRANT ALL ON TYPE discord_bot.thread_status TO bot_app;

--
-- Name: TABLE config_audit; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.config_audit TO bot_app;

--
-- Name: TABLE event_reminder_log; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: COLUMN event_reminder_log.state; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(state) ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: COLUMN event_reminder_log.claim_token; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(claim_token) ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: COLUMN event_reminder_log.attempts; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(attempts) ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: COLUMN event_reminder_log.claimed_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(claimed_at) ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: COLUMN event_reminder_log.sent_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(sent_at) ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: COLUMN event_reminder_log.message_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(message_id) ON TABLE discord_bot.event_reminder_log TO bot_app;

--
-- Name: TABLE event_step_assignees; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.event_step_assignees TO bot_app;

--
-- Name: COLUMN event_step_assignees.removed_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(removed_at) ON TABLE discord_bot.event_step_assignees TO bot_app;

--
-- Name: COLUMN event_step_assignees.removed_by; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(removed_by) ON TABLE discord_bot.event_step_assignees TO bot_app;

--
-- Name: TABLE event_steps; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.status; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(status) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.completed_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(completed_at) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.completed_by; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(completed_by) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.handoff_claimed_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(handoff_claimed_at) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.handoff_sent_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(handoff_sent_at) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.updated_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(updated_at) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.not_needed_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(not_needed_at) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: COLUMN event_steps.not_needed_by; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(not_needed_by) ON TABLE discord_bot.event_steps TO bot_app;

--
-- Name: TABLE events; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT,UPDATE ON TABLE discord_bot.events TO bot_app;

--
-- Name: TABLE guild_config; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.officer_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(officer_role_id) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.admin_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(admin_role_id) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.timezone; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(timezone) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.reminders_enabled; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(reminders_enabled) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.version; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(version) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.updated_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(updated_at) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.eboard_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(eboard_role_id) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.events_committee_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(events_committee_role_id) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.treasury_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(treasury_role_id) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: COLUMN guild_config.marketing_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(marketing_role_id) ON TABLE discord_bot.guild_config TO bot_app;

--
-- Name: TABLE interaction_claims; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT,DELETE ON TABLE discord_bot.interaction_claims TO bot_app;

--
-- Name: TABLE job_runs; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.job_runs TO bot_app;

--
-- Name: COLUMN job_runs.status; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(status) ON TABLE discord_bot.job_runs TO bot_app;

--
-- Name: COLUMN job_runs.finished_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(finished_at) ON TABLE discord_bot.job_runs TO bot_app;

--
-- Name: COLUMN job_runs.results; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(results) ON TABLE discord_bot.job_runs TO bot_app;

--
-- Name: COLUMN job_runs.error; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(error) ON TABLE discord_bot.job_runs TO bot_app;

--
-- Name: TABLE managed_channels; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.managed_channels TO bot_app;

--
-- Name: COLUMN managed_channels.status; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(status) ON TABLE discord_bot.managed_channels TO bot_app;

--
-- Name: COLUMN managed_channels.updated_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(updated_at) ON TABLE discord_bot.managed_channels TO bot_app;

--
-- Name: TABLE reminder_log; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.state; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(state) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.claim_token; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(claim_token) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.attempts; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(attempts) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.claimed_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(claimed_at) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.sent_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(sent_at) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.message_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(message_id) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: COLUMN reminder_log.refused_attempts; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(refused_attempts) ON TABLE discord_bot.reminder_log TO bot_app;

--
-- Name: TABLE row_versions; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT INSERT ON TABLE discord_bot.row_versions TO bot_app;

--
-- Name: TABLE setup_drafts; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.actor_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(actor_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.officer_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(officer_role_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.admin_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(admin_role_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.eboard_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(eboard_role_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.events_committee_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(events_committee_role_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.treasury_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(treasury_role_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.marketing_role_id; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(marketing_role_id) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.fingerprint; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(fingerprint) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: COLUMN setup_drafts.created_at; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT UPDATE(created_at) ON TABLE discord_bot.setup_drafts TO bot_app;

--
-- Name: TABLE task_reassignments; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT ON TABLE discord_bot.task_reassignments TO bot_app;

--
-- Name: TABLE tasks; Type: ACL; Schema: discord_bot; Owner: -
--

GRANT SELECT,INSERT,UPDATE ON TABLE discord_bot.tasks TO bot_app;

--
-- PostgreSQL database dump complete
--

-- Nothing here is open to PUBLIC. A new table, sequence or function would start open
-- or have to be checked, and the Drizzle migration this replaces said so too, so a
-- later migration that adds an object repeats these REVOKEs for it.
REVOKE ALL ON SCHEMA discord_bot FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA discord_bot FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA discord_bot FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA discord_bot FROM PUBLIC;
