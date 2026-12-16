#!/usr/bin/env bash
# both.sh <scenario> — the scenario on Engine-TS, then on goscape, then the comparison
# of what the clients received and of the script errors the servers logged.
# MAXLINES=<n> prints more of a difference.
. "$(dirname "$0")/env.sh"
"$SD/run.sh" ts "$1" || echo "ts run failed"
"$SD/run.sh" go "$1" || echo "go run failed"
"$WORK/bin/driver" ${MAXLINES:+-max-lines $MAXLINES} -compare "$WORK/out/$1.ts.txt" "$WORK/out/$1.go.txt"
echo "compare exit: $?"
python3 "$SD/errlog.py" "$WORK/out/$1.ts.log" "$WORK/out/$1.go.log"
