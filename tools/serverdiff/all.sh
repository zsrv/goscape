#!/usr/bin/env bash
# all.sh — every scenario (or $SCENARIOS) on both servers; summary lines only.
. "$(dirname "$0")/env.sh"
for sc in ${SCENARIOS:-$("$WORK/bin/driver" -list)}; do
    "$SD/run.sh" ts "$sc" > /dev/null 2>&1 || echo "$sc: ts run failed"
    "$SD/run.sh" go "$sc" > /dev/null 2>&1 || echo "$sc: go run failed"
    "$WORK/bin/driver" -max-lines 0 -compare "$WORK/out/$sc.ts.txt" "$WORK/out/$sc.go.txt" | grep "^connection" | sed "s/^/$sc: /"
    # a scenario that gave up (the driver panicked) ends both transcripts at
    # the same place: identical, and not the scenario
    grep -H "^# PANIC" "$WORK/out/$sc.ts.txt" "$WORK/out/$sc.go.txt" | sed "s|^$WORK/out/|$sc: SCENARIO DID NOT FINISH: |"
    draws() { awk '/^== tick/{s+=substr($5,2)} END{print s}' "$1"; }
    echo "$sc: ticks $(grep -c '^== tick' "$WORK/out/$sc.ts.txt"), random draws ts $(draws "$WORK/out/$sc.ts.txt") go $(draws "$WORK/out/$sc.go.txt"), $(grep '^# pointer guard refusals' "$WORK/out/$sc.go.txt" | cut -c3-), $(python3 "$SD/errlog.py" "$WORK/out/$sc.ts.log" "$WORK/out/$sc.go.log" | tail -1)"
done
