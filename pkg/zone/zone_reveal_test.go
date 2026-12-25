package zone

import (
	"testing"

	"github.com/zsrv/goscape/pkg/entity"
)

// TestRevealObj_EventCarriesTheOriginalReceiver pins TS Zone.revealObj
// (Zone.ts:339-346 @1d25566c): the OBJ_REVEAL event is queued with the
// receiver the obj had BEFORE it went public. UpdatedThisTick
// (Zone.ts:141-143) then tells the full replay to skip the obj for everyone
// but that receiver, whose client ignores the reveal and so needs the replay.
func TestRevealObj_EventCarriesTheOriginalReceiver(t *testing.T) {
	const owner, other = 4242, 9999
	z := NewZoneMap().Get(0, 3200, 3200)
	obj := entity.NewObj(0, 3200, 3200, entity.LifecycleDespawn, 995, 10)
	obj.ReceiverID = owner
	obj.Reveal = 1

	z.RevealObj(obj, 7)

	if obj.ReceiverID != PublicReceiver {
		t.Errorf("obj.ReceiverID after reveal: got %d, want public", obj.ReceiverID)
	}
	if !z.UpdatedThisTick(obj, other) {
		t.Error("UpdatedThisTick(another player): got false, want true — they get the obj from the shared OBJ_REVEAL")
	}
	if z.UpdatedThisTick(obj, owner) {
		t.Error("UpdatedThisTick(original receiver): got true, want false — their client ignores the reveal, the replay must send the obj")
	}
}
