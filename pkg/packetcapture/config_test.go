package packetcapture

import (
	"flag"
	"strings"
	"testing"
)

func TestConfig_RegisterFlagsAppliesDefaults(t *testing.T) {
	var c Config
	fs := flag.NewFlagSet("test", flag.PanicOnError)
	c.RegisterFlagsAndApplyDefaults(fs)
	_ = fs.Parse(nil)
	if c.Enabled {
		t.Fatal("default Enabled should be false")
	}
	if c.RingBufferSize != 65536 {
		t.Fatalf("default RingBufferSize=%d, want 65536", c.RingBufferSize)
	}
	if c.DrainBatchMax != 1024 {
		t.Fatalf("default DrainBatchMax=%d, want 1024", c.DrainBatchMax)
	}
}

func TestConfig_ValidateDisabledOK(t *testing.T) {
	var c Config
	c.Enabled = false
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled config rejected: %v", err)
	}
}

func TestConfig_ValidateEnabledRequiresBrokers(t *testing.T) {
	var c Config
	c.Enabled = true
	c.Revision = 291
	c.RingBufferSize = 1024
	c.DrainBatchMax = 64
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "broker") {
		t.Fatalf("expected broker-required error, got %v", err)
	}
}

func TestConfig_ValidateNeedsARevision(t *testing.T) {
	var c Config
	c.Enabled = true
	c.Revision = 0
	c.RingBufferSize = 1024
	c.DrainBatchMax = 64
	c.Kafka.Brokers = []string{"localhost:9092"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "revision") {
		t.Fatalf("expected an error about the revision, got %v", err)
	}
}

func TestConfig_ValidateRejectsZeroRingSize(t *testing.T) {
	var c Config
	c.Enabled = true
	c.Revision = 291
	c.RingBufferSize = 0
	c.DrainBatchMax = 64
	c.Kafka.Brokers = []string{"localhost:9092"}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "ring") {
		t.Fatalf("expected ring-size error, got %v", err)
	}
}
