package world

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/script"
)

// slogLoggerBridge is the production default LoggerBridge impl. Emits
// one structured slog record per call under a child logger keyed
// component=world.report. NAI-73 closes NAI-72-D-LOGGER-BRIDGE by
// shipping this default; tests still bind recordingBridges via
// installRecordingBridges(s).
type slogLoggerBridge struct {
	log     *slog.Logger
	nodeID  int
	profile string
}

// NewSlogLoggerBridge wraps parent in a child logger keyed
// component=world.report. nodeID/profile are stamped on records whose
// TS message shapes carry world/profile (LoggerClient.ts:48-87).
func NewSlogLoggerBridge(parent *slog.Logger, nodeID int, profile string) LoggerBridge {
	return &slogLoggerBridge{
		log:     parent.With("component", compReport),
		nodeID:  nodeID,
		profile: profile,
	}
}

// NotifyPlayerReport emits a 'report' record. Mirrors TS
// World.notifyPlayerReport's loggerThread.postMessage call. rev-244
// re-shape: keyed by username + world + profile + timestamp instead of
// the 225 session uuid (LoggerClient.ts:48-67). Proto message shapes
// stay with the private sibling; this is the dev/debug slog seam only.
func (b *slogLoggerBridge) NotifyPlayerReport(p *Player, offender, reason string) {
	b.log.Info("player_report",
		"type", "report",
		"world", b.nodeID,
		"profile", b.profile,
		"username", p.username,
		"timestamp_ms", time.Now().UnixMilli(),
		"coord", coordgrid.PackCoord(p.level, p.x, p.z),
		"offender", offender,
		"reason", reason,
	)
}

// SubmitInputTracking emits an 'input_track' record. Mirrors TS
// World.submitInputTracking's loggerThread.postMessage call
// (World.ts:2343-2351). 244 re-shape: username + session_uuid + ALL blobs
// are emitted (225 sent only recordedBlobs[0]).
//
// Each blob carries Seq, Data (base64), and Coord — matching the TS
// InputTrackingBlob shape (InputTrackingBlob.ts:1-11). The blobs are
// emitted as a JSON-serialisable []any slice for slog structured output.
// Proto message shapes are owned by B5/private-sibling; this slog seam
// is adapted for 244 without touching .proto files.
//
// rev-244 B5: world/profile stamped per the 244 inputTrack envelope
// (LoggerClient.ts:76-86). The TS `timestamp` param is not modeled —
// goscape's seam has no caller-supplied timestamp (the slog record
// carries its own time); recorded with the B5 logger rows in docs/PORTING.md.
func (b *slogLoggerBridge) SubmitInputTracking(username, sessionUUID string, blobs []InputTrackingBlob) {
	blobsAny := make([]any, len(blobs))
	for i, bl := range blobs {
		blobsAny[i] = map[string]any{
			"seq":   bl.Seq,
			"data":  bl.Data,
			"coord": bl.Coord,
		}
	}
	b.log.Info("input_track",
		"type", "input_track",
		"world", b.nodeID,
		"profile", b.profile,
		"username", username,
		"session_uuid", sessionUUID,
		"blob_count", len(blobs),
		"blobs", blobsAny,
	)
}

// SubmitSessionLogs emits one structured slog record per entry. The
// per-tick batch shape is preserved by the call cadence (one
// SubmitSessionLogs call per tick); per-entry record emission is
// chosen for grep/filter friendliness — this is a dev/debug sink, not
// the production LoggerClient WS transport which would JSON-batch.
//
// rev-244 B3: account_id emitted alongside session (SessionLog.ts:2,
// World.ts:2252). Proto shape is unchanged (B5/private-sibling owns
// message shapes); this is the dev/debug slog seam adaptation only.
func (b *slogLoggerBridge) SubmitSessionLogs(logs []SessionLog) {
	for _, lg := range logs {
		b.log.Info("session_log",
			"type", "session_log",
			"account_id", lg.AccountID,
			"session", lg.SessionUUID,
			"timestamp_ms", lg.Timestamp,
			"coord", lg.Coord,
			"event_type", lg.EventType,
			"event", lg.Event,
		)
	}
}

// wealthItemJSON is TS WealthEventItem (WealthEvent.ts:1-5 @9aadcec4) as the
// logger serialises it.
type wealthItemJSON struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func wealthItemsJSON(items []script.WealthItem) string {
	out := make([]wealthItemJSON, len(items))
	for i, it := range items {
		out[i] = wealthItemJSON{ID: it.ID, Name: it.Name, Count: it.Count}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// SubmitWealthEvents emits one 'wealth_event' record per event, with the
// columns TS's logger writes to its wealth_event table (LoggerServer.ts:43-66
// @9aadcec4): timestamp, coord, event_type, account_id, account_session,
// account_items (JSON), account_value and, when the event has a
// counterparty, recipient_id, recipient_session, recipient_items (JSON) and
// recipient_value. world and profile are stamped as LoggerClient.wealthEvent
// stamps them (LoggerClient.ts:31-46). All eleven WealthEventType values
// pass through.
func (b *slogLoggerBridge) SubmitWealthEvents(events []WealthTransaction) {
	for _, ev := range events {
		attrs := []any{
			"type", "wealth_event",
			"world", b.nodeID,
			"profile", b.profile,
			"timestamp_ms", ev.Timestamp,
			"coord", ev.Coord,
			"event_type", ev.EventType,
			"account_id", ev.AccountID,
			"account_session", ev.AccountSession,
			"account_items", wealthItemsJSON(ev.AccountItems),
			"account_value", ev.AccountValue,
		}
		if ev.RecipientID != 0 {
			attrs = append(attrs, "recipient_id", ev.RecipientID)
		}
		if ev.RecipientSession != "" {
			attrs = append(attrs, "recipient_session", ev.RecipientSession)
		}
		if ev.RecipientItems != nil {
			attrs = append(attrs,
				"recipient_items", wealthItemsJSON(ev.RecipientItems),
				"recipient_value", ev.RecipientValue,
			)
		}
		b.log.Info("wealth_event", attrs...)
	}
}

// Compile-time interface satisfaction.
var _ LoggerBridge = (*slogLoggerBridge)(nil)
