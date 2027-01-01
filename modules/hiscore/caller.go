package hiscore

import "log/slog"

// caller is who sent a request, for log lines and for the limit of callers
// without a token. Nothing is granted on the strength of it: what a token
// grants is decided by apiaccess.Gate.
type caller struct {
	App string // the registered app, "" without a token
	IP  string
	key string // who the limit counts, clientip.LimitKey
}

// attrs is the caller in log lines that are worth it: a limit that was
// reached, an app that was refused, a failure of ours.
func (c caller) attrs() []any {
	return []any{slog.String("app", c.App), slog.String("ip", c.IP)}
}
