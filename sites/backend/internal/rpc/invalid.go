package rpc

import (
	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
)

// Violation is one thing wrong with a request. Field is the proto name of the
// field (link_label), or empty when the problem is the request as a whole, such
// as two fields that disagree. Message is written for the member.
type Violation struct{ Field, Message string }

// Invalid is the error protovalidate would have written for these violations,
// for a rule the schema cannot say: InvalidArgument with a buf.validate.Violations
// detail. The client reads it the same way, so the facade turns it into the
// ZodError the TypeScript procedure threw, and a message in it reaches the
// member as written.
func Invalid(violations ...Violation) *connect.Error {
	verr := &protovalidate.ValidationError{}
	for _, v := range violations {
		pv := &validate.Violation{Message: proto.String(v.Message)}
		if v.Field != "" {
			pv.Field = &validate.FieldPath{Elements: []*validate.FieldPathElement{{FieldName: proto.String(v.Field)}}}
		}
		verr.Violations = append(verr.Violations, &protovalidate.Violation{Proto: pv})
	}
	err := connect.NewError(connect.CodeInvalidArgument, verr)
	if detail, derr := connect.NewErrorDetail(verr.ToProto()); derr == nil {
		err.AddDetail(detail)
	}
	return err
}
