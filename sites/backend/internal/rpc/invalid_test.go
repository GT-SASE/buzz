package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/emptypb"
)

// An error made by Invalid is what the failures interceptor lets through to the
// client, with the detail the facade reads: each violation's field path and
// message, and no field for one about the request as a whole.
func TestInvalidReachesTheClientAsViolations(t *testing.T) {
	h := connect.NewUnaryHandler("/test.v1.Invalid/Check",
		func(context.Context, *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
			return nil, Invalid(Violation{Field: "link_label", Message: "Too long."}, Violation{Message: "Both or neither."})
		},
		connect.WithInterceptors(failures(nil)))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/test.v1.Invalid/Check", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Type  string `json:"type"`
			Debug struct {
				Violations []struct {
					Field *struct {
						Elements []struct {
							FieldName string `json:"fieldName"`
						} `json:"elements"`
					} `json:"field"`
					Message string `json:"message"`
				} `json:"violations"`
			} `json:"debug"`
		} `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
	if rec.Code != http.StatusBadRequest || body.Code != "invalid_argument" {
		t.Fatalf("got %d %s, want 400 invalid_argument", rec.Code, rec.Body.String())
	}
	if !strings.Contains(body.Message, "Too long.") || !strings.Contains(body.Message, "Both or neither.") {
		t.Errorf("message %q does not carry the violations", body.Message)
	}
	if len(body.Details) != 1 || body.Details[0].Type != "buf.validate.Violations" {
		t.Fatalf("details = %+v, want one buf.validate.Violations", body.Details)
	}
	vs := body.Details[0].Debug.Violations
	if len(vs) != 2 || vs[0].Message != "Too long." || vs[1].Message != "Both or neither." {
		t.Fatalf("violations = %+v", vs)
	}
	if vs[0].Field == nil || len(vs[0].Field.Elements) != 1 || vs[0].Field.Elements[0].FieldName != "link_label" {
		t.Errorf("first violation's field = %+v, want link_label", vs[0].Field)
	}
	if vs[1].Field != nil {
		t.Errorf("second violation has a field %+v, want none", vs[1].Field)
	}
}

// Violations reads the violations back out of an error, for a test of a handler.
func TestInvalidDetailDecodes(t *testing.T) {
	err := Invalid(Violation{Field: "message", Message: "Enter a message."})
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument {
		t.Fatalf("got %v, want an invalid_argument connect error", err)
	}
	value, derr := ce.Details()[0].Value()
	if derr != nil {
		t.Fatal(derr)
	}
	vs, ok := value.(*validate.Violations)
	if !ok || len(vs.Violations) != 1 || vs.Violations[0].GetField().GetElements()[0].GetFieldName() != "message" {
		t.Errorf("detail = %v, want one violation of message", value)
	}
}
