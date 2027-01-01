package account

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// Mail about a version of an API that comes to its end, to the people who lead
// a team whose apps use it. Who is told what and when is pkg/apiaccess's
// (Warnings); the mail is sent here because this module is the one that sends
// mail. It goes out with the housekeeping, so within an hour.

func (p *portal) tellOfEndings(ctx context.Context) {
	list, err := apiaccess.Warnings(ctx, p.store.db, p.now())
	if err != nil && ctx.Err() == nil {
		p.log.Warn("not known who is to be told that an API ends", slog.Any("err", err))
	}
	for _, w := range list {
		if ctx.Err() != nil {
			return
		}
		log := p.log.With(slog.Int64("account", w.AccountID), slog.String("version", w.Version.String()))
		// First, so that of several account services one sends it.
		mine, err := w.Claim(ctx, p.store.db)
		if err != nil {
			log.Warn("mail about the end of an API not sent", slog.Any("err", err))
			continue
		}
		if !mine {
			continue
		}
		err = p.mailer.Send(ctx, w.Email, endingSubject(w), endingMail(w))
		if err == nil {
			continue
		}
		if mailRefused(err) {
			log.Warn("mail about the end of an API was refused", slog.Any("err", err))
			continue
		}
		log.Warn("mail about the end of an API not sent; it is tried again in an hour", slog.Any("err", err))
		if err := w.Unclaim(context.WithoutCancel(ctx), p.store.db); err != nil {
			log.Error("nor will it be", slog.Any("err", err))
		}
		return // the next one would wait for the mail server just as long
	}
}

func endingSubject(w apiaccess.Warning) string {
	when := "ends on " + apiaccess.Day(w.Ending.Ends)
	switch {
	case w.Notice == apiaccess.NoticeOver:
		when = "has ended"
	case w.Moved:
		when = "now ends on " + apiaccess.Day(w.Ending.Ends)
	}
	return fmt.Sprintf("%s API: version %d %s", w.Version.Name, w.Version.Major, when)
}

func endingMail(w apiaccess.Warning) string {
	title, ends := w.Version.Title(), apiaccess.Day(w.Ending.Ends)
	title = strings.ToUpper(title[:1]) + title[1:]
	var b strings.Builder
	switch {
	case w.Notice == apiaccess.NoticeOver:
		fmt.Fprintf(&b, "%s ended on %s. Every request to it is answered with an error (410) now.\r\n\r\n", title, ends)
	case w.Moved:
		fmt.Fprintf(&b, "%s now ends on %s. We told you of another day before. Until the new one it works as it did; from 00:00 UTC on that day every request is answered with an error (410).\r\n\r\n", title, ends)
	default:
		fmt.Fprintf(&b, "%s ends on %s. Until then it works as it does now; from 00:00 UTC on that day every request is answered with an error (410).\r\n\r\n", title, ends)
	}
	fmt.Fprintf(&b, "%s\r\n\r\nThese apps of your teams have access to it:\r\n\r\n", w.Ending.Instead)
	for _, app := range w.Apps {
		fmt.Fprintf(&b, "- %s\r\n", app)
	}
	fmt.Fprintf(&b, "\r\nMore about it: %s\r\n\r\nYou get this mail because you lead a team of the developer portal.\r\n", w.Ending.Page)
	return b.String()
}
