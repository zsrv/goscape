package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zsrv/goscape/pkg/backup"
)

// runBackup is the `backup` verb: a copy of the database and the saves, while
// the server runs.
func runBackup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	database := fs.String("database", "", "the SQLite database (database.sqlite.dsn of the server). Leave it out with PostgreSQL")
	saves := fs.String("saves-dir", "", "the folder of the players' saves (login.save_path of the server); required")
	out := fs.String("out-dir", "", "the folder to make the copy in; required")
	keep := fs.Int("keep", 0, "delete the oldest copies in the folder when there are more than this many; 0 deletes none")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `usage: goscape-cli backup --database=<file> --saves-dir=<folder> --out-dir=<folder> [--keep=<n>]

Copies what the players have done: the database and their saves. The server may
run meanwhile. Run this on the same computer, as the same user.

The copy is a folder in --out-dir that is called by its time, such as
20270101T043000Z, and its path is what this prints. A folder with such a name is
complete. Nobody else should get at it: it has password hashes in it.

With PostgreSQL, leave --database out, and copy the database with pg_dump shortly
before: a save without its character does nothing, but a character without its
save begins anew.`)
		fmt.Fprintln(stderr)
		fs.PrintDefaults()
	}
	if code, ok := parseNoArgs(fs, args, stderr); !ok {
		return code
	}
	if *saves == "" || *out == "" || *keep < 0 {
		fmt.Fprintln(stderr, "backup: --saves-dir and --out-dir are needed, and --keep cannot be less than 0")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	path, deleted, err := backup.Make(ctx, backup.Place{Database: *database, Saves: *saves}, *out, *keep, time.Now())
	if path != "" {
		fmt.Fprintln(stdout, path)
	}
	for _, name := range deleted {
		fmt.Fprintln(stderr, "backup: deleted", name)
	}
	if err != nil {
		fmt.Fprintln(stderr, "backup:", err)
		return 1
	}
	return 0
}

// runRestore is the `restore` verb: a copy of `backup` in the place of what is
// there.
func runRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from-dir", "", "the copy, a folder that backup has made; required")
	database := fs.String("database", "", "the SQLite database to replace (database.sqlite.dsn of the server). Leave it out with PostgreSQL")
	saves := fs.String("saves-dir", "", "the folder of the players' saves to replace (login.save_path of the server); required")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `usage: goscape-cli restore --from-dir=<copy> --database=<file> --saves-dir=<folder>

Puts a copy that backup has made in the place of what is there now. STOP THE
SERVER FIRST. What has happened since the copy is lost, and characters that are
not in it are gone.

It refuses while a program has the database open. With PostgreSQL it cannot know
whether a server runs: leave --database out, put the database back with
pg_restore, and this puts back the saves.`)
		fmt.Fprintln(stderr)
		fs.PrintDefaults()
	}
	if code, ok := parseNoArgs(fs, args, stderr); !ok {
		return code
	}
	if *from == "" || *saves == "" {
		fmt.Fprintln(stderr, "restore: --from-dir and --saves-dir are needed")
		return 2
	}
	if err := backup.Restore(context.Background(), *from, backup.Place{Database: *database, Saves: *saves}); err != nil {
		fmt.Fprintln(stderr, "restore:", err)
		return 1
	}
	fmt.Fprintln(stdout, "restored", *from)
	return 0
}

// parseNoArgs parses the flags of a verb that takes nothing else. Without ok,
// the verb ends with code.
func parseNoArgs(fs *flag.FlagSet, args []string, stderr io.Writer) (code int, ok bool) {
	switch err := fs.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return 0, false
	case err != nil:
		return 2, false
	case fs.NArg() > 0:
		fmt.Fprintf(stderr, "%s: what is %q for?\n", fs.Name(), fs.Arg(0))
		return 2, false
	}
	return 0, true
}
