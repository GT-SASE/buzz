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

// maxReadBytes caps a request body. Vercel stops bodies at 4.5 MB first.
const maxReadBytes = 5 << 20

// Config wires a Mux to the rest of the server.
type Config struct {
	// Authenticate resolves the caller. Nil means every request is anonymous,
	// which the access interceptor refuses.
	Authenticate Authenticate
	// Log receives one JSON line per failed call.
	Log io.Writer
}

// Mux routes Connect requests to the registered services.
type Mux struct {
	mux   *http.ServeMux
	opts  []connect.HandlerOption
	files *protoregistry.Files
}

// NewMux returns an empty Mux. The interceptors run in this order: failures
// (outermost, so it sees every error), access, then protovalidate.
func NewMux(cfg Config) *Mux {
	return &Mux{
		mux:   http.NewServeMux(),
		files: protoregistry.GlobalFiles,
		opts: []connect.HandlerOption{
			connect.WithReadMaxBytes(maxReadBytes),
			// No request compression. The cap above applies to the inflated
			// bytes, but connect-go inflates the rest of an oversized body
			// into io.Discard to report its size: a 4.5 MB gzip body would
			// cost gigabytes of CPU before any interceptor runs.
			connect.WithCompression("gzip", nil, nil),
			connect.WithInterceptors(
				failures(cfg.Log),
				requireAccess(cfg.Authenticate),
				validate.NewInterceptor(),
			),
		},
	}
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
	if err := checkAccess(sd); err != nil {
		return err
	}
	m.mux.Handle(Prefix+path, http.StripPrefix(Prefix, h))
	return nil
}

func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) { m.mux.ServeHTTP(w, r) }

// accessOf reads the access option of a method.
func accessOf(md protoreflect.MethodDescriptor) buzzv1.Access {
	a, _ := proto.GetExtension(md.Options(), buzzv1.E_Access).(buzzv1.Access)
	return a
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
