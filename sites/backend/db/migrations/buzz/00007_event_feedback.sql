-- +goose Up

-- What a member who checked in says of an event: a rating and, if they like, a
-- comment. Officers read only totals and comments, never who wrote them
-- (internal/rpc/event/feedback.go). The row is the member's alone, so removing
-- their account deletes it (db/queries/buzz/removal.sql).
CREATE TABLE public.buzz_event_feedback (
    "eventId" character varying(255) NOT NULL,
    "userId" character varying(255) NOT NULL,
    rating integer NOT NULL,
    comment text,
    "createdAt" timestamp with time zone DEFAULT now() NOT NULL,
    "updatedAt" timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT "buzz_event_feedback_eventId_userId_pk" PRIMARY KEY ("eventId", "userId"),
    CONSTRAINT buzz_event_feedback_rating_check CHECK (rating BETWEEN 1 AND 5),
    CONSTRAINT buzz_event_feedback_comment_check CHECK (char_length(comment) <= 500),
    CONSTRAINT "buzz_event_feedback_eventId_buzz_event_id_fk" FOREIGN KEY ("eventId") REFERENCES public.buzz_event(id) ON DELETE CASCADE,
    CONSTRAINT "buzz_event_feedback_userId_buzz_user_id_fk" FOREIGN KEY ("userId") REFERENCES public.buzz_user(id) ON DELETE CASCADE
);

CREATE INDEX buzz_event_feedback_user_idx ON public.buzz_event_feedback USING btree ("userId");

-- +goose Down
DROP TABLE public.buzz_event_feedback;
