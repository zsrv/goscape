package pack

import "testing"

func TestIsConfigBoolean(t *testing.T) {
	yes := []string{"yes", "no", "true", "false", "1", "0"}
	for _, v := range yes {
		if !IsConfigBoolean(v) {
			t.Errorf("IsConfigBoolean(%q)=false, want true", v)
		}
	}
	no := []string{"", "Yes", "TRUE", "2", "maybe", "y"}
	for _, v := range no {
		if IsConfigBoolean(v) {
			t.Errorf("IsConfigBoolean(%q)=true, want false", v)
		}
	}
}

func TestGetConfigBoolean(t *testing.T) {
	trueCases := []string{"yes", "true", "1"}
	for _, v := range trueCases {
		if !GetConfigBoolean(v) {
			t.Errorf("GetConfigBoolean(%q)=false, want true", v)
		}
	}
	falseCases := []string{"no", "false", "0", "Yes", "TRUE"}
	for _, v := range falseCases {
		if GetConfigBoolean(v) {
			t.Errorf("GetConfigBoolean(%q)=true, want false", v)
		}
	}
}

func TestConfigLine_StructShape(t *testing.T) {
	// Sanity: a ConfigLine can hold any ConfigValue.
	line := ConfigLine{Key: "type", Value: 105}
	if line.Key != "type" {
		t.Fatalf("Key=%q", line.Key)
	}
	if v, ok := line.Value.(int); !ok || v != 105 {
		t.Fatalf("Value=%v", line.Value)
	}
}

// TestParseConfigNumber pins the shared numberKeys contract
// (e.g. InvConfig.ts:25-44). The expectations were produced by running
// that TS block under Node 24. Go used strconv.ParseInt(value, 0, 64)
// here, which reads "010" as octal and accepts "0X10", "0b11", "0o17",
// "+5" and "1_000".
func TestParseConfigNumber(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
		ok   bool
	}{
		{"0", 0, true}, {"5", 5, true}, {"-5", -5, true}, {"-0", 0, true},
		{"010", 10, true}, {"-010", -10, true}, {"007", 7, true},
		{"0x10", 16, true}, {"0xff", 255, true}, {"0xFF", 255, true}, {"0x0010", 16, true},
		{"2147483648", 2147483648, true}, {"99999999999999999999", 1e20, true},
		{"0xffffffffffffffffffff", 1.2089258196146292e24, true},
		{"", 0, false}, {"-", 0, false}, {"+5", 0, false}, {" 5", 0, false}, {"5 ", 0, false},
		{"5\n", 0, false}, {"1_000", 0, false}, {"1.5", 0, false}, {"1e3", 0, false}, {"abc", 0, false},
		{"0X10", 0, false}, {"0b11", 0, false}, {"0o17", 0, false}, {"0x", 0, false},
		{"0x-5", 0, false}, {"-0x5", 0, false}, {"0x+5", 0, false}, {"0xg", 0, false}, {"--5", 0, false},
	} {
		got, ok := parseConfigNumber(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseConfigNumber(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
