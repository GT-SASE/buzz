// Package rpc serves the Connect services. A Mux hands every handler the same
// interceptors and refuses a service whose methods are not all guarded, so a
// method cannot be reached without passing the access check.
package rpc

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"connectrpc.com/validate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// Prefix is where the services sit. It is outside every prefix the public
// rewrites send to this service (/api/backend, the cron and Discord paths), so
// the platform never routes an outside request to an RPC.
const Prefix = "/rpc"

// PublicPrefix is where the anonymous mount sits, the one path outside the Next
// app's own that the public rewrites send here for an RPC (/api/public).
const PublicPrefix = "/api/public"

// maxReadBytes caps a request body. Vercel stops bodies at 4.5 MB first.
// publicMaxReadBytes caps one on the anonymous mount, whose requests are a few
// short fields at most and whose caller is nobody in particular.
const (
	maxReadBytes       = 5 << 20
	publicMaxReadBytes = 4 << 10
)

// Config wires a Mux to the rest of the server.
type Config struct {
	// Public makes this the anonymous mount, under PublicPrefix: it answers a
	// request with no internal secret and no session, serves only ACCESS_PUBLIC
	// methods, and refuses to register any other (the other Mux refuses to
	// register those in turn). Internal and Authenticate are ignored: nothing
	// the request carries says who it is from.
	Public bool
	// Internal says whether a request comes from the Next app. The Mux answers
	// one that does not before it reads the path or the body. Nil refuses every
	// request, so a Mux built without it serves no one.
	Internal func(http.Header) bool
	// Authenticate resolves the caller. Nil means every request is anonymous,
	// which the access interceptor refuses.
	Authenticate Authenticate
	// Log receives one JSON line per failed call.
	Log io.Writer
}

// Mux routes Connect requests to the registered services.
type Mux struct {
	mux      *http.ServeMux
	opts     []connect.HandlerOption
	files    *protoregistry.Files
	internal func(http.Header) bool
	log      io.Writer
	prefix   string
	public   bool
}

// NewMux returns an empty Mux. The interceptors run in this order: owing
// (outermost, so it marks the error the client sees), failures (so it sees every
// error), access, then protovalidate.
func NewMux(cfg Config) *Mux {
	m := &Mux{
		mux:      http.NewServeMux(),
		files:    protoregistry.GlobalFiles,
		internal: cfg.Internal,
		log:      cfg.Log,
		prefix:   Prefix,
	}
	readMax, access := maxReadBytes, requireAccess(cfg.Authenticate)
	if cfg.Public {
		m.internal, m.prefix, m.public = nil, PublicPrefix, true
		readMax, access = publicMaxReadBytes, requirePublic()
	}
	m.opts = []connect.HandlerOption{
		connect.WithReadMaxBytes(readMax),
		// No request compression. The cap above applies to the inflated
		// bytes, but connect-go inflates the rest of an oversized body
		// into io.Discard to report its size: a 4.5 MB gzip body would
		// cost gigabytes of CPU before any interceptor runs.
		connect.WithCompression("gzip", nil, nil),
		connect.WithInterceptors(
			owing(),
			failures(cfg.Log),
			access,
			validate.NewInterceptor(),
		),
	}
	return m
}

// Register mounts one service. newHandler is a generated NewXServiceHandler
// call that applies the options it is given. A closure that drops them mounts
// an unguarded service, which Register cannot see; TestRPCRefusesAnonymousCallers
// in cmd/server catches it. Register fails when any method of the service has
// no access option, so the server never starts with an unguarded one.
func (m *Mux) Register(newHandler func(...connect.HandlerOption) (string, http.Handler)) error {
	path, h := newHandler(m.opts...)
	name := protoreflect.FullName(strings.Trim(path, "/"))
	d, err := m.files.FindDescriptorByName(name)
	if err != nil {
		return fmt.Errorf("rpc: service %s: %w", name, err)
	}
	sd, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return fmt.Errorf("rpc: %s is not a service", name)
	}
	if err := errors.Join(checkAccess(sd), m.checkMount(sd)); err != nil {
		return err
	}
	m.mux.Handle(m.prefix+path, http.StripPrefix(m.prefix, h))
	return nil
}

// ServeHTTP answers a request that is not from the Next app with Unauthenticated
// before anything is routed or decoded, then hands the rest to the services. The
// anonymous mount has no such check: it serves public methods only.
func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !m.public && (m.internal == nil || !m.internal(r.Header)) {
		m.refuseOutsider(w, r)
		return
	}
	m.mux.ServeHTTP(w, r)
}

// outsiders writes the Connect error for any protocol a client may speak.
var outsiders = connect.NewErrorWriter()

// refuseOutsider answers 401 and logs one warn line, so a wrong or missing
// BACKEND_INTERNAL_SECRET shows up in the logs and not only in the caller's.
func (m *Mux) refuseOutsider(w http.ResponseWriter, r *http.Request) {
	err := Refuse(connect.CodeUnauthenticated, "Internal secret required.")
	logLine(m.log, errorLine{
		Level:   "warn",
		Event:   "rpc.error",
		Path:    strings.TrimPrefix(r.URL.Path, Prefix+"/"),
		Code:    connect.CodeUnauthenticated.String(),
		Message: "internal secret missing or wrong",
	})
	_ = outsiders.Write(w, r, err)
}

// accessOf reads the access option of a method.
func accessOf(md protoreflect.MethodDescriptor) buzzv1.Access {
	a, _ := proto.GetExtension(md.Options(), buzzv1.E_Access).(buzzv1.Access)
	return a
}

// checkMount reports every method of sd that does not belong on this Mux: a
// public method on the secret-gated one, where no role reaches it, or any other
// on the anonymous one, where it would answer a caller nobody has identified.
func (m *Mux) checkMount(sd protoreflect.ServiceDescriptor) error {
	var errs []error
	for i := range sd.Methods().Len() {
		md := sd.Methods().Get(i)
		if isPublic := accessOf(md) == buzzv1.Access_ACCESS_PUBLIC; isPublic != m.public {
			errs = append(errs, fmt.Errorf("rpc: %s is %s and cannot be mounted under %s", md.FullName(), accessOf(md), m.prefix))
		}
	}
	return errors.Join(errs...)
}

// checkAccess reports every method of sd that has no access option. Streaming
// methods are refused too: the interceptors only wrap unary calls.
func checkAccess(sd protoreflect.ServiceDescriptor) error {
	var errs []error
	for i := range sd.Methods().Len() {
		md := sd.Methods().Get(i)
		switch {
		case md.IsStreamingClient() || md.IsStreamingServer():
			errs = append(errs, fmt.Errorf("rpc: %s is streaming; only unary methods are guarded", md.FullName()))
		case accessOf(md) == buzzv1.Access_ACCESS_UNSPECIFIED:
			errs = append(errs, fmt.Errorf("rpc: %s has no access option", md.FullName()))
		}
	}
	return errors.Join(errs...)
}
