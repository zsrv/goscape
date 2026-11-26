package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedSmokeFixture mirrors seedMinimalPackFixture (cmd_pack_test.go) and
// adds synth.pack + anim/base/model.pack so audio/graphics stages don't
// fail their reg.Ensure* lookups. All other stages' src subdirs are
// absent; per NAI-192-D-NO-SRC-NO-OP, those stages no-op cleanly.
// rawDir defaults to "data/raw" (the smoke-pack flag default); tests that
// need wordenc to succeed must call seedWordencRaw separately.
func seedSmokeFixture(t *testing.T, dir string) {
	t.Helper()
	// Configs (PackConfigs inputs).
	writeFile(t, filepath.Join(dir, "scripts", "o.obj"), "[bronze_sword]\nname=Bronze sword\n")
	writeFile(t, filepath.Join(dir, "pack", "obj.pack"), "0=bronze_sword\n")
	writeFile(t, filepath.Join(dir, "scripts", "helper.rs2"), "[proc,helper]\nreturn;\n")
	writeFile(t, filepath.Join(dir, "pack", "script.pack"), "0=[proc,helper]\n")
	writeFile(t, filepath.Join(dir, "scripts", "i.inv"), "[backpack]\n")
	writeFile(t, filepath.Join(dir, "pack", "inv.pack"), "0=backpack\n")
	writeFile(t, filepath.Join(dir, "scripts", "n.varn"), "[npc_hp]\ntype=int\n")
	writeFile(t, filepath.Join(dir, "pack", "varn.pack"), "0=npc_hp\n")
	writeFile(t, filepath.Join(dir, "scripts", "s.vars"), "[shared_xp]\ntype=int\n")
	writeFile(t, filepath.Join(dir, "pack", "vars.pack"), "0=shared_xp\n")
	writeFile(t, filepath.Join(dir, "scripts", "d.dbtable"), "[records]\n")
	writeFile(t, filepath.Join(dir, "pack", "dbtable.pack"), "0=records\n")
	// Registry inputs for stages that call reg.Ensure*.
	writeFile(t, filepath.Join(dir, "pack", "synth.pack"), "")
	writeFile(t, filepath.Join(dir, "pack", "anim.pack"), "")
	writeFile(t, filepath.Join(dir, "pack", "base.pack"), "")
	writeFile(t, filepath.Join(dir, "pack", "model.pack"), "")
	// VersionList: versionlist.Pack reads <srcDir>/maps/free2play.csv.
	// Rev-244 B6: required by PackAll pipeline.
	if err := os.MkdirAll(filepath.Join(dir, "maps"), 0o755); err != nil {
		t.Fatalf("MkdirAll maps: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "maps", "free2play.csv"), []byte(""), 0o644); err != nil {
		t.Fatalf("WriteFile free2play.csv: %v", err)
	}
}

// TestRunSmokePack_AllStagesRunBestEffort verifies that against the
// synthetic fixture, the driver runs all 16 stages (no early return)
// and returns 0 if all stages succeed.
func TestRunSmokePack_AllStagesRunBestEffort(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}

	var stderr bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
	}, io.Discard, &stderr)

	// We don't pin "all stages pass" — that depends on stage-specific
	// behavior against a minimal fixture, which is exactly what the
	// smoke surfaces. We DO pin: the driver ran all 16 stages and exit
	// is 0 or 1 (not panic, not 3).
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}
	// Stage-start log for each stage must appear (one per stage).
	for _, name := range []string{
		"PackConfigs", "ClientInterface", "CompilerSymbols", "RunServerCompiler",
		"Title", "Media", "Texture", "Wordenc", "Sound", "Graphics", "Midi",
		"Maps", "VersionList", "BuildStamp", "OndemandZip", "Worldmap",
	} {
		if !strings.Contains(stderr.String(), name) {
			t.Errorf("stderr missing stage %q; got:\n%s", name, stderr.String())
		}
	}
}

// TestRunSmokePack_HelpFlagReturns0 pins -h/--help → exit 0 with flag listing on stderr.
func TestRunSmokePack_HelpFlagReturns0(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			var stderr bytes.Buffer
			code := runSmokePack([]string{arg}, io.Discard, &stderr)
			if code != 0 {
				t.Fatalf("runSmokePack(%q) returned %d, want 0", arg, code)
			}
			if !strings.Contains(stderr.String(), "content-dir") {
				t.Errorf("stderr %q missing flag listing", stderr.String())
			}
		})
	}
}

// TestRunSmokePack_UnknownFlagReturns2 pins flag-parse error → exit 2.
func TestRunSmokePack_UnknownFlagReturns2(t *testing.T) {
	var stderr bytes.Buffer
	code := runSmokePack([]string{"--no-such-flag"}, io.Discard, &stderr)
	if code != 2 {
		t.Fatalf("runSmokePack returned %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "no-such-flag") {
		t.Errorf("stderr %q does not mention unknown flag", stderr.String())
	}
}

// TestRunSmokePack_MissingContentDirReturns3 pins required-flag → exit 3.
func TestRunSmokePack_MissingContentDirReturns3(t *testing.T) {
	var stderr bytes.Buffer
	code := runSmokePack(nil, io.Discard, &stderr)
	if code != 3 {
		t.Fatalf("runSmokePack returned %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "content-dir") {
		t.Errorf("stderr %q missing content-dir mention", stderr.String())
	}
}

// TestRunSmokePack_TelemetryPopulated pins that telemetry fields appear
// in per-stage log lines (elapsed_ms, files, bytes).
// TestSafeRun_RecoversPanic pins that a panic inside a stage closure is
// converted to an error rather than aborting the binary. Surfaced
// during T7 real-Content shakedown: RunServerCompiler → LoadComponentTypes
// → packet.G2 panics on EOF against real component.dat, halting all
// downstream stages.
func TestSafeRun_RecoversPanic(t *testing.T) {
	err := safeRun(func() error { panic("boom") })
	if err == nil {
		t.Fatalf("safeRun returned nil; want error wrapping panic")
	}
	if !strings.Contains(err.Error(), "panic") || !strings.Contains(err.Error(), "boom") {
		t.Errorf("safeRun err = %q; want substring 'panic' and 'boom'", err.Error())
	}
}

// TestSafeRun_PassesThroughError pins that a normal error return is not
// re-wrapped.
func TestSafeRun_PassesThroughError(t *testing.T) {
	sentinel := errors.New("sentinel-error")
	err := safeRun(func() error { return sentinel })
	if err != sentinel {
		t.Errorf("safeRun returned %v; want exact sentinel", err)
	}
}

// TestSafeRun_PassesThroughNil pins success path.
func TestSafeRun_PassesThroughNil(t *testing.T) {
	if err := safeRun(func() error { return nil }); err != nil {
		t.Errorf("safeRun returned %v; want nil", err)
	}
}

func TestRunSmokePack_TelemetryPopulated(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}

	var stderr bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--log.format", "json",
	}, io.Discard, &stderr)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}
	for _, field := range []string{`"elapsed_ms"`, `"files"`, `"bytes"`} {
		if !strings.Contains(stderr.String(), field) {
			t.Errorf("stderr missing telemetry field %s; got:\n%s", field, stderr.String())
		}
	}
}

// TestRunSmokePack_SummaryTableShape pins the structural properties of
// the summary table on stdout: header row, one row per stage, a Result
// line, and OK/ERR/SKIP status values only.
func TestRunSmokePack_SummaryTableShape(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}

	var stdout bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
	}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}

	out := stdout.String()
	for _, want := range []string{"STAGE", "STATUS", "ELAPSED", "FILES", "BYTES", "PackConfigs", "Maps", "BuildStamp", "OndemandZip", "Result:"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q; got:\n%s", want, out)
		}
	}
	// Status column must only contain OK / ERR / SKIP — surface unexpected tokens.
	for _, bad := range []string{"PANIC", "?", "FAIL"} {
		if strings.Contains(out, " "+bad+" ") {
			t.Errorf("stdout contains unexpected status %q; got:\n%s", bad, out)
		}
	}
}

// TestRunSmokePack_NonExistentContentDirReturns3 pins setup error → exit 3.
func TestRunSmokePack_NonExistentContentDirReturns3(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	var stderr bytes.Buffer
	code := runSmokePack([]string{"--content-dir", missing}, io.Discard, &stderr)
	if code != 3 {
		t.Fatalf("runSmokePack returned %d, want 3", code)
	}
	if !strings.Contains(stderr.String(), "content-dir") && !strings.Contains(stderr.String(), missing) {
		t.Errorf("stderr %q missing path or content-dir mention", stderr.String())
	}
}

// TestRunSmokePack_AutoOutDirCleanup verifies that when --out-dir is
// empty and --keep is unset, the auto-created out-dir is deleted on exit.
// We discover the path by parsing the stdout "out-dir:" line.
func TestRunSmokePack_AutoOutDirCleanup(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)

	var stdout bytes.Buffer
	code := runSmokePack([]string{"--content-dir", dir, "--verify=false", "--verify-folder=false"}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}

	path := extractOutDirPath(t, stdout.String())
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("auto out-dir %q should have been deleted; stat err=%v", path, err)
	}
}

// TestRunSmokePack_AutoOutDirKept verifies --keep preserves auto-created out-dir.
func TestRunSmokePack_AutoOutDirKept(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)

	var stdout bytes.Buffer
	code := runSmokePack([]string{"--content-dir", dir, "--verify=false", "--verify-folder=false", "--keep"}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}

	path := extractOutDirPath(t, stdout.String())
	defer os.RemoveAll(path)
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Errorf("auto out-dir %q should be preserved with --keep; stat err=%v", path, err)
	}
}

// TestRunSmokePack_OperatorOutDirPreserved verifies operator-supplied
// --out-dir is never deleted, even without --keep.
func TestRunSmokePack_OperatorOutDirPreserved(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}

	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
	}, io.Discard, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}
	if info, err := os.Stat(outDir); err != nil || !info.IsDir() {
		t.Errorf("operator out-dir %q should be preserved; stat err=%v", outDir, err)
	}
}

// TestRunSmokePack_StopOnError verifies --stop-on-error causes every
// stage after the first ERR to render as SKIP. We induce a
// non-PackConfigs failure by passing a regular file as --datapack-dir,
// which causes RunServerCompiler (stage 4, after PackConfigs +
// ClientInterface + CompilerSymbols) to fail when loadConfigs tries to read
// <datapack-dir>/server/inv.dat. PackConfigs writes to outDir
// independently, so it still succeeds — exercising the cascade path
// distinct from the PackConfigs special-case SKIPs.
func TestRunSmokePack_StopOnError(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	notADir := filepath.Join(dir, "file-not-dir")
	if err := os.WriteFile(notADir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write notADir: %v", err)
	}
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}

	var stdout bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--datapack-dir", notADir,
		"--stop-on-error",
	}, &stdout, io.Discard)
	if code != 1 {
		t.Fatalf("runSmokePack returned %d, want 1 (induced ERR)", code)
	}
	out := stdout.String()
	// Find the Result line and assert SKIP count > 0. The Result line
	// has the form "Result: N OK, M ERR, K SKIP ..." where a working
	// --stop-on-error must produce K >= 1 (every stage after the
	// RunServerCompiler ERR — 12 downstream stages — should SKIP).
	var resultLine string
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "Result:") {
			resultLine = line
			break
		}
	}
	if resultLine == "" {
		t.Fatalf("stdout missing Result line; got:\n%s", out)
	}
	if strings.Contains(resultLine, "0 SKIP") {
		t.Errorf("Result line shows 0 SKIP; --stop-on-error should cascade SKIPs; got: %q\nfull stdout:\n%s", resultLine, out)
	}
	// Cross-check: at least one row in the table must be a non-PackConfigs
	// stage rendered as SKIP. We look for "SKIP" preceded by a stage name
	// other than the result-line context.
	skipRowFound := false
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "Result:") {
			continue
		}
		// Match a stage row by leading non-space then "SKIP" as STATUS column.
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "SKIP" {
			skipRowFound = true
			break
		}
	}
	if !skipRowFound {
		t.Errorf("stdout missing SKIP table row after ERR; got:\n%s", out)
	}
}

// TestRunSmokePack_RefDirMissingReturns3 pins setup error → exit 3 when
// --reference-dir points at a non-existent path.
func TestRunSmokePack_RefDirMissingReturns3(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	var stderr bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--reference-dir", missing,
	}, io.Discard, &stderr)
	if code != 3 {
		t.Fatalf("runSmokePack returned %d, want 3 (missing reference-dir)", code)
	}
	if !strings.Contains(stderr.String(), "reference-dir") {
		t.Errorf("stderr %q missing 'reference-dir' mention", stderr.String())
	}
}

// TestRunSmokePack_RefDirEmpty_DiffColumnAbsent pins Phase 1 parity:
// without --reference-dir, stdout has no DIFF column.
func TestRunSmokePack_RefDirEmpty_DiffColumnAbsent(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}
	var stdout bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
	}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}
	header := firstHeaderLine(stdout.String())
	if strings.Contains(header, "DIFF") {
		t.Errorf("Phase 1 header contains DIFF column: %q", header)
	}
}

// TestRunSmokePack_RefDir_DiffColumnPresent pins that --reference-dir
// adds a DIFF column to the summary header.
func TestRunSmokePack_RefDir_DiffColumnPresent(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	outDir := filepath.Join(dir, "out")
	refDir := filepath.Join(dir, "ref")
	for _, d := range []string{outDir, refDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	var stdout bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--reference-dir", refDir,
	}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("runSmokePack returned %d, want 0 or 1", code)
	}
	header := firstHeaderLine(stdout.String())
	if !strings.Contains(header, "DIFF") {
		t.Errorf("--reference-dir header missing DIFF column: %q\nfull stdout:\n%s", header, stdout.String())
	}
}

// TestRunSmokePack_RefDir_IdenticalRunYieldsZeroDiffs pins that running
// the smoke twice against the same fixture, with the first run's output
// as the reference for the second, produces zero diffs for every stage.
func TestRunSmokePack_RefDir_IdenticalRunYieldsZeroDiffs(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	refDir := filepath.Join(dir, "ref")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatalf("mkdir ref: %v", err)
	}
	// Run #1: populate refDir.
	if code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", refDir,
	}, io.Discard, io.Discard); code != 0 && code != 1 {
		t.Fatalf("seed run returned %d, want 0 or 1", code)
	}
	// Run #2: outDir compared against refDir.
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}
	var stdout bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--reference-dir", refDir,
	}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("compare run returned %d, want 0 or 1", code)
	}
	out := stdout.String()
	// "Diff details:" must NOT appear when every diff count is 0.
	if strings.Contains(out, "Diff details:") {
		t.Errorf("identical runs should produce no Diff details block; got:\n%s", out)
	}
	// Every per-stage DIFF cell must be "0" (or "-" for SKIP/ERR rows).
	// Robust check: assert there's no positive-integer DIFF anywhere by
	// scanning for non-zero diff details patterns ("offset=" or "out=" or
	// MISS lines).
	for _, marker := range []string{"offset=", "out=", "MISS"} {
		if strings.Contains(out, marker) {
			t.Errorf("identical run contains diff marker %q; got:\n%s", marker, out)
		}
	}
}

// TestRunSmokePack_RefDir_BuildStampIsNotCompared pins that server/build —
// the pack's wall-clock stamp (unix seconds, TS PackAll.ts:62-64 @2e3bcf43,
// `build.p4(Date.now() / 1000)`) — is left out of the reference diff. Two
// packs of the same tree legitimately differ in it, so
// TestRunSmokePack_RefDir_IdenticalRunYieldsZeroDiffs used to fail whenever
// its two runs straddled a second boundary (about 1 run in 50).
//
// The reference's stamp is set an hour back, which is what any earlier pack
// looks like, so this fails deterministically if the file is compared.
func TestRunSmokePack_RefDir_BuildStampIsNotCompared(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	refDir := filepath.Join(dir, "ref")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatalf("mkdir ref: %v", err)
	}
	if code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", refDir,
	}, io.Discard, io.Discard); code != 0 && code != 1 {
		t.Fatalf("seed run returned %d, want 0 or 1", code)
	}
	stampPath := filepath.Join(refDir, "server", "build")
	stamp, err := os.ReadFile(stampPath)
	if err != nil || len(stamp) != 4 {
		t.Fatalf("reference server/build: %d bytes, err=%v; want the 4-byte stamp", len(stamp), err)
	}
	old := binary.BigEndian.Uint32(stamp) - 3600
	binary.BigEndian.PutUint32(stamp, old)
	if err := os.WriteFile(stampPath, stamp, 0o644); err != nil {
		t.Fatalf("rewrite reference stamp: %v", err)
	}

	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}
	var stdout bytes.Buffer
	if code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--reference-dir", refDir,
	}, &stdout, io.Discard); code != 0 && code != 1 {
		t.Fatalf("compare run returned %d, want 0 or 1", code)
	}
	if out := stdout.String(); strings.Contains(out, "Diff details:") || strings.Contains(out, "server/build") {
		t.Errorf("server/build must not be reported against a reference packed at another time; got:\n%s", out)
	}
	// The stamp itself is still written.
	got, err := os.ReadFile(filepath.Join(outDir, "server", "build"))
	if err != nil || len(got) != 4 || binary.BigEndian.Uint32(got) <= old {
		t.Errorf("out server/build = %v (err %v), want a fresh 4-byte stamp", got, err)
	}
}

// TestRunSmokePack_RefDir_PerturbedReferenceSurfacesDiff pins that
// modifying a known-stable output file in the reference tree surfaces a
// DIFF in the relevant stage.
func TestRunSmokePack_RefDir_PerturbedReferenceSurfacesDiff(t *testing.T) {
	dir := t.TempDir()
	seedSmokeFixture(t, dir)
	refDir := filepath.Join(dir, "ref")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatalf("mkdir ref: %v", err)
	}
	if code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", refDir,
	}, io.Discard, io.Discard); code != 0 && code != 1 {
		t.Fatalf("seed run returned %d, want 0 or 1", code)
	}
	// Perturb a file in refDir. Pick any regular file by walking.
	var victim string
	_ = filepath.WalkDir(refDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || victim != "" {
			return err
		}
		if d.Type().IsRegular() {
			victim = path
		}
		return nil
	})
	if victim == "" {
		t.Fatalf("no files in refDir %q to perturb", refDir)
	}
	b, err := os.ReadFile(victim)
	if err != nil {
		t.Fatalf("read %s: %v", victim, err)
	}
	if len(b) == 0 {
		t.Skip("first refDir file is empty; cannot perturb")
	}
	b[0] ^= 0xff
	if err := os.WriteFile(victim, b, 0o644); err != nil {
		t.Fatalf("write %s: %v", victim, err)
	}

	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir out: %v", err)
	}
	var stdout bytes.Buffer
	code := runSmokePack([]string{
		"--content-dir", dir,
		"--verify=false", "--verify-folder=false", // made-up content
		"--out-dir", outDir,
		"--reference-dir", refDir,
	}, &stdout, io.Discard)
	if code != 0 && code != 1 {
		t.Fatalf("compare run returned %d, want 0 or 1", code)
	}
	out := stdout.String()
	if !strings.Contains(out, "Diff details:") {
		t.Errorf("perturbed reference: missing 'Diff details:' block in stdout:\n%s", out)
	}
	// Detail line for the DIFF kind must include offset= (we know byte 0
	// was flipped, so offset=0).
	if !strings.Contains(out, "offset=0") {
		t.Errorf("perturbed reference: missing offset=0 in Diff details:\n%s", out)
	}
}

// firstHeaderLine returns the first stdout line that begins with "STAGE"
// (i.e., the table header). Returns empty string if absent.
func firstHeaderLine(stdout string) string {
	for line := range strings.SplitSeq(stdout, "\n") {
		if strings.HasPrefix(line, "STAGE") {
			return line
		}
	}
	return ""
}

// extractOutDirPath scans the summary line of the form
// "out-dir: <path>" (optionally followed by " (kept; --keep)") and
// returns the path. Fails the test if no such line is present.
func extractOutDirPath(t *testing.T, stdout string) string {
	t.Helper()
	for line := range strings.SplitSeq(stdout, "\n") {
		const prefix = "out-dir:"
		_, after, ok := strings.Cut(line, prefix)
		if !ok {
			continue
		}
		rest := strings.TrimSpace(after)
		// Strip optional " (kept; --keep)" or " (auto-deleted)" suffix.
		if paren := strings.Index(rest, " ("); paren >= 0 {
			rest = rest[:paren]
		}
		return rest
	}
	t.Fatalf("stdout missing 'out-dir:' line; got:\n%s", stdout)
	return ""
}

// TestRunSmokePack_VerifyFlagsDefaultToEngineTS pins that smoke-pack takes
// the same three build-verification flags as pack, at the same Engine-TS
// defaults: without them a made-up tree fails PackConfigs on the folder rule
// (everything after it is skipped), and with only that off the checksum of
// the first transmitted config stops it.
func TestRunSmokePack_VerifyFlagsDefaultToEngineTS(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flags   []string
		wantErr string
	}{
		{"defaults", nil, `must be located inside a "configs" directory.`},
		{"folder off", []string{"--verify-folder=false"}, ".seq checksum mismatch!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			seedSmokeFixture(t, dir)
			outDir := filepath.Join(dir, "out")

			var stdout bytes.Buffer
			args := append([]string{"--content-dir", dir, "--out-dir", outDir}, tc.flags...)
			if code := runSmokePack(args, &stdout, io.Discard); code != 1 {
				t.Fatalf("runSmokePack returned %d, want 1; stdout=%s", code, stdout.String())
			}
			out := stdout.String()
			if !strings.Contains(out, tc.wantErr) {
				t.Errorf("summary lacks %q:\n%s", tc.wantErr, out)
			}
			if !strings.Contains(out, "1 ERR, 15 SKIP") {
				t.Errorf("want PackConfigs ERR and the 15 later stages SKIP:\n%s", out)
			}
		})
	}
}
