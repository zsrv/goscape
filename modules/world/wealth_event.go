package world

import (
	"slices"
	"time"

	"github.com/zsrv/goscape/pkg/script"
)

// WealthTransaction is TS WealthTransactionEvent (WealthEvent.ts:18-25
// @2e3bcf43): a wealth event as a script handler raised it, plus where and
// when —
//
//	export type WealthEvent = WealthEventParams & { coord: number; session_uuid: string; };
//	export type WealthTransactionEvent = WealthEvent & { timestamp: number; };
//
// One row of the logger's session_wealth table (LoggerServer.ts:38-56).
type WealthTransaction struct {
	Timestamp int64 // ms since epoch
	Coord     int   // CoordGrid.packCoord(level, x, z)
	script.WealthEvent
}

// filteredWealthEventTypes and groupedWealthEventTypes are TS
// filteredEventTypes / groupedEventTypes (WealthEventType.ts:15-24
// @2e3bcf43).
var (
	filteredWealthEventTypes = []int{script.WealthEventTypeDrop, script.WealthEventTypePickup}
	groupedWealthEventTypes  = []int{script.WealthEventTypeDeath, script.WealthEventTypePVP, script.WealthEventTypePartyRoom}
)

// wealthGroupKey is the key TS builds for a grouped event (World.ts:2260-2266
// @2e3bcf43):
//
//	JSON.stringify({ type, session, recipient, coord, tick })
//
// recipient is undefined — left out of the JSON — when the event has no
// counterparty; "" stands for that here.
type wealthGroupKey struct {
	eventType int
	session   string
	recipient string
	coord     int
	tick      int
}

// addWealthEvent is TS World.addWealthEvent (World.ts:2245-2275 @2e3bcf43):
//
//	if (filteredEventTypes.includes(event.event_type) && Math.abs(event.account_value) < Environment.NODE_MINIMUM_WEALTH_VALUE_EVENT) {
//	    return;
//	}
//	const transaction = { timestamp: Date.now(), ...event };
//	if (!groupedEventTypes.includes(event.event_type)) {
//	    this.wealthTransactions.push(transaction);
//	    return;
//	}
//	const key = JSON.stringify({ type, session, recipient, coord, tick: this.currentTick });
//	const entry = this.wealthTransactionGroup.get(key);
//	if (entry) {
//	    entry.account_items.push(...event.account_items);
//	    entry.account_value += event.account_value;
//	} else {
//	    this.wealthTransactionGroup.set(key, transaction);
//	}
//
// A drop or pickup worth less than the configured minimum is not recorded.
// Deaths, PvP drops and party-room events — which a script raises once per
// item — are folded into one record per (type, player, counterparty, tile,
// tick): items appended, account value summed. The first event's recipient
// items and value are the record's; later ones are not merged (as in TS).
// Everything else is recorded as it comes.
func (s *Server) addWealthEvent(coord int, evt script.WealthEvent) {
	if slices.Contains(filteredWealthEventTypes, evt.EventType) && max(evt.AccountValue, -evt.AccountValue) < s.cfg.NodeMinimumWealthValueEvent {
		return
	}

	transaction := WealthTransaction{
		Timestamp:   time.Now().UnixMilli(),
		Coord:       coord,
		WealthEvent: evt,
	}

	s.wealthMu.Lock()
	defer s.wealthMu.Unlock()

	if !slices.Contains(groupedWealthEventTypes, evt.EventType) {
		s.wealthTransactions = append(s.wealthTransactions, transaction)
		return
	}

	key := wealthGroupKey{
		eventType: evt.EventType,
		session:   evt.SessionUUID,
		recipient: evt.RecipientSession,
		coord:     coord,
		tick:      s.currentTick,
	}
	if i, ok := s.wealthGroupIndex[key]; ok {
		entry := &s.wealthGroups[i]
		entry.AccountItems = append(entry.AccountItems, evt.AccountItems...)
		entry.AccountValue += evt.AccountValue
		return
	}
	if s.wealthGroupIndex == nil {
		s.wealthGroupIndex = map[wealthGroupKey]int{}
	}
	// The group owns its item list: later events append to it.
	transaction.AccountItems = slices.Clone(evt.AccountItems)
	s.wealthGroupIndex[key] = len(s.wealthGroups)
	s.wealthGroups = append(s.wealthGroups, transaction)
}

// processWealthEvents is the wealth half of the block that closes TS
// World.cycle (World.ts:443-457 @2e3bcf43), run right after the session
// logs are posted:
//
//	if (this.wealthTransactionGroup.size > 0) {
//	    this.wealthTransactions.push(...this.wealthTransactionGroup.values());
//	    this.wealthTransactionGroup.clear();
//	}
//	if (this.wealthTransactions.length > 0) {
//	    this.loggerThread.postMessage({ type: 'wealth_event', events: this.wealthTransactions });
//	    this.wealthTransactions = [];
//	}
//
// Grouped records go after the ungrouped ones, in the order their groups
// were opened (a JS Map iterates in insertion order). Every cycle empties
// both buffers, so nothing accumulates.
func (s *Server) processWealthEvents() {
	s.wealthMu.Lock()
	events := append(s.wealthTransactions, s.wealthGroups...)
	s.wealthTransactions = nil
	s.wealthGroups = nil
	clear(s.wealthGroupIndex)
	s.wealthMu.Unlock()

	if len(events) > 0 {
		s.loggerBridge.SubmitWealthEvents(events)
	}
}
