package main

// describe returns a human-readable suffix for packets worth reading at a
// glance; the comparison itself is on the raw bytes.
func (s *session) describe(name string, payload []byte) string {
	switch name {
	case "REBUILD_NORMAL":
		s.rc.rebuild = true
		s.rc.mapRequest = mapRequestFor(payload)
		return s.trackRebuild(payload)
	case "TUT_FLASH":
		if len(payload) >= 1 {
			s.tutFlash = int(payload[0])
		}
	case "ENABLE_TRACKING":
		s.rc.enableTracking()
	case "FINISH_TRACKING":
		s.rc.trackStop = true
		s.finishSeen++
	case "UPDATE_PID":
		if len(payload) >= 2 {
			s.pid = int(payload[0])<<8 | int(payload[1])
		}
	case "UPDATE_INV_FULL":
		return s.trackInvFull(payload)
	case "UPDATE_INV_PARTIAL":
		return s.trackInvPartial(payload)
	case "PLAYER_INFO":
		return s.trackPlayerInfo(payload)
	case "NPC_INFO":
		return s.trackNpcInfo(payload)
	case "MESSAGE_GAME":
		if len(payload) > 0 {
			return "  \"" + string(payload[:len(payload)-1]) + "\""
		}
	}
	return ""
}

// invSlot is one slot of an inventory as the client was last told.
type invSlot struct {
	obj, count int // obj is -1 for an empty slot
}

func readInvSlot(b []byte) (invSlot, int) {
	if len(b) < 3 {
		return invSlot{obj: -1}, len(b)
	}
	sl := invSlot{obj: (int(b[0])<<8 | int(b[1])) - 1, count: int(b[2])}
	if b[2] == 255 && len(b) >= 7 {
		sl.count = int(b[3])<<24 | int(b[4])<<16 | int(b[5])<<8 | int(b[6])
		return sl, 7
	}
	return sl, 3
}

// trackInvFull follows UPDATE_INV_FULL (UpdateInvFullEncoder: g2 component,
// g1 slots, then per slot g2 obj+1 and g1 count, 255 escaping to a g4).
func (s *session) trackInvFull(p []byte) string {
	if len(p) < 3 {
		return ""
	}
	com := int(p[0])<<8 | int(p[1])
	n := int(p[2])
	slots := make([]invSlot, 0, n)
	rest := p[3:]
	for range n {
		sl, used := readInvSlot(rest)
		slots = append(slots, sl)
		rest = rest[used:]
	}
	if s.invs == nil {
		s.invs = map[int][]invSlot{}
	}
	s.invs[com] = slots
	return ""
}

// trackInvPartial follows UPDATE_INV_PARTIAL (g2 component, then g1 slot +
// slot contents until the packet ends).
func (s *session) trackInvPartial(p []byte) string {
	if len(p) < 2 || s.invs == nil {
		return ""
	}
	com := int(p[0])<<8 | int(p[1])
	rest := p[2:]
	for len(rest) >= 4 {
		slot := int(rest[0])
		sl, used := readInvSlot(rest[1:])
		rest = rest[1+used:]
		for len(s.invs[com]) <= slot {
			s.invs[com] = append(s.invs[com], invSlot{obj: -1})
		}
		s.invs[com][slot] = sl
	}
	return ""
}

// slotOf finds the first slot of the inventory shown in component com that
// holds the named obj.
func (s *session) slotOf(com, obj string) int {
	want := s.h.names.id("obj", obj)
	for i, sl := range s.invs[s.h.names.id("interface", com)] {
		if sl.obj == want {
			return i
		}
	}
	panic("no " + obj + " in " + com + " of " + s.name)
}

// firstIn returns the first occupied slot of the inventory shown in com.
func (s *session) firstIn(com string) (slot int, obj string) {
	for i, sl := range s.invs[s.h.names.id("interface", com)] {
		if sl.obj >= 0 {
			return i, s.h.names.name("obj", sl.obj)
		}
	}
	panic("nothing in " + com + " of " + s.name)
}
