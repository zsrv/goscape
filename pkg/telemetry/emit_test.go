package telemetry_test

import (
	"bytes"
	"testing"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/shipper"
	"github.com/zsrv/goscape/pkg/telemetry"
)

func TestGet_DefaultsToNoop(t *testing.T) {
	telemetry.Reset()
	e := telemetry.Get()
	if e == nil {
		t.Fatal("Get() returned nil")
	}
	e.EmitAuth(&eventspb.AuthEnvelope{AccountId: 1})
}

func TestSetGetRoundTrip(t *testing.T) {
	telemetry.Reset()
	rec := &recorderEmitter{}
	telemetry.Set(rec)
	defer telemetry.Reset()

	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{AccountId: 99})
	if rec.authCount != 1 {
		t.Errorf("authCount = %d, want 1", rec.authCount)
	}
}

type recorderEmitter struct{ authCount int }

func (r *recorderEmitter) EmitAuth(*eventspb.AuthEnvelope)               { r.authCount++ }
func (r *recorderEmitter) EmitWorld(*eventspb.WorldEnvelope)             {}
func (r *recorderEmitter) EmitPlayerInput(*eventspb.PlayerInputEnvelope) {}
func (r *recorderEmitter) EmitWealth(*eventspb.WealthEnvelope)           {}

// The events of a character go to one partition, in order; those of a world
// are spread; what is about nobody goes anywhere.
func TestEmitter_Keys(t *testing.T) {
	buf := shipper.NewBuffer(16)
	e := telemetry.NewEmitter(buf)
	for _, account := range []int64{7, 8} {
		e.EmitAuth(&eventspb.AuthEnvelope{AccountId: account, WorldId: 1})
		e.EmitWorld(&eventspb.WorldEnvelope{AccountId: account, WorldId: 1})
		e.EmitPlayerInput(&eventspb.PlayerInputEnvelope{AccountId: account, WorldId: 1})
		e.EmitWealth(&eventspb.WealthEnvelope{AccountId: account, WorldId: 1})
	}
	e.EmitWorld(&eventspb.WorldEnvelope{WorldId: 1})
	recs := buf.PopBatch(16)
	if len(recs) != 9 || recs[8].Key != nil {
		t.Fatalf("%d records, the last with the key %x", len(recs), recs[len(recs)-1].Key)
	}
	for i, r := range recs[:8] {
		if want := recs[i/4*4].Key; len(r.Key) != 8 || !bytes.Equal(r.Key, want) || bytes.Equal(r.Key, recs[(i+4)%8].Key) {
			t.Errorf("%s: key %x, want %x", r.Topic, r.Key, want)
		}
	}
}

func TestEnabled(t *testing.T) {
	if telemetry.Enabled() {
		t.Error("with nobody to take events")
	}
	t.Cleanup(telemetry.Reset)
	telemetry.Set(telemetry.NewEmitter(shipper.NewBuffer(1)))
	if !telemetry.Enabled() {
		t.Error("with an emitter")
	}
}
