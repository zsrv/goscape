package login

import (
	"testing"
	"uuid"

	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// One login service serves worlds of several revisions and profiles, so a login
// event says which of them it came from as the request says it.
func TestPlayerLogin_EventSaysWhereFrom(t *testing.T) {
	cap := &captureEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)

	h, _ := newTestHandler(t)
	session := uuid.New().String()
	if _, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: session, NodeId: 7, Profile: "beta", Revision: 254, NodeMembers: true,
		Username: "originuser", Password: "hunter2", Uid: 42, RemoteAddress: "192.168.1.1:12345",
	}); err != nil {
		t.Fatalf("PlayerLogin: %v", err)
	}
	if len(cap.envelopes) != 1 {
		t.Fatalf("emitted %d envelopes, want 1", len(cap.envelopes))
	}
	env := cap.envelopes[0]
	if env.WorldId != 7 || env.Revision != 254 || env.Profile != "beta" {
		t.Errorf("from world %d, revision %d, profile %q; want 7, 254, beta", env.WorldId, env.Revision, env.Profile)
	}
	if got := env.GetLogin(); got.GetSessionUuid() != session || got.GetIp() != "192.168.1.1" || got.GetUid() != 42 {
		t.Errorf("login %v, want session %s", got, session)
	}
}
