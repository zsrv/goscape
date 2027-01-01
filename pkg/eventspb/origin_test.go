package eventspb_test

import (
	"testing"

	"github.com/zsrv/goscape/pkg/eventspb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// envelopeField pins one top-level (non-payload) envelope field.
type envelopeField struct {
	number protoreflect.FieldNumber
	name   protoreflect.Name
	kind   protoreflect.Kind
}

// TestEnvelopeTopLevelFields pins the number, name and kind of every
// envelope field below the payload oneof (tags 100+). These numbers are
// wire contract: renumbering or retyping one breaks every consumer, and
// dropping one silently turns into an unknown field.
func TestEnvelopeTopLevelFields(t *testing.T) {
	tests := []struct {
		name   string
		msg    proto.Message
		fields []envelopeField
	}{
		{
			// The auth envelope alone names the portal account that owns
			// the character (tag 8): the login service is where a
			// character is tied to its owner, and the other topics join
			// on account_id.
			name: "AuthEnvelope",
			msg:  &eventspb.AuthEnvelope{},
			fields: []envelopeField{
				{1, "schema_version", protoreflect.Uint32Kind},
				{2, "event_id", protoreflect.StringKind},
				{3, "ts", protoreflect.MessageKind},
				{4, "account_id", protoreflect.Int64Kind},
				{5, "world_id", protoreflect.Int32Kind},
				{6, "revision", protoreflect.Uint32Kind},
				{7, "profile", protoreflect.StringKind},
				{8, "portal_account_id", protoreflect.Int64Kind},
			},
		},
		{
			name: "PlayerInputEnvelope",
			msg:  &eventspb.PlayerInputEnvelope{},
			fields: []envelopeField{
				{1, "schema_version", protoreflect.Uint32Kind},
				{2, "event_id", protoreflect.StringKind},
				{3, "ts", protoreflect.MessageKind},
				{4, "account_id", protoreflect.Int64Kind},
				{5, "world_id", protoreflect.Int32Kind},
				{6, "revision", protoreflect.Uint32Kind},
				{7, "profile", protoreflect.StringKind},
			},
		},
		{
			name: "WealthEnvelope",
			msg:  &eventspb.WealthEnvelope{},
			fields: []envelopeField{
				{1, "schema_version", protoreflect.Uint32Kind},
				{2, "event_id", protoreflect.StringKind},
				{3, "ts", protoreflect.MessageKind},
				{4, "account_id", protoreflect.Int64Kind},
				{5, "world_id", protoreflect.Int32Kind},
				{6, "revision", protoreflect.Uint32Kind},
				{7, "profile", protoreflect.StringKind},
			},
		},
		{
			name: "WorldEnvelope",
			msg:  &eventspb.WorldEnvelope{},
			fields: []envelopeField{
				{1, "schema_version", protoreflect.Uint32Kind},
				{2, "event_id", protoreflect.StringKind},
				{3, "ts", protoreflect.MessageKind},
				{4, "world_id", protoreflect.Int32Kind},
				{5, "account_id", protoreflect.Int64Kind},
				{6, "revision", protoreflect.Uint32Kind},
				{7, "profile", protoreflect.StringKind},
			},
		},
		{
			// ReplayEnvelope already carried revision on tag 5, so it
			// gains only profile, on tag 6. Tag 7 stays unused here.
			name: "ReplayEnvelope",
			msg:  &eventspb.ReplayEnvelope{},
			fields: []envelopeField{
				{1, "schema_version", protoreflect.Uint32Kind},
				{2, "event_id", protoreflect.StringKind},
				{3, "ts", protoreflect.MessageKind},
				{4, "world_id", protoreflect.Int32Kind},
				{5, "revision", protoreflect.Uint32Kind},
				{6, "profile", protoreflect.StringKind},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			desc := tt.msg.ProtoReflect().Descriptor()
			fields := desc.Fields()

			var got []envelopeField
			for i := range fields.Len() {
				f := fields.Get(i)
				if f.Number() >= 100 {
					continue // payload oneof variant
				}
				got = append(got, envelopeField{f.Number(), f.Name(), f.Kind()})
			}

			if len(got) != len(tt.fields) {
				t.Fatalf("top-level field count = %d (%v), want %d (%v)", len(got), got, len(tt.fields), tt.fields)
			}
			for i, want := range tt.fields {
				if got[i] != want {
					t.Errorf("field[%d] = %+v, want %+v", i, got[i], want)
				}
			}
		})
	}
}
