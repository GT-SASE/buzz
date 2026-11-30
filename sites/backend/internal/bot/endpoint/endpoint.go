// Package endpoint serves the Discord bot's two internal routes, which the TypeScript
// front forwards to while the bot moves to Go (docs/go-backend.md, "The bot's
// endpoint"). Neither is a public path: both answer only a caller that holds the
// internal secret, and the platform's public rewrites must never reach them.
//
//	POST /internal/discord/interactions   the signed request Discord sent
//	POST /internal/discord/deferred       what an earlier answer said was deferred
//
// The front has already checked the signature, and this package checks it again, over
// the same bytes, so a request that arrives with the internal secret but with no valid
// signature is refused, as is one whose timestamp is more than five minutes off. The
// guild and application checks run here too. Nothing about the request is logged: its
// body and its token let their holder reply as the bot.
//
// ports: sites/discord-bot/src/http/interactions.ts.
package endpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/GT-SASE/buzz/sites/backend/internal/bot/discord"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/handlers"
	"github.com/GT-SASE/buzz/sites/backend/internal/bot/lib"
)

// Paths are where the two routes sit.
const (
	InteractionsPath = "/internal/discord/interactions"
	DeferredPath     = "/internal/discord/deferred"
)

// DeferredDeadline bounds the work after the acknowledgement. The function limit is
// 60 seconds, so this leaves room to answer.
const DeferredDeadline = 55 * time.Second

// maxSealedBytes bounds a deferred request: a signed body of at most
// discord.MaxBodyBytes, sealed and written as text.
const maxSealedBytes = 2 * discord.MaxBodyBytes

// Interactions is the router the endpoint serves. *handlers.Router is one.
type Interactions interface {
	Handle(ctx context.Context, payload discord.GuildInteraction, verified discord.VerifiedInteraction, deps handlers.Dependencies) (handlers.Outcome, error)
	Finish(ctx context.Context, payload discord.GuildInteraction, verified discord.VerifiedInteraction, deps handlers.Dependencies)
}

// Config wires the endpoint to the rest of the server.
type Config struct {
	Router Interactions
	Deps   handlers.Dependencies
	// Internal says whether a request comes from the Next app, as rpc.Config.Internal
	// does. Nil refuses every request, so an endpoint built without it serves no one.
	Internal func(http.Header) bool
	// Secret is BACKEND_INTERNAL_SECRET, from which the key that seals a deferred
	// request is made. Whether it is long enough is Internal's to decide: built from
	// the same secret, it refuses every request when the secret is too short.
	Secret string
	// Log receives a line for a request that failed on a setting, never one of its
	// content. Nil means slog.Default.
	Log *slog.Logger
	// Now is the clock the signature's timestamp is judged by. Nil means time.Now.
	Now func() time.Time
}

type endpoint struct {
	cfg    Config
	sealer *sealer
	log    *slog.Logger
}

// New returns the two routes, as a handler for InteractionsPath and DeferredPath.
func New(cfg Config) (http.Handler, error) {
	sealed, err := newSealer(cfg.Secret)
	if err != nil {
		return nil, fmt.Errorf("endpoint: %w", err)
	}
	e := &endpoint{cfg: cfg, sealer: sealed, log: cfg.Log}
	if e.log == nil {
		e.log = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+InteractionsPath, e.interactions)
	mux.HandleFunc("POST "+DeferredPath, e.deferred)
	// The secret is checked before anything is routed or read.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.cfg.Internal == nil || !e.cfg.Internal(r.Header) {
			http.Error(w, "internal secret required", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func (e *endpoint) nowMs() int64 {
	if e.cfg.Now != nil {
		return e.cfg.Now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

func invalidSignature(w http.ResponseWriter) {
	http.Error(w, "invalid request signature", http.StatusUnauthorized)
}

// failed writes the one answer to a failure of ours, and logs only what is safe: a
// ConfigError names the setting and never holds its value, and any other error is
// recorded by its type, because it could quote request data.
func (e *endpoint) failed(w http.ResponseWriter, err error) {
	if cfgErr := (*lib.ConfigError)(nil); errors.As(err, &cfgErr) {
		e.log.Error("interaction failed", "detail", cfgErr.Error())
	} else {
		e.log.Error("interaction failed", "detail", fmt.Sprintf("%T", err))
	}
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// verify checks the signature and the timestamp, and that the body is JSON. It needs
// only the public key. ok is false when it answered the request.
func (e *endpoint) verify(w http.ResponseWriter, request signedRequest) (discord.SignedPayload, bool) {
	publicKey, err := lib.GetDiscordPublicKey()
	if err != nil {
		e.failed(w, err)
		return discord.SignedPayload{}, false
	}
	signed, ok := discord.VerifySignedRequest(discord.SignedRequest{
		Body: request.body, Signature: request.signature, Timestamp: request.timestamp,
	}, publicKey, e.nowMs())
	if !ok {
		invalidSignature(w)
		return discord.SignedPayload{}, false
	}
	if signed.Payload() == nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return discord.SignedPayload{}, false
	}
	return signed, true
}

// admit is what makes a signed payload an interaction of ours: for this application,
// from a member inside an allowed server. ok is false when it answered the request.
func (e *endpoint) admit(w http.ResponseWriter, signed discord.SignedPayload) (discord.GuildInteraction, discord.VerifiedInteraction, bool) {
	appID, err := lib.GetDiscordAppID()
	if err != nil {
		e.failed(w, err)
		return discord.GuildInteraction{}, discord.VerifiedInteraction{}, false
	}
	guilds, err := lib.GetAllowedGuildIDs()
	if err != nil {
		e.failed(w, err)
		return discord.GuildInteraction{}, discord.VerifiedInteraction{}, false
	}
	interaction, ok := discord.ParseAllowedGuildInteraction(signed.Payload(), discord.GuildAccessPolicy{ApplicationID: appID, AllowedGuildIDs: guilds})
	verified, verifiedOK := discord.VerifiedInteractionFrom(signed)
	if !ok || !verifiedOK {
		http.Error(w, "forbidden", http.StatusForbidden)
		return discord.GuildInteraction{}, discord.VerifiedInteraction{}, false
	}
	return interaction, verified, true
}

// answer is what /internal/discord/interactions says. Reply is the exact JSON for
// Discord. Deferred, when set, is what to hand to /internal/discord/deferred, unread.
type answer struct {
	Reply    json.RawMessage `json:"reply"`
	Deferred string          `json:"deferred,omitempty"`
}

func writeAnswer(w http.ResponseWriter, a answer) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a)
}

func (e *endpoint) interactions(w http.ResponseWriter, r *http.Request) {
	// Everything up to the signature check runs for anyone who holds the secret, so
	// refuse what can be refused before reading the body.
	signature, timestamp := r.Header.Get("x-signature-ed25519"), r.Header.Get("x-signature-timestamp")
	if !discord.HasWellFormedSignatureHeaders(signature, timestamp) {
		invalidSignature(w)
		return
	}
	// More than one Content-Length joins into text that is not a number, and is refused.
	lengths := r.Header.Values("Content-Length")
	if !lib.IsDeclaredLengthWithin(strings.Join(lengths, ", "), len(lengths) > 0, discord.MaxBodyBytes) {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	body, withinLimit, err := lib.ReadBodyWithin(r.Body, discord.MaxBodyBytes)
	if err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if !withinLimit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	request := signedRequest{signature: signature, timestamp: timestamp, body: body}

	signed, ok := e.verify(w, request)
	if !ok {
		return
	}
	if discord.IsPingInteraction(signed.Payload()) {
		reply, err := discord.SerializeDirectResponse(discord.Pong())
		if err != nil {
			e.failed(w, err)
			return
		}
		writeAnswer(w, answer{Reply: reply})
		return
	}
	interaction, verified, ok := e.admit(w, signed)
	if !ok {
		return
	}

	outcome, err := e.cfg.Router.Handle(r.Context(), interaction, verified, e.cfg.Deps)
	if err != nil {
		e.failed(w, err)
		return
	}
	// The one way a body reaches Discord from here. No managed channel check runs on
	// this path, so it takes only bodies that cannot post anything others can see.
	reply, err := discord.SerializeDirectResponse(outcome.Reply)
	if err != nil {
		e.failed(w, err)
		return
	}
	a := answer{Reply: reply}
	if outcome.Deferred {
		if a.Deferred, err = e.sealer.seal(request); err != nil {
			e.failed(w, err)
			return
		}
	}
	writeAnswer(w, a)
}

func (e *endpoint) deferred(w http.ResponseWriter, r *http.Request) {
	sealedText, withinLimit, err := lib.ReadBodyWithin(r.Body, maxSealedBytes)
	if err != nil || !withinLimit {
		http.Error(w, "invalid deferred request", http.StatusBadRequest)
		return
	}
	request, err := e.sealer.open(string(bytes.TrimSpace(sealedText)))
	if err != nil {
		http.Error(w, "invalid deferred request", http.StatusBadRequest)
		return
	}
	// Checked again from the signature: a sealed request is only as good as the five
	// minutes its signature stays fresh.
	signed, ok := e.verify(w, request)
	if !ok {
		return
	}
	interaction, verified, ok := e.admit(w, signed)
	if !ok {
		return
	}
	// The caller going away must not leave a claimed interaction with no reply.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), DeferredDeadline)
	defer cancel()
	e.cfg.Router.Finish(ctx, interaction, verified, e.cfg.Deps)
	w.WriteHeader(http.StatusNoContent)
}
