# Implementation Plan: Job model (OpenJD), job bundle, path mapping and local runner

**Branch**: `001-job-model-local-runner` | **Date**: 2026-12-17 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/001-job-model-local-runner/spec.md` (clarified 2026-12-17;
edited 2026-12-17 for the approved decisions below)

## Decisions (approved by the maintainer 2026-12-17)

The spec, the constitution and the maintainer's earlier decisions (D1 to D4, the clarifications)
left these open. The plan proposed an option for each, and the maintainer decided all of them on
2026-12-17 (P-1 to P-26, then P-27 and P-28). The plan and its artifacts are written with the
outcomes below. Evidence is in [research.md](research.md), cited as R-n. Where an outcome needed the spec to change, the last
column names the edit, and the spec has been edited.

| ID | Question | Outcome | Spec text |
|---|---|---|---|
| P-1 | How does the launcher keep a worker's `$ORENDERHOME/.orenderrc` out (FR-014)? (R1) | **Alternative (b) chosen, against the plan's proposal.** Per attempt, the launcher creates a private directory with `os.MkdirTemp` under the worker's temporary directory and writes a generated `.orenderrc` there. It points the child's `ORENDERHOME` at that directory and removes it after the attempt, on every outcome. Nothing is written into the bundle or shared storage. The file holds only `Option "searchpath"` lines (`shader`, `texture`, `archive`, `display`, `procedural`, `geometry`): bundle directories first (`generated/shaders:shaders`, `generated/textures:textures`, `scene`), then the install's directories found by layout. The lines carry no `&`, `@`, `.` or `%VAR%`, and no line is ever omitted (P-27). The shipped `.orenderrc`'s other settings equal the compiled defaults, so nothing else is written, and a test fails on any other line. The launcher also removes `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES` and `GEOMETRIES` from the child's environment, plus `SHADERS_INCLUDE` and `PPINC`, which `oshader` reads. Removing `MODULES` matters because `Option "searchpath"` has no `module` key. Rejected: (a) remove `ORENDERHOME` and set the search variables; (c) an extra first RIB argument. | FR-014 rewritten; FR-027 gains the one exception. |
| P-2 | Retry back-off, termination grace, option names. (R8, R5) | Approved as proposed: exponential 2 s, 4 s, ..., capped at 60 s, no jitter. Grace 30 s, in the template's `notifyPeriodInSeconds`. `--retries`, `--timeout`, `--grace`, `--allow-run-program`, `--allow-dynamic-load`. | none |
| P-3 | Does collect write `asset_references.json`? (R7) | Approved: not in this spec. `bundle verify` accepts the file and ignores its absolute paths. Spec 002 writes it. | none |
| P-4 | How does the launcher know a frame's expected outputs? (R4) | Approved: the manifest stores the concrete output paths per frame. Collect expands `#f`, `#Nf`, `#d`, `#p`, `#P`, `##` and strips `+`. The check fails on `#s`, `#n`, `#h`, `framebuffer` and a frame with no `Display`. | none |
| P-5 | Where do pre-step outputs go? (R13) | Approved: `generated/` (`generated/shaders`, `generated/textures`), an ignored manifest directory, named by a third `PATH` parameter `GeneratedDir` (`dataFlow: OUT`). | FR-003 names `GeneratedDir`; FR-024, US1 and the Manifest entity list `generated/` and `run/` as ignored directories. |
| P-6 | How do the pre-steps run? (R13) | Approved: through the launcher (`launch shaders`, `launch textures`), one task per pre-step. | none |
| P-7 | Subcommand names and package layout. | Approved as proposed (Project Structure below). | none |
| P-8 | How is the event schema versioned and published? (R9) | Approved: a JSON Schema 2020-12 file, embedded and printed by `schema progress-events`. `version` 1.0.0 in every event. A hand-written subset validator (`internal/schemacheck`) with mutation tests. | none |
| P-9 | How is the `orender` stub built? (R8) | Approved: the test binary is the stub, dispatched on `argv[0]`, through symlinks first on `PATH`. | none |
| P-10 | "Longest matching source prefix" and `WINDOWS` rules. (R6) | Approved: OpenJD's component-wise matching. `WINDOWS` rules are accepted and never match; `URI` is a parse error. | none |
| P-11 | `Make*` statements in a bundle. (R4) | Approved: they fail the bundle check (`make-statement`). | none |
| P-12 | Run directory, re-run and resume. | Approved: `<bundle>/run/` by default, `--run-dir` to override. `run` resumes automatically on a matching identity; `--restart` discards the state. A different identity is refused with exit 6. | FR-039 states the default, the options and the refusal. |
| P-13 | The template's openRender parameter. | Approved: `OpenRenderHome`, a `STRING` defaulting to `auto`. | FR-003 names it. |
| P-14 | Forwarding openRender Spec 067's progress (FR-042). (R10) | Approved: schema 1.0.0 reserves a task state `progress` (`attempt`, `fraction`). Spec 001 ships state transitions only. Detection and forwarding are deferred to the follow-up issue v2-labs/orender-dispatch#7 (not a task of this spec). | FR-042 rewritten. |
| P-15 | Static binary on macOS. (R11) | Approved: `CGO_ENABLED=0`. Linux: no `PT_INTERP`, no `DT_NEEDED`. macOS: no library but `libSystem` and `libresolv` (both ship with macOS; Go's `os` package binds `libresolv` with or without cgo). A test checks with `debug/elf` and `debug/macho`. | FR-046 and SC-011 rewritten. |
| P-16 | Option parser. (R12) | Approved: the standard `flag` package, long options, options before operands. | none |
| P-17 | `Frames` syntax. | Approved: the full OpenJD `IntRangeExpr`. `ToOrender` accepts `n`, `a-b` and `a-b:s` (`s > 0`) and rejects the rest with a reason. | none |
| P-18 | Source of the manifest's openRender version. | Approved: probe the local `orender -v`. `--openrender-version` overrides; exit 7 when neither gives one. | none |
| P-19 | Keeping `orender`'s output out of the JSON stream. | Approved: each attempt's stdout and stderr go straight to its log files. | none |
| P-20 | Stale outputs from an earlier run. | Approved: the launcher deletes the frame's expected outputs before it starts `orender`. | FR-017 says so; the "stale file" edge case points to it. |
| P-21 | Which `orender-dispatch` does the local runner start? | Approved: its own executable (`os.Executable()`, injected). Workers use `PATH`. The clarification "How does the template find the launcher on a worker?" (the template runs `orender-dispatch` by name) is unchanged. | FR-012 gains the local-run sentence; the "not on a worker's `PATH`" edge case says the local runner does not look the launcher up on `PATH`. |
| P-22 | The 10-frame end-to-end fixture. | Approved: a 10-frame scene written for this repository, in both layouts, shipped shaders only, 8-bit PNG, decoded with `image/png` and compared pixel by pixel. | FR-051, SC-003 and US3's independent test and scenario 7 rewritten. |
| P-23 | Exit-code tables. | Approved: tool 0 to 7; launcher 0, 2, 3, 20 to 27. | none |
| P-24 | Who refuses flagged procedurals? | Approved: only the local runner, in this spec. | none |
| P-25 | Native code a bundle carries. | Approved: collect flags every Mach-O or ELF file, every `.so`, `.dylib` or `.dsply` file, and every `Display` type that is not standard (P-28) (manifest `native`). `bundle verify` reports them. `run` refuses unless `--allow-native-code`. | New FR-053; US6 (text and scenario 3), the Manifest entity, FR-024 and SC-010 updated. |
| P-26 | The tool's version and `-buildvcs`. | Approved: `-buildvcs=false` on every `go build`; the version comes from `-ldflags "-X ..."`, defaulting to `dev`. | none |
| P-27 | What does the launcher do when it cannot determine an install directory that a generated line needs? | **Decided by the maintainer: refuse, never omit.** The launcher refuses the task with launcher **exit 20** (environment error: openRender not found or incomplete), before any tool starts and with no file written, when no install home or layout is found, or when the layout's `shaders`, `displays` or `geometry` directory does not exist. No generated path ever falls back to its compiled default, which begins with `.`. `textures`, `ribs` and `procedurals` are written as the layout's path even when absent: openRender's install creates none of them, so refusing on them would refuse every standard install (research R1). | FR-014: the six lines are always written, the refusal is stated, and a test covers it. |
| P-28 | Which `Display` types count as standard when collect finds no install? | **Decided by the maintainer.** With an install, the install's shipped types: its `*.dsply` drivers plus the names built into `orender` (`file`, `tiff`, `png`, `shadow`, `zfile`, `tsm`). With no install (for example, only `--openrender-version` given), a built-in list from openRender's source (`file`, `tiff`, `png`, `shadow`, `zfile`, `tsm`, `openexr`, `rgbe`, `oiio`, `framebuffer`; [contracts/bundle-format.md](contracts/bundle-format.md)). Any other type is flagged `display-type`, and collect still succeeds. | FR-053, and US6 scenario 3. |

### Decisions from the analysis (approved by the maintainer 2026-12-18)

The analyze stage found these points. The maintainer decided all of them as recommended, and the
spec, the contracts and `tasks.md` are edited to match.

| ID | Question | Outcome | Edited |
|---|---|---|---|
| A-1 | Can the tool NFC-normalise bundle paths (Principle I: no `golang.org/x/text`)? | **No: NFC is dropped.** A bundle path is valid UTF-8 with no `..` component, no `:` and no control character; comparison is byte-exact. [contracts/bundle-format.md](contracts/bundle-format.md) states that macOS and Linux file systems can normalise a name differently, so a bundle collected on one host can verify as `missing` on the other. | FR-025; data-model `FileEntry.path`; bundle-format "Allowed path characters"; the manifest and `path-character` tasks. |
| A-2 | Is the manifest trusted for the procedural and native flags? | **No.** `bundle verify` and `run` recompute both flags from the RIB scan and the files. `run` refuses on the union of the manifest's and the recomputed flags (exit 6). `bundle verify` reports a difference as a non-failing note, rule `flags-divergence`. The bundle check inside `run` (preflight step 2) has no install yet and uses the built-in display-type list (P-28), so its display-type flags are provisional: step 3 refuses on procedurals and file-kind native flags, and `run` decides display types against the install's list at step 4, once it has located the install. Preflight step 3 reads "procedurals and native code". The two-step display check was confirmed by the maintainer (2026-12-19). | FR-047, FR-053, SC-010, US6 scenario 4; cli.md; bundle-format; data-model `Report`. |
| A-3 | Does the P × T ≤ cores cap apply to defaults? | **Only to user-supplied P and T**, unless `--oversubscribe`. Defaults never error: they degrade to P = 1 and T = min(2, cores). The end-to-end test passes `--oversubscribe` when the host has fewer than 4 cores and logs it. | FR-034, US3 scenario 2, cli.md, data-model `Options`. |
| A-4 | How does the no-shell scanner treat the test stub, and where do `LookPath` and the signal list live? | The scanner exempts `internal/teststub` by exact package path, and a unit case proves the exemption is that narrow (a file in another package that imports `os/exec` is still found). `procexec` exports `LookPath` and `TerminationSignals()`. The CLI passes `procexec.LookPath` to `openrender.Locate` as its injected `LookPath`, and the launcher and the CLI take the signals to listen for and forward from `TerminationSignals()`, so no other package imports `os/exec` or `syscall` or names a signal of its own. | Phase 2 and 5 tasks. |
| A-5 | Principle III forbids mutable package-level state. Are there exceptions? | Two build-time constants, never written at run time: `version` (set by `-ldflags -X`, default `dev`) and the `//go:embed` schema variable. Row III and Complexity Tracking record both. Besides them the module declares only sentinel errors (`errors.New`), compiled regular expressions (`regexp.MustCompile`) and blank interface assertions (`var _ I = T{}`), which no code writes. A read-only lookup table (a map or a slice) is not an exception: it is a function that returns a fresh value, or a `switch`. Settled at converge (2026-12-25): `cmd/orender-dispatch/pkgvars_test.go` fails on any other package-level variable, and the eight tables that were variables are functions (T165, T166). | Row III; Complexity Tracking; tasks.md conventions. |
| A-6 | What are a pre-step's expected outputs? | `generated/shaders/<ShaderJob.output>` and `generated/textures/<TextureJob.output>`. They are checked, checksummed and recorded like frame outputs, and a pre-step whose outputs still match is skipped on resume. | launcher.md; data-model `Task.ExpectedOutputs`; US4 tasks. |
| A-7 | How do shader includes and texture options reach the bundle? | Collect follows a shader's `#include` lines recursively, resolved like `oshader -I` with the shader's directory first, copies the headers into `shaders/` and records them in `ShaderJob.includes`. A repeatable `--texture-option <opt>` fills `TextureJob.options`. (Collect also takes a repeatable `--shader-include <dir>` for the `-I` directories.) `--shader-include` without `SHADERS_INCLUDE` was confirmed by the maintainer (2026-12-19). | FR-054, cli.md, bundle-format, data-model. |
| A-8 | How does collect treat relative names, `DelayedReadArchive`, an output collision and a sequence with no `FrameBegin`? (implement review, maintainer decisions of 2026-12-21) | **D1:** a relative name that contains a directory is rewritten to its copy's bundle path (`scene/archives/set.rib`, `textures/wood/a.tex`); a bare name stays as written; `..` escapes still fail. **D2:** a relative name is looked for in the main scene file's directory, then the including file's directory, then (bare names only) the absolute elements of the scene's own `Option "searchpath"` of the matching kind; the first match wins; the verify side reads bundle paths and is unchanged. **D3:** `Procedural "DelayedReadArchive"` is handled like `ReadArchive` (copied, followed, name rewritten and checked) but not expanded in place for `Display` or `FrameBegin`, and it is not flagged. **D4:** `output-collision` and `sequence-without-framebegin` stop collect before any manifest with exit 3, naming the rule id and the files, and never suggesting `--frames`. Also decided: expansion fails past 10 million statements, and collect then stops like D4 (exit 3, rule `archive-expansion`, the file, the line and the limit named). A bare name found only in a search path element under a `--shared-root` is left as written and not copied; the lookup ends at the first match. | FR-027, FR-022, bundle-format "Collect", cli.md, quickstart section 4. |
| I-1 | What does a wrong `--openrender-home` do? (implement, 2026-12-21) | **It is an error.** A given home with no executable `orender` fails with `ErrNotFound`, naming it. A wrong `ORENDERHOME` still falls through to `PATH`. | FR-019, spec edge case, research R2, data-model. |
| I-2 | Does the RIB scanner keep the numbers of arrays? (implement, 2026-12-21) | **No.** They are checked and dropped: a 50 MiB mesh took about 1.2 GiB. The file text is still held in memory. | `internal/rib`; T022. |
| I-3 | Is a failure that another attempt cannot change retried? (implement, 2026-12-22) | **No.** A result with the reason `openrender_not_found`, `config` or `launcher_not_found` fails the task at once, with no retry and no back-off; every other failure is retried. A failure to prepare the attempt's private directory or its `.orenderrc` is one of these (launcher exit 3, `config`), while a failed write by `orender` itself (exit 255) is retried (confirmed by the maintainer, 2026-12-25). | `internal/runner/result.go`, `internal/runner/runner.go`; FR-038, contracts/launcher.md, spec edge case "Disk full". |
| I-4 | Is the `Frames` parameter part of the run's identity? (implement, 2026-12-22) | **No.** The identity excludes `Frames`, `ThreadsPerTask` and `OpenRenderHome`, so a re-run with another range resumes the same state and keeps the record of a frame that left the range. | `internal/runstate/state.go`, `internal/runner/resume.go`; FR-039, data-model "Run state". |
| I-5 | How are attempts numbered across a resume, and what guards a crashed attempt's logs? (implement, 2026-12-22) | **They continue.** A task queued again keeps its recorded attempts, loses its outputs and has its full retry count again. Its next attempt is numbered past the highest attempt in the state and the highest `attempt-<n>.*` log in its log directory, so the partial logs of an attempt that never reached the state (a SIGKILL, a machine that died) are never overwritten. | `internal/runner/resume.go`, `internal/runner/runner.go`, `internal/runstate/state.go`; FR-039, data-model "Logs". |
| I-6 | What happens when the progress stream breaks? (implement, 2026-12-22) | **The run is cancelled, exit 5.** With `--progress json`, the first failed write of an event to stdout cancels the run as SIGINT does; `run` and `resume` ask to be notified of SIGPIPE so the process is not ended by it; one line names the cause. | `internal/cli/progress.go`, `internal/cli/run.go`, `internal/progress/jsonlines.go`, `internal/procexec/lookpath.go`; FR-041, contracts/cli.md `run`. |
| I-7 | What if `orender -v` cannot be read? (implement, 2026-12-22) | **One warning, the run continues.** `openrender_version_unreadable` with the message `could not read the openRender version: <cause>`, given once per run; no mismatch warning is made then. | `internal/runner/version.go`, `internal/progress/event.go`, the schema; FR-028, contracts/progress-events.md. |
| I-8 | Are versioned library names flagged as native code? (implement, 2026-12-23) | **Yes, by name.** `.so` followed by one or more numeric version parts (`libfoo.so.1`, `libfoo.so.1.2`) is a `library-name` flag, compared without regard to case; `libfoo.so.x`, `libfoo.so1` and `libfoo.so.1x` are not. | `internal/bundle/flags_native.go`; FR-053, US6 scenario 3, bundle-format. |
| I-9 | What exit code do a per-frame scene name the layout cannot use and a `--frames` value that asks for a frame the scene does not hold give? (implement, 2026-12-23 and 2026-12-24) | **Exit 2, a usage error,** before anything is written. | `internal/bundle/collect.go`; FR-044, FR-045, contracts/cli.md `bundle collect`. |
| I-10 | Is `--param ThreadsPerTask=N` user-supplied? (implement, 2026-12-22) | **Yes, like `--threads`.** It is subject to the P times T cap and to `--oversubscribe`; the bundle's own `ThreadsPerTask` is only a default. | `internal/cli/run.go`, `internal/runner/options.go`; FR-034, US3 scenario 2, data-model `Options`. |

**Source baselines.** The spec's measured `orender` facts date from openRender master `3a332e31`.
The plan's and research's source reading (the display-type list, the lexer) was done at master
`693abcb7`.

**Found during plan, for the maintainer (not filed).** openRender's lexer copies a `ReadArchive`
name into `char fileName[256]` with `strcpy` (`src/ri/parse/rib.l:161-170`), so a name of 256 bytes
or more overflows. Collect refuses such names (R3). The openRender bug itself would be an issue in
juvenal/openrender, if the maintainer wants one.

## Summary

`orender-dispatch` gets its foundation, as one Go binary using only the standard library:

- **The job model.** The OpenJD `jobtemplate-2023-09` subset the tool emits, as typed Go values,
  validated in Go, serialised to `template.json` (D1, D4).
- **The bundle.** An AWS Deadline Cloud job bundle with a manifest of every file. It is assembled by
  a collect step that copies and rewrites only the RIB references it understands, and is checked in
  one pass by `bundle verify`.
- **Path mapping.** OpenJD `pathmapping-1.0` rules, matched by component.
- **The task launcher** (`orender-dispatch launch`). The single place that turns a task into an
  `orender`, `oshader` or `otexmake` argument vector, with the bundle root as working directory,
  explicit search paths in a generated per-attempt `.orenderrc` (never the worker's), and that
  judges the result by exit status and outputs.
- **The local runner** (`run`, `resume`, `status`). It executes the bundle's own template: format
  strings resolved, `PATH` parameters mapped, tasks in dependency order. P processes run at once,
  each with T threads, in their own process groups. It retries with back-off, applies timeouts and
  cancellation (SIGTERM, then SIGKILL), keeps an atomically written state file for resume, logs each
  attempt, and emits versioned JSON Lines progress events.

## Technical Context

**Language/Version**: Go 1.25 minimum (`go.mod`: `go 1.25.0`, no `toolchain` line). Development
toolchain `go1.25.11` (GVM).

**Primary Dependencies**:

- The standard library only.
- Packages in use: `encoding/json`, `flag`, `os/exec`, `syscall` (process groups, signals),
  `os/signal`, `os`, `io/fs`, `crypto/sha256`, `compress/gzip`, `context`, `embed`, `unicode/utf8`,
  `image/png`, `debug/elf`, `debug/macho`, `go/parser`, `go/ast` (the static scans of the tests),
  `regexp`, `testing`.
- External programs run at run time (not linked): `orender`, `oshader` and `otexmake` from the
  user's openRender.
- External tool in tests only: optional `openjd check` (approved exception D1).

**Storage**: Files only.

- The bundle: JSON manifest, template and parameter values.
- The run directory: `state.json`, written atomically by temporary file, `fsync` and `rename`; per
  attempt log files; `run.log`.
- No database.

**Testing**:

- `go test -race -cover ./...` through `cpujob` at `-p 4`.
- Table-driven tests, hand-written fakes (clock, filesystem, process starter, emitter).
- The stub `orender` is the test binary itself (P-9).
- Tests use no network and no `git`.

**Target Platform**: macOS arm64, Linux x64 and Linux arm64. `CGO_ENABLED=0` (static on Linux;
macOS links only `libSystem` and `libresolv`, P-15).

**Project Type**: CLI, one binary with subcommands.

**Performance Goals** (targets, not gates: no test asserts them, and a miss is not a failure; the
bounded-memory property of the hashing is the one asserted, by T040's counting reader):

The tool's overhead is small against render time:

- scheduling and event writing add under 50 ms per task;
- `bundle verify` streams SHA-256 at disk speed, using bounded memory whatever the file sizes.

**Constraints**:

- No shell is ever started.
- No listening port, server or daemon.
- No external Go module.
- P × T ≤ cores for user-supplied values unless `--oversubscribe`; defaults degrade to fit (A-3).
- Every goroutine has an owner and a `context.Context`.
- Paths inside a bundle are relative, valid UTF-8, and contain no `..`, no `:` and no control
  character; they compare byte for byte (A-1).

**Scale/Scope** (sizing targets, not gates):

- Sequences of up to about 10,000 frames (one task each).
- Bundles of up to about 100,000 files and hundreds of GB.
- Up to about 64 concurrent processes on large machines.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-checked after Phase 1 design (below).*

| Principle | Check | Result |
|---|---|---|
| I. Standard library only | Every package listed above is standard library. No module enters `go.mod`. The only external program in tests is `openjd check`, already approved as D1 (an optional, skippable conformance oracle). P-8 deliberately avoids a JSON Schema module. P-9 avoids a build step. | **PASS** |
| II. Test-first (TDD) | Each FR is a test before its code. Table-driven tests: ranges, mapping, validator rules, launcher plan, exit-code mapping, verify rules. Fakes are hand-written types implementing consumer interfaces. The stub `orender` is the test binary (P-9). `schemacheck` has mutation tests, so a check cannot pass on empty input. No `git` in tests or build. No golden file is re-captured without approval. | **PASS** |
| III. SOLID | One purpose per package (Project Structure). Interfaces are declared where they are consumed: the runner declares `ProcessStarter`, `Clock`, `Emitter`, `StateStore`; the launcher declares `Executor` and `InstallLocator`. Concrete dependencies come in through constructors. No mutable package-level state, no `init()` side effects; beyond constants and sentinel errors (`errors.New` values and compiled regular expressions, which no code reassigns), the only package-level variables are two build-time constants that are never written at run time (A-5): `version` (`-ldflags -X`) and the `//go:embed` schema variable; a lookup table is a function or a `switch`, and `cmd/orender-dispatch/pkgvars_test.go` fails on any other package-level variable (T165). Liskov: each interface with more than one implementation has one shared contract suite that every implementation runs: `Emitter` (JSON Lines, human), `ProcessStarter`/`Executor` (real, fake), `StateStore` (file, fake) and `PathMapper` (identity, rules). Open/closed: farm adapters add environments, host requirements and their own submitters on top of `jobmodel.Job`, with no switch on farm kinds in the core (FR-010). | **PASS** |
| IV. Clean code | Doc comments on exported identifiers. Errors are wrapped with `%w` and classified with `errors.Is`/`errors.As` (launcher outcomes, validation rules). The scheduler goroutines are owned by `runner.Run` and cancelled through its context; every started process is waited for. No TODO without an issue number (P-14's follow-up is v2-labs/orender-dispatch#7). | **PASS** |
| V. Toolchain and gates | `go 1.25.0`, no `toolchain` line. Gates: `gofmt -l .`, `go vet ./...`, `go test -race -cover ./...`. No external linter. Builds and tests through `cpujob` at `-p 4` (`-p 2` for the end-to-end test). | **PASS** |

**Post-design re-check (after Phase 1):** PASS. The design adds no module, no shell and no global
state. Every external effect (filesystem, processes, clock, environment) goes through an injected
interface.

**Re-check after the maintainer's decisions (2026-12-17):** PASS, no change to any row. After the
analysis decisions of 2026-12-18 (A-1 to A-7): PASS. A-1 removes the one thing the standard library
cannot do (Unicode normalisation). A-5 adds the two build-time constants to row III and to
Complexity Tracking.

- **P-1 (b).** The generated `.orenderrc` is written with `os` alone, into a directory made by an
  injected `os.MkdirTemp`. It is produced by the pure `Plan` (Principle III) and tested as text
  (Principle II). It writes no file in the bundle.
- **P-15.** The binary check uses `debug/elf` and `debug/macho` (Principle I).
- **P-21.** The executable path from `os.Executable()` is injected into the runner (Principle III).
- **P-22.** Decoding uses `image/png` (Principle I).
- **P-25.** Native-code detection reads magic numbers with `os` and `debug/elf`/`debug/macho`.
- **P-27 and P-28.** P-27 is a check in the pure `Plan`, and P-28 a constant table plus an injected
  directory read; neither touches the constitution.

## Project Structure

### Documentation (this feature)

```text
specs/001-job-model-local-runner/
├── spec.md
├── plan.md                         # this file
├── research.md                     # Phase 0
├── data-model.md                   # Phase 1
├── quickstart.md                   # Phase 1
├── contracts/                      # Phase 1
│   ├── cli.md                      # subcommands, options, exit codes
│   ├── launcher.md                 # the worker-side launcher
│   ├── bundle-format.md            # layout, manifest, collect and verification rules
│   ├── template-subset.md          # supported OpenJD subset, generated template, validation rules
│   ├── path-mapping.md             # pathmapping-1.0 rules and matching
│   ├── progress-events.md          # event stream, schema 1.0.0
│   └── progress-events.schema.json # JSON Schema 2020-12 of the events
└── tasks.md                        # Phase 2 (speckit-tasks; not created here)
```

### Source code (repository root; P-7)

```text
go.mod                              # module github.com/v2-labs/orender-dispatch, go 1.25.0
cmd/orender-dispatch/
└── main.go                         # wires os.Args, stdio, real clock/fs/processes into cli.Main; exits with its code
internal/
├── cli/                            # subcommand parsing (flag), human/JSON output, exit-code mapping
├── jobmodel/                       # OpenJD template subset: types, Validate, strict JSON decode/encode, generated template
│   └── testdata/                   # valid and invalid templates
├── framerange/                     # IntRangeExpr parse/expand/canonical; ToOrender (FR-007)
├── formatstring/                   # {{Param.X}} / {{Task.Param.X}} parsing, reference listing, resolution
├── pathmap/                        # pathmapping-1.0 parse and Map
├── rib/                            # ASCII RIB tokenizer (gzip-aware), statement scanner, reference rewriter
├── bundle/                         # single purpose: the job bundle's on-disk format (layout, manifest) and its three operations, which share that format and its rules: collect, verify, show
│   └── testdata/                   # hand-made scenes in both layouts, fault fixtures
├── openrender/                     # install lookup (option, ORENDERHOME, PATH), layout dirs, version probe
├── launcher/                       # Request → Plan (argv, env, dir, outputs), execute, judge, exit code
├── procexec/                       # start an argv in a new process group, signal the group, wait, classify status; exports LookPath and TerminationSignals (A-4)
├── runner/                         # task graph, P slots, retries and back-off, timeout, cancel, resume
├── runstate/                       # state.json, atomic writes, identity, output checksums
├── progress/                       # event types, JSON Lines and human emitters; embeds the schema file
├── schemacheck/                    # JSON Schema keyword-subset validator, used by tests (P-8)
├── teststub/                       # the stub orender behaviour and the TestMain argv[0] dispatcher (P-9)
└── e2e/                            # end-to-end test against a real openRender (skipped without one; P-22)
    └── testdata/
```

**Structure decision.** A single Go module with one command under `cmd/` and single-purpose packages
under `internal/`. Dependencies between packages point one way:

```text
cli → runner, launcher, bundle, jobmodel, openrender, procexec, progress, runstate, pathmap
runner → jobmodel, formatstring, pathmap, runstate, progress, bundle, framerange
launcher → bundle, openrender, framerange, procexec
bundle → rib, jobmodel, framerange, openrender
```

No package depends on `cli`. `procexec` is the only package that calls `os/exec` and `syscall`.
Others reach it through interfaces they declare.

## Phase 0: Research

Done: [research.md](research.md). Every unknown of the Technical Context is resolved. The
maintainer decided P-1 to P-28 on 2026-12-17 (table above).

## Phase 1: Design and contracts

Done:

- [data-model.md](data-model.md);
- [contracts/cli.md](contracts/cli.md), [contracts/launcher.md](contracts/launcher.md),
  [contracts/bundle-format.md](contracts/bundle-format.md),
  [contracts/template-subset.md](contracts/template-subset.md),
  [contracts/path-mapping.md](contracts/path-mapping.md),
  [contracts/progress-events.md](contracts/progress-events.md) with
  [contracts/progress-events.schema.json](contracts/progress-events.schema.json);
- [quickstart.md](quickstart.md).

**Agent context update.** This repository's spec-kit has no agent-context update script
(`.specify/scripts/bash/` holds none), so `CLAUDE.md` was not touched. Should the maintainer want the
plan's technologies recorded there, that is a `CLAUDE.md` edit for them to approve.

## Implementation notes for the tasks stage

These are ordering and risk notes, not tasks.

1. **Build order.**
   1. The leaf packages, each red-green: `framerange`, `pathmap`, `formatstring`, `jobmodel`
      (validator, round trip, generated template, `openjd check` conformance with a skip), `rib`.
   2. `bundle` (manifest, verify, then collect).
   3. `openrender`, `procexec`, then `launcher` (plan first, as a pure function).
   4. `progress`, `schemacheck`, `runstate`, then `runner`.
   5. `cli` and `cmd`.
   6. `e2e`.
2. **Process-group tests.** Process-group behaviour (`procexec`, runner cancellation, SC-012) must
   be tested with real processes (the stub). A fake cannot prove that signals reach a grandchild.
   Keep those tests' grace periods short (≤ 1 s) through `--grace`, never by widening a tolerance.
3. **No sleeping in tests.** The back-off and timeouts use an injected clock in the runner's unit
   tests. Only the procexec and stub tests use real time, with deadlines set in the test.
4. **SC-008.** The concurrency bound is asserted with a counter the stub increments and decrements
   in a shared file under a lock file (`O_EXCL`). It never reads `ps`.
5. **Static linking.** The static-link check (P-15) runs `go build -buildvcs=false` from a test.
   It goes through the same `cpujob` invocation as the rest of the suite. Every `go build` in tasks
   and docs carries `-buildvcs=false` (P-26), so no build calls `git`. Implement should also
   confirm that `go test` does not stamp VCS information, for example by running one package's
   tests with a `PATH` that holds no `git`.
6. **The per-attempt directory (P-1, P-27).**
   - Test that the directory is removed on every outcome: success, each failure kind and
     cancellation.
   - Test the refusal of an install directory that cannot be written as a search-path element
     (exit 3).
   - Test the refusal of an install with no home, or with no `shaders`, `displays` or `geometry`
     directory (exit 20, no file, no process).
   - The end-to-end test makes its direct `orender -f n` reference runs through the same generated
     file and environment (research R1), so a customised `.orenderrc` on the test machine cannot
     make them differ.
7. **Native code (P-25, P-28).** `display-type` compares against the standard types: the install's
   when collect or `bundle verify` finds one, else the built-in list in
   [contracts/bundle-format.md](contracts/bundle-format.md). Table tests cover both sources and the
   case-sensitive match.
8. **Flags are recomputed (A-2).** The RIB scan that `bundle verify` already runs also yields the
   procedural and native flags, and the file scan yields the Mach-O, ELF and library-name ones, so
   `run` gets them from its own preflight verify at no extra pass. A hand-edited manifest with empty
   flags is a red test before the recomputation exists.
9. **Shared contract suites (constitution III, Liskov).** Each interface with more than one
   implementation has one suite that runs against every implementation, written before the second
   implementation: `Emitter`, `ProcessStarter`/`Executor`, `StateStore`, `PathMapper`.
10. **Static scans (no shell, no listener, no `git`, static linking).** The AST scans (all in
    `cmd/orender-dispatch`'s tests, so no package is added) share one walking helper,
    `astscan_test.go`, so a rule change is made once; the static-link check
    inspects the cross-built linux/amd64 and linux/arm64 binaries as well as the host's.

## Complexity Tracking

No new violation. Two entries record an already-approved exception and a documented reading of a
rule, for traceability only:

| Violation | Why needed | Simpler alternative rejected because |
|---|---|---|
| External tool `openjd check` (openjd-cli, Apache-2.0, maintained by the OpenJD project, AWS) run by one test, skipped when absent | An independent check that the generated templates conform to OpenJD (FR-011, SC-001) | The Go validator alone checks the tool against its own reading of the specification. Already approved by the maintainer as D1. It is a test oracle only and never enters `go.mod` or the binary. |
| Two package-level variables (A-5): `var version = "dev"` in `cmd/orender-dispatch`, and the `//go:embed` variable holding the progress schema in `internal/progress` | `-ldflags -X` can only set a package-level string, and `//go:embed` can only fill a package-level variable; both are build-time constants, set once before `main` runs and never written at run time | Reading the version from `debug.ReadBuildInfo` (rejected: P-26 builds with `-buildvcs=false`, so it carries no version); generating the schema as Go source (rejected: a code generator, and a second copy that can drift). Neither is mutable state in the sense of Principle III: no function writes it, and tests read it through a function (`progress.Schema()`; the version passed into `cli.Main`). The exception is enforced, not trusted: a test over the module's source (T165) fails on any other package-level variable, so a read-only lookup table cannot return as a variable (it is a function or a `switch`, T166). |
