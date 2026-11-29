package committee

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	buzzv1 "github.com/GT-SASE/buzz/sites/backend/internal/gen/buzz/v1"
)

// The tRPC procedures return the row flat, so the responses repeat the fields
// of the message they are built from, and fill copies them by name. A field
// added to one and not the other would make fill panic, or leave a column out
// of an answer; this fails first.
func TestFlatResponsesHaveEveryField(t *testing.T) {
	from := func(src proto.Message, into ...proto.Message) {
		t.Helper()
		sd := src.ProtoReflect().Descriptor()
		for _, dst := range into {
			dd := dst.ProtoReflect().Descriptor()
			for i := range sd.Fields().Len() {
				f := sd.Fields().Get(i)
				g := dd.Fields().ByName(f.Name())
				switch {
				case g == nil:
					t.Errorf("%s has no field %s of %s", dd.Name(), f.Name(), sd.Name())
				case g.Kind() != f.Kind() || g.IsList() != f.IsList() || g.HasPresence() != f.HasPresence():
					t.Errorf("%s.%s is %v, %s.%s is %v", dd.Name(), g.Name(), g.Kind(), sd.Name(), f.Name(), f.Kind())
				case f.Message() != nil && (g.Message() == nil || g.Message().FullName() != f.Message().FullName()):
					t.Errorf("%s.%s has another message type than %s.%s", dd.Name(), g.Name(), sd.Name(), f.Name())
				case f.Enum() != nil && (g.Enum() == nil || g.Enum().FullName() != f.Enum().FullName()):
					t.Errorf("%s.%s has another enum type than %s.%s", dd.Name(), g.Name(), sd.Name(), f.Name())
				}
			}
		}
	}
	from(&buzzv1.CommitteeApplication{},
		&buzzv1.CommitteeServiceSubmitResponse{},
		&buzzv1.CommitteeServiceWithdrawResponse{},
		&buzzv1.CommitteeServiceSetStatusResponse{},
		&buzzv1.CommitteeServiceSetNotesResponse{},
		&buzzv1.CommitteeApplicationRow{},
		&buzzv1.CommitteeServiceByIdResponse{},
	)
	from(&buzzv1.CommitteeApplicationRow{}, &buzzv1.CommitteeServiceByIdResponse{})
	from(&buzzv1.CommitteeServiceOpenCycleResponse{},
		&buzzv1.CommitteeServiceSetCycleClosesResponse{},
		&buzzv1.CommitteeServiceSetCycleCommitteesResponse{},
	)
}

// No field of CommitteeApplication, the message a member reads, is the notes.
func TestMemberMessagesCarryNoOfficerNotes(t *testing.T) {
	for _, m := range []proto.Message{
		&buzzv1.CommitteeApplication{},
		&buzzv1.CommitteeServiceMineResponse{},
		&buzzv1.CommitteeServiceSubmitResponse{},
		&buzzv1.CommitteeServiceWithdrawResponse{},
	} {
		fields := m.ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			if fields.Get(i).Name() == protoreflect.Name("officer_notes") {
				t.Errorf("%s has officer_notes", m.ProtoReflect().Descriptor().Name())
			}
		}
	}
}
