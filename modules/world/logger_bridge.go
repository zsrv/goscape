package world

import (
	"encoding/base64"
	"encoding/json"
	"log/slog"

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
// component=world.report. nodeID and profile are stamped on the
// wealth_event record, as TS LoggerClient.wealthEvent stamps world and
// profile on its message (LoggerClient.ts:26-41 @e1dea19f).
func NewSlogLoggerBridge(parent *slog.Logger, nodeID int, profile string) *slogLoggerBridge {
	return &slogLoggerBridge{log: parent.With("component", compReport), nodeID: nodeID, profile: profile}
}

// NotifyPlayerReport emits a 'report' record. Mirrors TS
// World.notifyPlayerReport's loggerThread.postMessage call (World.ts:2305).
func (b *slogLoggerBridge) NotifyPlayerReport(p *Player, offender, reason string) {
	b.log.Info("player_report",
		"type", "report",
		"session", p.session,
		"coord", coordgrid.PackCoord(p.level, p.x, p.z),
		"offender", offender,
		"reason", reason,
	)
}

// SubmitInputTracking emits an 'input_track' record. Mirrors TS
// World.submitInputTracking's loggerThread.postMessage call (World.ts:2315).
// blob is base64-encoded for log readability and to match TS
// Buffer.from(buf).toString('base64') (World.ts:2319).
func (b *slogLoggerBridge) SubmitInputTracking(p *Player, blob []byte) {
	b.log.Info("input_track",
		"type", "input_track",
		"session", p.session,
		"blob_len", len(blob),
		"blob_b64", base64.StdEncoding.EncodeToString(blob),
	)
}

// SubmitSessionLogs emits one structured slog record per entry. The
// per-tick batch shape is preserved by the call cadence (one
// SubmitSessionLogs call per tick); per-entry record emission is
// chosen for grep/filter friendliness — this is a dev/debug sink, not
// the production LoggerClient WS transport which would JSON-batch.
func (b *slogLoggerBridge) SubmitSessionLogs(logs []SessionLog) {
	for _, lg := range logs {
		b.log.Info("session_log",
			"type", "session_log",
			"session", lg.SessionUUID,
			"timestamp_ms", lg.Timestamp,
			"coord", lg.Coord,
			"event_type", lg.EventType,
			"event", lg.Event,
		)
	}
}

// wealthItemJSON is TS WealthEventItem (WealthEvent.ts:1-5 @e1dea19f) as the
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
// columns TS's logger writes to session_wealth (LoggerServer.ts:38-56
// @e1dea19f): session_uuid, timestamp, coord, event_type, account_items
// (JSON), account_value and, when the event has a counterparty,
// recipient_session, recipient_items (JSON) and recipient_value. world and
// profile are stamped as LoggerClient.wealthEvent stamps them
// (LoggerClient.ts:26-41). All eleven WealthEventType values pass through.
func (b *slogLoggerBridge) SubmitWealthEvents(events []WealthTransaction) {
	for _, ev := range events {
		attrs := []any{
			"type", "wealth_event",
			"world", b.nodeID,
			"profile", b.profile,
			"session_uuid", ev.SessionUUID,
			"timestamp_ms", ev.Timestamp,
			"coord", ev.Coord,
			"event_type", ev.EventType,
			"account_items", wealthItemsJSON(ev.AccountItems),
			"account_value", ev.AccountValue,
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
