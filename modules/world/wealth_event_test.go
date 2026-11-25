package world

import (
	"bytes"
	"cmp"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/script"
)

// wealthLine renders a transaction for comparison:
//
//	t<type> <account_id>/<account_session> c<coord> v<account_value> [<id>x<count>,...]
//
// followed, when there is a counterparty, by
// ` r=<recipient_id>/<recipient_session> [items] rv<value>`.
func wealthLine(ev WealthTransaction) string {
	items := func(list []script.WealthItem) string {
		parts := make([]string, len(list))
		for i, it := range list {
			parts[i] = fmt.Sprintf("%dx%d", it.ID, it.Count)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	out := fmt.Sprintf("t%d %d/%s c%d v%d %s", ev.EventType, ev.AccountID, ev.AccountSession, ev.Coord, ev.AccountValue, items(ev.AccountItems))
	if ev.RecipientID != 0 {
		out += fmt.Sprintf(" r=%d/%s %s rv%d", ev.RecipientID, ev.RecipientSession, items(ev.RecipientItems), ev.RecipientValue)
	}
	return out
}

func wealthLines(events []WealthTransaction) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = wealthLine(ev)
	}
	return out
}

// TestAddWealthEvent_FilterGroupFlush drives TS World.addWealthEvent
// (World.ts:2262-2292 @9aadcec4) and the end-of-cycle flush
// (World.ts:472-485) through one scenario covering the minimum-value filter
// on drops and pickups, the three grouped types and each field of the group
// key — which at this pin holds the two ACCOUNT IDS, not the sessions, so an
// event whose session string differs still merges. The expected batch is
// what the two TS blocks, extracted verbatim from this pin, produced under
// bun for the same sequence of events.
func TestAddWealthEvent_FilterGroupFlush(t *testing.T) {
	s := newTestServer(t)
	rec := installRecordingBridges(s)
	s.cfg.NodeMinimumWealthValueEvent = 10 // TS default (Environment.ts:43, NODE_MINIMUM_WEALTH_VALUE_EVENT)
	s.currentTick = 100

	type opt struct {
		coord    int
		id       int64
		session  string
		rid      int64
		rsession string
		ritems   [][2]int
		rvalue   int
	}
	itemsOf := func(pairs [][2]int) []script.WealthItem {
		out := make([]script.WealthItem, len(pairs))
		for i, p := range pairs {
			out[i] = script.WealthItem{ID: p[0], Name: fmt.Sprintf("o%d", p[0]), Count: p[1]}
		}
		return out
	}
	add := func(eventType, value int, items [][2]int, o opt) {
		evt := script.WealthEvent{
			EventType:      eventType,
			AccountItems:   itemsOf(items),
			AccountValue:   value,
			AccountID:      cmp.Or(o.id, 1),
			AccountSession: cmp.Or(o.session, "a"),
		}
		if o.rid != 0 {
			evt.RecipientID = o.rid
			evt.RecipientSession = cmp.Or(o.rsession, fmt.Sprintf("s%d", o.rid))
			evt.RecipientItems = itemsOf(o.ritems)
			evt.RecipientValue = o.rvalue
		}
		s.addWealthEvent(cmp.Or(o.coord, 7), evt)
	}
	const (
		trade, pvp, death, drop, pickup, shopBuy, partyRoom = script.WealthEventTypeTrade, script.WealthEventTypePVP,
			script.WealthEventTypeDeath, script.WealthEventTypeDrop, script.WealthEventTypePickup,
			script.WealthEventTypeShopBuy, script.WealthEventTypePartyRoom
	)

	add(drop, 9, [][2]int{{1, 1}}, opt{})                                                                // below the minimum: filtered
	add(drop, -9, [][2]int{{1, 1}}, opt{})                                                               // |value| below the minimum: filtered
	add(drop, 10, [][2]int{{2, 1}}, opt{})                                                               // at the minimum: kept
	add(pickup, -10, [][2]int{{3, 1}}, opt{})                                                            // kept
	add(death, 5, [][2]int{{4, 1}}, opt{})                                                               // small, but deaths are not filtered; opens a group
	add(pvp, 100, [][2]int{{5, 1}}, opt{rid: 2, ritems: [][2]int{{9, 9}}, rvalue: 1})                    // opens a pvp group
	add(trade, 3, [][2]int{{6, 2}}, opt{rid: 2, ritems: [][2]int{{7, 1}}, rvalue: 4})                    // ungrouped
	add(death, 7, [][2]int{{8, 2}}, opt{})                                                               // merges into the death group
	add(pvp, 50, [][2]int{{10, 1}}, opt{rid: 2, ritems: [][2]int{{11, 1}}, rvalue: 2})                   // merges; recipient side is NOT merged
	add(pvp, 60, [][2]int{{12, 1}}, opt{rid: 3})                                                         // other counterparty: new group
	add(death, 1, [][2]int{{13, 1}}, opt{coord: 8})                                                      // other tile: new group
	add(death, 2, [][2]int{{14, 1}}, opt{id: 26, session: "z"})                                          // other account: new group
	add(partyRoom, 2, [][2]int{{15, 1}}, opt{})                                                          // grouped
	add(partyRoom, 3, [][2]int{{16, 1}}, opt{})                                                          //
	add(shopBuy, 1, [][2]int{{17, 1}}, opt{})                                                            // small, ungrouped, not a filtered type
	add(death, 6, [][2]int{{19, 1}}, opt{session: "disconnected"})                                       // same account, other session: MERGES at this pin
	add(pvp, 5, [][2]int{{20, 1}}, opt{rid: 2, rsession: "other", ritems: [][2]int{{21, 1}}, rvalue: 3}) // same recipient id, other session: merges
	s.currentTick = 101
	add(death, 4, [][2]int{{18, 1}}, opt{}) // same key but a later tick: new group

	s.processWealthEvents()

	want := []string{
		// ungrouped, in the order raised
		"t4 1/a c7 v10 [2x1]",
		"t5 1/a c7 v-10 [3x1]",
		"t0 1/a c7 v3 [6x2] r=2/s2 [7x1] rv4",
		"t6 1/a c7 v1 [17x1]",
		// then the groups, in the order they were opened
		"t3 1/a c7 v18 [4x1,8x2,19x1]",
		"t1 1/a c7 v155 [5x1,10x1,20x1] r=2/s2 [9x9] rv1",
		"t1 1/a c7 v60 [12x1] r=3/s3 [] rv0",
		"t3 1/a c8 v1 [13x1]",
		"t3 26/z c7 v2 [14x1]",
		"t10 1/a c7 v5 [15x1,16x1]",
		"t3 1/a c7 v4 [18x1]",
	}
	if len(rec.submittedWealthEvents) != 1 {
		t.Fatalf("SubmitWealthEvents calls: got %d, want 1", len(rec.submittedWealthEvents))
	}
	if got := wealthLines(rec.submittedWealthEvents[0]); !slices.Equal(got, want) {
		t.Errorf("batch:\n got  %q\n want %q", got, want)
	}
	for i, ev := range rec.submittedWealthEvents[0] {
		if ev.Timestamp == 0 {
			t.Errorf("event %d has no timestamp", i)
		}
	}

	// Both buffers are empty after the flush, and an empty cycle posts nothing.
	if len(s.wealthTransactions) != 0 || len(s.wealthGroups) != 0 || len(s.wealthGroupIndex) != 0 {
		t.Errorf("buffers after the flush: %d ungrouped, %d groups, %d keys; want all 0",
			len(s.wealthTransactions), len(s.wealthGroups), len(s.wealthGroupIndex))
	}
	s.processWealthEvents()
	if len(rec.submittedWealthEvents) != 1 {
		t.Errorf("an empty cycle called SubmitWealthEvents")
	}
}

// TestPlayer_AddWealthEvent pins TS NetworkPlayer.addWealthEvent
// (NetworkPlayer.ts:256-263 @9aadcec4): the event goes to the world stamped
// with the player's packed coord, account id and session — the client's
// uuid while it is connected, 'disconnected' once the socket is gone.
//
// This replaces the test of the same name that pinned goscape's old
// behaviour — appending to a per-player slice (p.wealthLog) that was never
// read or emptied.
func TestPlayer_AddWealthEvent(t *testing.T) {
	s := newTestServer(t)
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.session = "sess"
	p.accountID = 42
	p.x, p.z, p.level = 3200, 3210, 1

	p.AddWealthEvent(script.WealthEvent{EventType: script.WealthEventTypeTrade, AccountValue: 1000, RecipientID: 99, RecipientSession: "rs"})
	p.AddWealthEvent(script.WealthEvent{EventType: script.WealthEventTypeShopSell, AccountValue: 5000})
	p.client.disconnected.Store(true)
	p.AddWealthEvent(script.WealthEvent{EventType: script.WealthEventTypeHighAlch, AccountValue: 7})

	if got := len(s.wealthTransactions); got != 3 {
		t.Fatalf("world wealth transactions: got %d, want 3", got)
	}
	for i, want := range []struct {
		value   int
		session string
	}{{1000, "sess"}, {5000, "sess"}, {7, "disconnected"}} {
		ev := s.wealthTransactions[i]
		if ev.AccountValue != want.value || ev.AccountID != 42 || ev.AccountSession != want.session || ev.Coord != coordgrid.PackCoord(1, 3200, 3210) {
			t.Errorf("event %d: got value=%d account=%d session=%q coord=%d", i, ev.AccountValue, ev.AccountID, ev.AccountSession, ev.Coord)
		}
	}
	if ev := s.wealthTransactions[0]; ev.RecipientID != 99 || ev.RecipientSession != "rs" {
		t.Errorf("recipient: got %d/%q, want 99/rs (the caller's, passed through)", ev.RecipientID, ev.RecipientSession)
	}

	// No server (bare test fixtures): dropped, no panic.
	(&Player{}).AddWealthEvent(script.WealthEvent{EventType: script.WealthEventTypeTrade})
}

// TestProcessSessionLogs_FlushesWealthEveryTick: the wealth batch goes out
// in the same end-of-cycle block as the session logs (World.ts:462-485),
// every cycle, so nothing accumulates however long a player stays online.
func TestProcessSessionLogs_FlushesWealthEveryTick(t *testing.T) {
	s := newTestServer(t)
	rec := installRecordingBridges(s)
	p, _ := newTestPlayer(t)
	p.client.server = s

	for tick := range 3 {
		s.currentTick = tick + 1
		p.AddWealthEvent(script.WealthEvent{EventType: script.WealthEventTypeHighAlch, AccountValue: tick})
		s.processSessionLogs()
		if n := len(s.wealthTransactions) + len(s.wealthGroups); n != 0 {
			t.Fatalf("tick %d: %d events still buffered after the flush", tick, n)
		}
	}
	if got := len(rec.submittedWealthEvents); got != 3 {
		t.Errorf("SubmitWealthEvents calls over 3 ticks: got %d, want 3", got)
	}
}

// TestSlogBridgeWealthEvent pins the default sink's record: the columns TS's
// logger stores (LoggerServer.ts:43-66 @9aadcec4), with world and profile
// as LoggerClient.wealthEvent stamps them.
func TestSlogBridgeWealthEvent(t *testing.T) {
	var buf bytes.Buffer
	parent := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	b := NewSlogLoggerBridge(parent, 10, "main")

	b.SubmitWealthEvents([]WealthTransaction{
		{Timestamp: 1234, Coord: 77, WealthEvent: script.WealthEvent{
			EventType:        script.WealthEventTypeStake,
			AccountID:        7,
			AccountSession:   "s",
			AccountItems:     []script.WealthItem{{ID: 995, Name: "coins", Count: 5}},
			AccountValue:     5,
			RecipientID:      8,
			RecipientSession: "r",
			RecipientItems:   []script.WealthItem{},
			RecipientValue:   0,
		}},
		{Timestamp: 1235, Coord: 78, WealthEvent: script.WealthEvent{
			EventType:      script.WealthEventTypeLowAlch,
			AccountID:      7,
			AccountSession: "s",
			AccountItems:   []script.WealthItem{{ID: 1, Name: "x", Count: 1}},
			AccountValue:   3,
		}},
	})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("records: got %d, want 2: %s", len(lines), buf.String())
	}
	for _, want := range []string{
		`"type":"wealth_event"`, `"world":10`, `"profile":"main"`, `"account_id":7`, `"account_session":"s"`,
		`"timestamp_ms":1234`, `"coord":77`, `"event_type":2`,
		`"account_items":"[{\"id\":995,\"name\":\"coins\",\"count\":5}]"`, `"account_value":5`,
		`"recipient_id":8`, `"recipient_session":"r"`, `"recipient_items":"[]"`, `"recipient_value":0`,
	} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("first record missing %s: %s", want, lines[0])
		}
	}
	if strings.Contains(lines[1], "recipient") {
		t.Errorf("an event with no counterparty carries recipient fields: %s", lines[1])
	}
}
