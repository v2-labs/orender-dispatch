# Quickstart: validating Spec 001

**Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Contracts**: [contracts/](contracts/)

This is the run guide that proves the feature works once implement is done. It names commands and
expected outcomes. The behaviour itself is specified in the contracts, which this guide does not
repeat.

## Prerequisites

- **Go 1.25 or later**, selected with `gvm use go1.25.11`. Use absolute paths: the GVM `cd` hook is
  broken in the maintainer's shell.
- **For the end-to-end check only:** an installed openRender, with `ORENDERHOME` set or `orender`
  on `PATH`.
- **Optional:** `openjd` (openjd-cli) on `PATH`, for the conformance test (D1).
- **The job lock:** every build and test goes through `~/.claude/bin/cpujob` with `-p 4` at most.

Below, `W` is the worktree root and `B` is a scratch directory:

```bash
W=/Volumes/Projects/Development/CLI/orender-dispatch-worktrees/001-job-model-local-runner
B=$(mktemp -d)
```

## 1. Quality gates (Principle V)

```bash
gofmt -l "$W"                                                    # prints nothing
~/.claude/bin/cpujob 001-vet go -C "$W" vet -p 4 ./...           # clean
~/.claude/bin/cpujob 001-test go -C "$W" test -p 4 -race -cover -timeout 10m ./...
```

Expected:

- every package passes;
- the `openjd check` conformance test either passes or prints
  `SKIP ... openjd not installed: conformance check skipped`;
- the end-to-end test prints `SKIP ... no openRender installation found` on a machine without
  openRender;
- no test needs the network, and none calls `git` (FR-052).

The end-to-end test needs at least 4 cores for P × T ≤ 4 without `--oversubscribe`; on a smaller
host it passes `--oversubscribe` and logs that it did (A-3).

## 2. Build the binary (FR-046, SC-011)

```bash
~/.claude/bin/cpujob 001-build env CGO_ENABLED=0 go -C "$W" build -p 4 -buildvcs=false -o "$B/orender-dispatch" ./cmd/orender-dispatch
for t in darwin/arm64 linux/amd64 linux/arm64; do
  ~/.claude/bin/cpujob 001-xbuild env CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} \
    go -C "$W" build -p 4 -buildvcs=false -o "$B/orender-dispatch-${t%/*}-${t#*/}" ./cmd/orender-dispatch
done
```

Expected: all four builds succeed. The package's static-link test confirms the host binary and the
two cross-built Linux binaries (Linux: no `PT_INTERP`, no `DT_NEEDED`; macOS: only `libSystem` and `libresolv`, which Go's `os` package binds with or without cgo;
FR-046, SC-011). Then put the host binary first on `PATH` for the steps below, under its own name:

```bash
mkdir "$B/bin" && cp "$B/orender-dispatch" "$B/bin/orender-dispatch"
export PATH="$B/bin:$PATH"
```

## 3. Template and range conversion (US2)

```bash
orender-dispatch template validate "$W/internal/jobmodel/testdata/valid/render-prestep.json"    # exit 0
orender-dispatch template validate "$W/internal/jobmodel/testdata/invalid/cycle.json"           # exit 3; names steps[0] and the rule dependency-cycle
```

The tables in `internal/framerange` and `internal/jobmodel` cover FR-007, FR-008 and FR-009 (SC-002).
[contracts/template-subset.md](contracts/template-subset.md) lists the rules.

## 4. Collect and verify a bundle (US1, US6)

Use the hand-made fixture scene (`internal/bundle/testdata/scene-per-frame/`: three per-frame RIBs,
a shared archive, a texture, one shader source):

```bash
orender-dispatch bundle collect --openrender-version 1.4.0 --out "$B/b1" \
  --shader "$W/internal/bundle/testdata/scene-per-frame/wood.sl" \
  "$W"/internal/bundle/testdata/scene-per-frame/shot.000{1,2,3}.rib
orender-dispatch bundle verify "$B/b1"        # exit 0
orender-dispatch bundle show --json "$B/b1"   # frames "1-3", layout per-frame, one shader pre-step
```

`--openrender-version` takes the version as `orender -v` prints it: `1.4.0` (a release),
`1.4.0-nightly.20261224` (a nightly) or `1.4.0-dev.0.18` (a development build). The tool never
parses it; the run compares it to the installed version by equality.

Seed three faults and verify again:

```bash
echo x >> "$B/b1/scene/set.rib"; rm "$B/b1/textures/wood.tex"; touch "$B/b1/scene/extra.rib"
orender-dispatch bundle verify "$B/b1"; echo "exit $?"
```

Expected (SC-006): one report naming `missing textures/wood.tex`, `changed scene/set.rib` and
`unreferenced scene/extra.rib`, in that order; exit 3. The fixtures `display-outside` and `absolute-path` (collected the same way, per-frame as their
directories say) each fail with the rule [contracts/bundle-format.md](contracts/bundle-format.md)
names. The fixture `sequence-no-framebegin` (`--layout sequence`, with or without `--frames`) stops
collect with exit 3 and the rule `sequence-without-framebegin` on stderr, and writes no manifest (D4). The fixtures `runprogram` (a sequence RIB with a `RunProgram` procedural) and `native` (a
sequence RIB whose `Display` has a type that is not standard, P-28) collect and verify with exit 0 and
show their flags (FR-047, FR-053):

```bash
for f in runprogram native; do
  orender-dispatch bundle collect --openrender-version 1.4.0 --layout sequence --out "$B/$f" \
    "$W/internal/bundle/testdata/$f/scene.rib"
  orender-dispatch bundle verify "$B/$f"; echo "exit $?"        # exit 0, flags shown
done
```

The ELF, Mach-O and `*.so`/`*.dylib`/`*.dsply` file kinds, and a manifest edited by hand to drop its
flags, are covered by the tests of `internal/bundle` and `internal/cli` (they write their inputs at
run time).

Relocation (SC-009): collect a fresh bundle (the faulted `$B/b1` is not reusable), then move it:

```bash
orender-dispatch bundle collect --openrender-version 1.4.0 --out "$B/b2" \
  --shader "$W/internal/bundle/testdata/scene-per-frame/wood.sl" \
  "$W"/internal/bundle/testdata/scene-per-frame/shot.000{1,2,3}.rib
mv "$B/b2" "$B/moved"
orender-dispatch bundle verify "$B/moved"     # exit 0 with no edit
```

## 5. Run against the stub `orender` (US3, US4, US5)

These are automated (FR-050). The stub is the test binary itself, reached through `orender` and
`orender-dispatch` symlinks on `PATH` (P-9). The run-level checks (SC-004, SC-007, SC-008) live in
`internal/cli`; the runner's own in `internal/runner`; the launcher's in `internal/launcher`; the
schema and the emitters in `internal/progress`:

```bash
~/.claude/bin/cpujob 001-stub go -C "$W" test -p 4 -race -timeout 10m -v ./internal/runner ./internal/launcher ./internal/cli ./internal/progress ./internal/procexec
```

Expected:

- **SC-004.** Exit 0 with a missing output, exit 255, exit 1, death by signal and timeout each end
  as a failed task with reasons `missing_output`, `exit_255`, `exit_1`, `signal` and `timeout`.
- **SC-008.** No more than P stub processes run at once.
- **US4.** A frame scripted to fail once succeeds on attempt 2 with a back-off between attempts.
- **SC-005.** A run interrupted, then given one changed output, resumes and redoes exactly the
  unfinished tasks and the changed one.
- **SC-012.** A cancelled task's process group is gone within the grace period plus 5 s.
- **SC-007.** Every JSON line validates against
  [progress-events.schema.json](contracts/progress-events.schema.json).
- **FR-014.** A worker `.orenderrc` under a fake `ORENDERHOME` changes nothing.
  - The stub records the `ORENDERHOME` it received: a private directory outside the bundle, not the
    fake one, and gone after the attempt.
  - The stub records that directory's `.orenderrc`: only `Option "searchpath"` lines, the shader line
    beginning `generated/shaders:shaders`.
  - None of `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES`, `GEOMETRIES` set in
    the test's environment reaches the stub.

By hand, with an installed openRender (the fixtures of `internal/bundle/testdata` hold placeholder
textures that `orender` cannot read, so this uses the end-to-end scene of `internal/e2e/testdata`,
which renders with shipped shaders only; with fewer than 4 cores add `--oversubscribe`):

```bash
# needs ORENDERHOME (or --openrender-home) set
orender-dispatch bundle collect --out "$B/run1" "$W"/internal/e2e/testdata/per-frame/frame.00{01..10}.rib
orender-dispatch run --progress json --processes 2 --threads 2 "$B/run1" > "$B/events.jsonl" 2> "$B/human.txt"
orender-dispatch schema progress-events > "$B/schema.json"
orender-dispatch status "$B/run1"
```

`events.jsonl` holds only JSON lines. `human.txt` holds only text. Without an installed openRender
the `run` exits 7 naming the three places searched (and `collect` needs `--openrender-version`).

## 6. Refusal of procedurals and native code (US6, SC-010, FR-053)

```bash
# the bundles of section 4 ($B/runprogram, $B/native); every refusal comes before any process starts
# RunProgram is refused at preflight step 3, before the install is looked for: no openRender is needed
orender-dispatch run "$B/runprogram"; echo "exit $?"                        # exit 6, names the statement, no process started
orender-dispatch run --allow-run-program "$B/runprogram"; echo "exit $?"    # not refused: past exit 6 (7 without an openRender, else 0 or 4)
# the native fixture holds a Display type that is not standard (a display type, not a library file).
# That type is decided at preflight step 4 (A-2), once the install is located, against the install's own
# *.dsply files: with no openRender the run stops at the lookup with exit 7, before the type is decided
orender-dispatch run "$B/native"; echo "exit $?"                            # exit 6 with an openRender whose displays lack "mydriver", naming the statement (FR-053); exit 7 without one
orender-dispatch run --allow-native-code "$B/native"; echo "exit $?"        # not refused: past exit 6 (7 without an openRender; with a real one exit 4 after the retries, because it has no "mydriver")
```

## 7. Path mapping on one machine (US7)

```bash
# needs the bundle of section 5 ($B/run1) and an installed openRender
ln -s "$B" "$B-alias"
printf '%s\n' "{\"version\":\"pathmapping-1.0\",\"path_mapping_rules\":[{\"source_path_format\":\"POSIX\",\"source_path\":\"$B-alias\",\"destination_path\":\"$B\"}]}" > "$B/rules.json"
orender-dispatch run --restart --path-mapping "$B/rules.json" "$B-alias/run1"   # --restart: section 5 already finished these tasks
```

Expected: the launcher's `--bundle` and `--output` arguments in the attempt logs show `$B/run1`, not
`$B-alias/run1`. A RIB's absolute path is passed through unchanged (FR-031).
[contracts/path-mapping.md](contracts/path-mapping.md) holds the unit table.

## 8. End-to-end against a real openRender (SC-003, FR-051)

Run by hand before the merge, on macOS arm64 and Linux x64:

```bash
~/.claude/bin/cpujob 001-e2e go -C "$W" test -p 2 -timeout 10m -run TestEndToEnd -v ./internal/e2e
```

The test runs two layouts, per-frame and sequence. For each layout it:

1. builds the 10-frame fixture bundle (P-22);
2. runs it through `orender-dispatch run` at P × T ≤ 4;
3. renders each frame directly with `orender -t:<T> -f <n>`, then again at a different `-t`, both
   with the launcher's environment;
4. decodes every image and compares it pixel by pixel;
5. checks that a worker `.orenderrc` under a fake `ORENDERHOME` changes nothing;
6. checks that a shipped `Display` type loads from the install's display directory.

Expected: 10 of 10 equal at both thread counts, in both layouts, and both checks pass. Without an installation the test is skipped with a
visible reason.
