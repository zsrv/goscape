package app

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// What a module logs goes where the program says. The program puts a queue
// there, without which a destination that takes nothing stops the game.
func TestModulesLogToLogOutput(t *testing.T) {
	var out bytes.Buffer
	g := &App{cfg: Config{LogFormat: "text", LogOutput: &out}}
	logger, err := g.newLogger(slog.LevelInfo)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("hello")
	if !strings.Contains(out.String(), "msg=hello") {
		t.Errorf("LogOutput has %q", out.String())
	}

	src, err := os.ReadFile("modules.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "log.NewLogger("); n != 1 {
		t.Errorf("modules.go calls log.NewLogger %d times: a module's logger comes from newLogger", n)
	}
}
