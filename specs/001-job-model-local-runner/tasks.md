---
description: "Task list for Spec 001: job model (OpenJD), job bundle, path mapping and local runner"
---

# Tasks: Job model (OpenJD), job bundle, path mapping and local runner

**Input**: Design documents from `specs/001-job-model-local-runner/`: [plan.md](plan.md) (decisions P-1 to P-28, approved), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md).

**Prerequisites**: plan.md, spec.md. The constitution (`.specify/memory/constitution.md`) and `CLAUDE.md` ("Spec-kit agent rules") apply to every task.

**Tests**: Requested. Constitution Principle II (Test-First, NON-NEGOTIABLE) applies: every implementation task is preceded by a test task that fails first for the predicted reason.

**Organization**: Setup, Foundational, one phase per user story in the spec's order (P1: US1 to US3, P2: US4 to US6, P3: US7), then Polish. The maintainer commits once per phase, so every phase ends green: the four gates listed in its last task pass.

## Format: `- [ ] T### [P?] [Story?] Description with file path`

- **[P]**: touches different files from every other task of its group and depends on no unfinished task. A test task and the implementation task that makes it pass are never [P] with each other.
- **[US#]**: the user story. Setup, Foundational and Polish tasks carry none.
- Paths are relative to the worktree root `W`. A citation such as `data-model.md` `Job.Name` points at that entity field in [data-model.md](data-model.md); the task implements or tests the field's canonical rule and does not restate it.

## Conventions (every task)

- **Worktree.** `W=/Volumes/Projects/Development/CLI/orender-dispatch-worktrees/001-job-model-local-runner`. Do not `cd` (GVM's hook is broken in zsh): use `go -C "$W" ...`, absolute paths and `git -C`. Edit nothing in the main checkout.
- **Language and dependencies.** Go 1.25 minimum, standard library only (constitution I). No external module, no linter, no code generator. Tests and the build never call `git`, never touch the network.
- **Red then green.** A test task writes the table-driven test (standard `testing` package, hand-written fakes) and the minimal compiling stub of the code under test (signatures only, bodies return a sentinel error or the zero value). It then runs the package and confirms the test fails **by assertion**, for the reason the task names, not by a compile error. The implementation task makes it pass with the smallest code, then refactors with the tests green. A stub is replaced, never left beside the real code.
- **No test that can pass on empty input.** Every test asserts that its table is non-empty and that it read at least one line, event, file or process record before it compares (Principle II). Where a checker or validator is itself under test, a mutation case must make it fail.
- **Run one package** (red and green runs): `~/.claude/bin/cpujob <task-id>-<pkg> go -C "$W" test -p 4 -race -cover ./internal/<pkg>`. Long runs use `-p 2`. Never run a built test binary directly. A test run is already inside `cpujob`: no test may call `cpujob` itself (one machine-wide lock: it would deadlock).
- **Builds** always carry `-buildvcs=false` (P-26): `~/.claude/bin/cpujob <label> go -C "$W" build -p 4 -buildvcs=false ./...`.
- **Phase gates** (the last task of each phase writes them out with its own label): `gofmt -l "$W"` prints nothing; `~/.claude/bin/cpujob <label>-vet go -C "$W" vet -p 4 ./...` is clean; `~/.claude/bin/cpujob <label>-test go -C "$W" test -p 4 -race -cover ./...` passes; `~/.claude/bin/cpujob <label>-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds.
- **Never** widen a tolerance, disable a test, or re-capture a golden file to get green. An existing test or golden file that must change needs the maintainer's approval, one change at a time with the diff shown (constitution II).
- **No task here files a GitHub issue.** The follow-up for openRender Spec 067 progress forwarding already exists: v2-labs/orender-dispatch#7. Code comments that refer to it use that number.
- **Event, exit-code and rule names** are the ones in the contracts; a test compares them as strings from the contract, never from the code under test.

---

## Phase 1: Setup

**Purpose**: confirm the toolchain and lay out the package skeleton of P-7. No behaviour.

- [ ] T001 Confirm `go.mod` declares `go 1.25.0` with no `toolchain` line and `.go-version` holds `go1.25.11`; run `go -C "$W" version` and record that it reports go1.25.x. Stop and ask if any of the three differs (constitution V).
- [ ] T002 Create one `doc.go` per package of P-7, each holding only `package <name>` and a package comment that states the package's single purpose (constitution III): `internal/cli/doc.go`, `internal/jobmodel/doc.go`, `internal/framerange/doc.go`, `internal/formatstring/doc.go`, `internal/pathmap/doc.go`, `internal/rib/doc.go`, `internal/bundle/doc.go`, `internal/openrender/doc.go`, `internal/launcher/doc.go`, `internal/procexec/doc.go`, `internal/runner/doc.go`, `internal/runstate/doc.go`, `internal/progress/doc.go`, `internal/schemacheck/doc.go`, `internal/teststub/doc.go`, `internal/e2e/doc.go`. `internal/procexec` is the only package that will import `os/exec` and `syscall`; say so in its comment.
- [ ] T003 Phase 1 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p1-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p1-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p1-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: the module builds with the sixteen empty packages and every gate passes.

---

## Phase 2: Foundational (blocking prerequisites)

**Purpose**: the shared leaf libraries that every story consumes. They are placed here because the code blocks every story: US1's `collect` writes `template.json` and `verify` runs the job-model validator (so `jobmodel`, its generator, `framerange`, `formatstring` and `rib` are needed), `collect` probes the installed version (so `openrender` and a minimal `procexec` are needed), and every subcommand needs the `cli` skeleton. US2's own phase therefore holds only what is not needed earlier (see Dependencies).

**CRITICAL**: no user story starts before this phase's gates pass.

### Frame ranges (`internal/framerange`)

- [ ] T004 [P] Test `Parse`, `List` and `Canonical` in `internal/framerange/parse_test.go` (plus the compiling stub `internal/framerange/framerange.go`): single `n`, `a-b`, `a-b:s`, comma lists with spaces around elements, a negative step that counts down, the shortest canonical form (`1-9:2`), and errors that name the offending element (empty, non-integer, step 0, overlapping elements, trailing comma), after `data-model.md` `List` and research R5 (P-17: the full OpenJD `IntRangeExpr`). Red: every success case fails on the stub's "not implemented" error.
- [ ] T005 Implement `Parse`, `List` (the sorted `[]int`; overlapping elements are a parse error) and `Canonical` in `internal/framerange/framerange.go` until T004 passes.
- [ ] T006 Test `ToOrender` in `internal/framerange/toorender_test.go` with hand-written expectations (FR-007, SC-002, spec US2 scenario 3): `5` gives `5`, `1-10` gives `1:10`, `1-10:2` gives `1:2:10`; it rejects an empty string, a non-integer, a comma list, a zero or negative step and `a > b`, each with a reason substring, after `data-model.md` `ToOrender`. Red: the stub returns an error for every input, so the three success cases fail.
- [ ] T007 Implement `ToOrender` in `internal/framerange/toorender.go` until T006 passes. It is the single conversion function the launcher calls.

### Format strings (`internal/formatstring`)

- [ ] T008 [P] Test `internal/formatstring/formatstring_test.go` (plus stub `internal/formatstring/formatstring.go`): parse `{{Param.X}}`, `{{RawParam.X}}`, `{{Task.Param.X}}`, `{{Task.RawParam.X}}` and `{{Session.*}}`; `References(text)` lists each reference with its scope; `Resolve(text, lookup)` where `lookup` is an interface declared in the package; an unclosed `{{`, an empty name and an unknown scope are errors that name the offset; text with no reference is returned unchanged (research R5). Red: stub parses nothing, so every reference case fails.
- [ ] T009 Implement `internal/formatstring/formatstring.go` until T008 passes.

### Job model (`internal/jobmodel`)

- [ ] T010 [P] Test the codec in `internal/jobmodel/codec_test.go`, with hand-written templates in `internal/jobmodel/testdata/valid/render-prestep.json` (the template of [contracts/template-subset.md](contracts/template-subset.md), a shader and a texture pre-step) and `internal/jobmodel/testdata/valid/render-only.json` (frame step only): strict decode, encode, and the round trip decode(encode(job)) equal to job (FR-001, FR-002, FR-009); an unknown field is an error naming its JSON path; `$schema` is accepted and dropped; an `INT` value decodes from a JSON number or an integer string (`data-model.md` `ParameterDefinition.Default`, `ParameterDefinition.AllowedValues`); optional fields round-trip as absent, not as zero (`data-model.md` `Job.Description`, `Step.Description`). Stub types in `internal/jobmodel/types.go`. Red: decode of a valid file returns the stub's error.
- [ ] T011 Implement the types for `Job`, `ParameterDefinition`, `Value`, `Step`, `ParameterSpace`, `TaskParameter`, `StepScript`, `Action`, `Cancelation`, `Environment`, `EnvironmentScript` and `HostRequirements` in `internal/jobmodel/types.go` and `internal/jobmodel/value.go`, and strict decode and encode in `internal/jobmodel/decode.go` and `internal/jobmodel/encode.go`, one Go field per template field as in `data-model.md` section 1, until T010 passes. `SpecificationVersion` is always `jobtemplate-2023-09` (`data-model.md` `Job.SpecificationVersion`). Decode keeps `extensions` and a `CHUNK[INT]` task-parameter type in the model so that `Validate` reports rule `chunking` with its JSON path; every other unsupported field is a decode error.
- [ ] T012 Test the structural validation rules in `internal/jobmodel/validate_structure_test.go`, with one invalid template per rule id of [contracts/template-subset.md](contracts/template-subset.md) ("Validation rules") under `internal/jobmodel/testdata/invalid/`: `name.json`, `identifier.json`, `duplicate-step.json`, `duplicate-parameter.json`, `unknown-dependency.json`, `cycle.json` (rule `dependency-cycle`, the name the quickstart uses), `no-script.json`, `path-default.json`, `type-mismatch.json`, `limit.json`, `frame-step.json`, `chunking.json`, `unsupported.json`. Each case asserts the returned `ValidationError.Rule` and `ValidationError.Path` (`data-model.md` `ValidationError.Path`, `ValidationError.Rule`) against hand-written values, and that `Validate` returns every violation of a template that has several (`errors.Join`). Constrained fields to cover: `data-model.md` `Job.Name`, `Job.Parameters`, `Job.Steps`, `ParameterDefinition.Name`, `ParameterDefinition.Type`, `ParameterDefinition.Default` (a `PATH` default is relative and does not escape the template directory), `ParameterDefinition.MinValue`, `ParameterDefinition.MaxValue`, `ParameterDefinition.MinLength`, `ParameterDefinition.MaxLength`, `ParameterDefinition.ObjectType`, `ParameterDefinition.DataFlow`, `Step.Name`, `Step.Dependencies`, `ParameterSpace.TaskParameterDefinitions`, `TaskParameter.Type` (`INT` only), `Action.Command`, `Action.Timeout`, `Cancelation.Mode`, `Cancelation.NotifyPeriodInSeconds`. Job-level rules: exactly one frame step, every other step a pre-step, the frame step depends on every pre-step (FR-004), no cycle. Red: the stub `Validate` returns nil, so every invalid case fails on "expected an error".
- [ ] T013 Implement `Validate` and `ValidationError` in `internal/jobmodel/validate.go` until T012 passes; `Rule` values are the fixed string constants of the contract. Environment and host-requirement rules are not part of this task (US2).
- [ ] T014 Test the reference and range rules in `internal/jobmodel/validate_refs_test.go` with `internal/jobmodel/testdata/invalid/unknown-reference.json`, `reference-scope.json` and `range.json`: `{{Param.X}}` naming no parameter (`unknown-reference`), `Task.*` or `Session.*` in `name` or in a task `range` (`reference-scope`), a `range` that does not parse as an `IntRangeExpr` after `Param` substitution or is not an integer range (`range`), after `data-model.md` `TaskParameter.Range` and `Job.Name` (a format string limited to `Param.*`); a valid `{{Param.Frames}}` range must pass. Red: the references are not checked yet, so each invalid case fails on "expected an error".
- [ ] T015 Implement the reference and range checks in `internal/jobmodel/validate_refs.go`, using `internal/formatstring` and `internal/framerange`, until T014 passes.
- [ ] T016 Test the generated template in `internal/jobmodel/generate_test.go` (stub `internal/jobmodel/generate.go`): `NewRenderJob(spec)` for a spec with shader and texture pre-steps equals the hand-written `internal/jobmodel/testdata/valid/render-prestep.json` after decode; with neither pre-step it equals `render-only.json`; the six parameters of FR-003 with their types, `objectType`, `dataFlow` and relative defaults (`.`, `output`, `generated`), `GeneratedDir` as the third `PATH` parameter (P-5), `OpenRenderHome` a `STRING` defaulting to `auto` (P-13); each pre-step is a step of its own and the frame step lists them in `dependsOn` (FR-004, FR-005); no GI step; the frame step has one `INT` task parameter `Frame` with `range` `{{Param.Frames}}`, no `CHUNK[INT]`, no `extensions` (FR-006); `command` is the bare name `orender-dispatch` (FR-012); every step has `NOTIFY_THEN_TERMINATE` with `notifyPeriodInSeconds` 30 and no `timeout` (P-2); the output validates with no error. Red: the stub returns an empty job.
- [ ] T017 Implement `NewRenderJob` and its `RenderJobSpec` in `internal/jobmodel/generate.go` until T016 passes. Pre-steps are present only when the spec lists shader or texture jobs.

### openRender installation (`internal/openrender`)

- [ ] T018 [P] Test `Locate` in `internal/openrender/locate_test.go` (stub `internal/openrender/locate.go`) with a fake `Getenv`, `LookPath` and `StatFS` declared in the package (constitution III), after research R2 and `data-model.md` `Install.Home`, `Install.Layout`, `Install.SearchDirs`, `Install.Orender`: lookup order option, then `ORENDERHOME`, then `orender` on `PATH`; the value `auto` means "not given"; self-contained layout (`<home>/bin/orender`) and FHS layout (home ending in `share/openRender`, `orender` in `<prefix>/bin`, displays, procedurals and modules under `<prefix>/lib/openRender` or `lib64`); a home derived from the `PATH` hit (`<X>` when `<X>/shaders` exists, else `<X>/share/openRender`); `SearchDirs` for all six kinds, `textures`, `ribs` and `procedurals` present even when absent; `ErrNotFound` text names the three places searched (FR-019); `ErrIncomplete` (P-27) names each missing item: no home or layout, or no `shaders`, `displays` or `geometry` directory. Red: stub finds nothing, so the success cases fail.
- [ ] T019 Implement `Locate`, `Install`, `ErrNotFound` and `ErrIncomplete` in `internal/openrender/locate.go` until T018 passes.
- [ ] T020 [P] Test `ProbeVersion` in `internal/openrender/version_test.go` (stub `internal/openrender/version.go`) with a fake `Runner` declared in the package: parse the version from the second `-v` line anchored on `Open Rendering Tools (\S+) \(` (research R2); a line that does not match is an error; the runner is asked for argv `[orender, -v]`, stdin from `/dev/null` and a 10 s timeout (assert the arguments the fake received); a runner failure is wrapped. Red: stub returns an empty version.
- [ ] T021 Implement `ProbeVersion` in `internal/openrender/version.go` until T020 passes.

### RIB reader (`internal/rib`)

- [ ] T022 [P] Test the scanner in `internal/rib/scan_test.go` (stub `internal/rib/scan.go`): ASCII RIB tokens (numbers, strings with `\"` escapes, arrays, comments, parameter-list names such as `"string texturename"`); statements `FrameBegin`, `FrameEnd`, `Display`, `ReadArchive`, `Option "searchpath"`, `Procedural`, the `Make*` family, and string parameters of any statement, each with its 1-based line and the byte span of every string token (research R4); a gzip file is read through `compress/gzip` when it starts with the gzip magic bytes; **binary RIB** (a byte of 0x80 or above outside a string) is rejected with a reason naming the offset. Red: the stub returns no statements, so every statement assertion fails (each case asserts at least one statement was read).
- [ ] T023 Implement the tokenizer and statement scanner in `internal/rib/scan.go` until T022 passes.
- [ ] T024 Test the rewriter in `internal/rib/rewrite_test.go` (stub `internal/rib/rewrite.go`): `Rewrite(src, dst, fn)` where `fn` sees the statement and the string token and may return a replacement; with a `fn` that changes nothing the output is byte-identical to the input (plain and gzip, the gzip case compared after decompression, and the output is gzip again); a replacement changes only that token's bytes and keeps its escapes valid; the rewriter reports each change it made (line and old and new value). Red: the stub copies nothing.
- [ ] T025 Implement `Rewrite` in `internal/rib/rewrite.go` until T024 passes.

### Minimal process execution (`internal/procexec`) and the stub (`internal/teststub`)

- [ ] T026 Test the stub in `internal/teststub/teststub_test.go` (stub `internal/teststub/teststub.go`), after plan P-9 and research R8: `Dispatch(mains map[string]func(args []string) int) (handled bool, code int)` runs the main registered for `filepath.Base(os.Args[0])`; `TestMain` of the package calls it, and a helper `LinkTools(t, dir, names...)` creates symlinks named `orender` and `orender-dispatch` to `os.Args[0]` in a directory the test puts first on `PATH`. The stub `orender` reads a small JSON script file named by `TESTSTUB_SCRIPT`: exit code, files to write (and empty files), hang, die by a signal, ignore SIGTERM, spawn a grandchild that records its pid, print the two `-v` lines, and record its argv, working directory and a chosen set of environment variables to `TESTSTUB_RECORD`. `teststub` never imports `cli` (the mains come in as parameters), so runner and launcher tests cannot form an import cycle. Red: the stub exits 0 and writes nothing, so each scripted behaviour assertion fails (the test asserts the record file exists and holds at least one entry).
- [ ] T027 Implement `internal/teststub/teststub.go` and `internal/teststub/script.go` until T026 passes.
- [ ] T028 Test `Run` in `internal/procexec/run_test.go` (stub `internal/procexec/run.go`) with real processes through T027 (its own `TestMain`): `Run(ctx, Spec{Argv, Env, Dir, Timeout})` starts an argument vector with stdin from `/dev/null` (the stub reports an immediate EOF on stdin), captures stdout and stderr, returns a `Status` (exit code, signal name, timed out), and an adapter returns the captured stdout in the shape `openrender`'s `Runner` interface asks for; a missing program gives an error `errors.Is` `ErrNotFound`; a deadline kills the process and reports `TimedOut`; the environment is exactly the one given. Red: the stub starts nothing.
- [ ] T029 Implement `Run`, `Spec`, `Status` and `ErrNotFound` in `internal/procexec/run.go` and `internal/procexec/status.go` until T028 passes. No shell is started (FR-018, FR-048). Add the adapter that satisfies `openrender`'s `Runner` interface in `internal/procexec/openrender_runner.go`.

### Command-line skeleton (`internal/cli`, `cmd/orender-dispatch`)

- [ ] T030 Test the skeleton in `internal/cli/cli_test.go` (stub `internal/cli/cli.go`): `Main(args, io, deps) int` with an in-memory stdin, stdout and stderr; an unknown subcommand and an unknown option exit 2; an option placed after an operand exits 2 with a message that says options must precede operands (P-16); `--help` on the tool and on a subcommand prints usage on stdout and exits 0; the eight exit codes 0 to 7 are named constants with the meanings of [contracts/cli.md](contracts/cli.md) (the test compares the numbers it reads from that table, hand-copied); `version` prints the tool's version (default `dev`), the Go version, the target and progress schema version `1.0.0`, and `version --json` prints one JSON object (P-26); subcommands are registered in a table (open/closed: adding one edits no switch). Red: the stub returns 0 for everything, so each non-zero expectation fails.
- [ ] T031 Implement `internal/cli/cli.go`, `internal/cli/exitcode.go`, `internal/cli/usage.go`, `internal/cli/version.go`, with one `flag.FlagSet` per subcommand and long options only (P-16), and write `cmd/orender-dispatch/main.go`: it passes `os.Args`, the real standard streams and the real dependencies into `cli.Main` and exits with its code. The only package-level variable is `var version = "dev"` in `cmd/orender-dispatch/main.go`, the target of `-ldflags "-X main.version=<v>"`; it is read once and passed to `Main` (no other mutable package state). Until T030 passes.
- [ ] T032 Phase 2 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p2-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p2-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p2-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: the leaf libraries and the skeleton pass; `go -C "$W" build -p 4 -buildvcs=false -o <scratch>/orender-dispatch ./cmd/orender-dispatch` produces a binary whose `version` and `--help` work.

---

## Phase 3: User Story 1 - Assemble and verify a job bundle (Priority: P1)

**Goal**: collect RIB and assets into a job bundle laid out as an AWS Deadline Cloud job bundle, and verify it.

**Independent Test**: collect the per-frame fixture, verify it (exit 0); change one file, delete another, add a third; verify reports all three in one run (exit 3); move the bundle and verify again with no edit (SC-006, SC-009).

In this phase the manifest's `procedurals` and `native` lists are written empty; US6 fills them.

### Fixtures (hand-made producer inputs, tests build bundles from them)

- [ ] T033 [P] [US1] Create `internal/bundle/testdata/scene-per-frame/` with `shot.0001.rib`, `shot.0002.rib`, `shot.0003.rib` (each with `FrameBegin`, a `Display` writing `output/shot.#4f.tif` under `output/`, `ReadArchive "set.rib"`, a string parameter naming `wood.tex`), `set.rib`, `wood.tex` (a few bytes: the tool never decodes it) and `wood.sl` (a shader source). Absolute-path inputs are built at run time into `t.TempDir()` by the tests, never stored.
- [ ] T034 [P] [US1] Create `internal/bundle/testdata/scene-sequence/scene.rib` (three `FrameBegin` blocks, `Display "output/seq.#3f.tif"`) and its archive `set.rib`.
- [ ] T035 [P] [US1] Create the three fault inputs the quickstart names under `internal/bundle/testdata/`: `display-outside/` (a `Display` writing `/tmp/x.tif`), `sequence-no-framebegin/` (a sequence RIB with no `FrameBegin`), `absolute-path/` (a statement the collector does not rewrite, holding an absolute path outside every shared root).

### Manifest and layout (`internal/bundle`)

- [ ] T036 [US1] Test the manifest in `internal/bundle/manifest_test.go` (stub `internal/bundle/manifest.go`): write then read gives an equal value; an unknown field is an error; `procedurals` and `native` are written as `[]`, never `null`; `directories` holds `output`, `generated` and `run` with `contents: "ignored"`. Constrained fields, each asserted: `data-model.md` `Manifest.format`, `Manifest.version`, `Manifest.openrender_version`, `Manifest.scene.layout`, `Manifest.scene.pattern`, `Manifest.scene.padding`, `Manifest.scene.file`, `Manifest.frames`, `Manifest.outputs` (every frame of `frames` has a non-empty entry; no output path under two frames), `Manifest.directories`, `Manifest.files` (sorted, the manifest does not list itself), `FileEntry.path` (relative, slash-separated, NFC, no `..`, no `:`, no control character), `FileEntry.size`, `FileEntry.sha256` (lowercase hexadecimal), `Manifest.shared_roots`, `Manifest.presteps.shaders`, `Manifest.presteps.textures`. Red: the stub reads nothing.
- [ ] T037 [US1] Implement `internal/bundle/manifest.go` and the fixed layout names of FR-020 in `internal/bundle/layout.go` until T036 passes.
- [ ] T038 [US1] Test the scan in `internal/bundle/scan_test.go` (stub `internal/bundle/scan.go`) over a fake `fs.FS`: it lists every file outside `output/`, `generated/` and `run/` with size and SHA-256 (a hand-written SHA-256 of `abc`); the fake records every path opened and the test asserts none lies under the three ignored directories (FR-024); hashing reads in chunks of at most 1 MiB, asserted with a counting reader over a 16 MiB synthetic stream (bounded memory, plan Performance Goals). Red: the stub lists nothing.
- [ ] T039 [US1] Implement `internal/bundle/scan.go` (streaming SHA-256, `io.Copy` with a fixed buffer) until T038 passes.

### Display names and expected outputs (P-4)

- [ ] T040 [US1] Test `Display` name expansion in `internal/bundle/display_test.go` (stub `internal/bundle/display.go`): `#f`, `#4f` (zero-padded to the width), `#d`, `#p`, `#P`, `##` expand and a leading `+` is stripped, to concrete paths relative to the bundle root (research R4); `#s`, `#n`, `#h` and `#f` in a per-frame RIB without `FrameBegin` are reported as rule `display-stub`; type `framebuffer` as `display-framebuffer`; a frame with no `Display` as `no-display`; a path not under `output/` after expansion as `display-outside-output`. Hand-written expectations. Red: the stub expands nothing.
- [ ] T041 [US1] Implement `internal/bundle/display.go` until T040 passes.

### Verification (`bundle verify`)

- [ ] T042 [US1] Test the file rules in `internal/bundle/verify_files_test.go` (stub `internal/bundle/verify.go`, `internal/bundle/report.go`) with bundles built in `t.TempDir()` from T033: `missing`, `changed`, `unreferenced` (`manifest.json` excepted) are all reported by one call, with the exact paths of the three seeded faults (FR-026, SC-006); the contents of the three ignored directories are never opened; `asset_references.json` is accepted and its absolute paths are not reported (P-3); a bundle copied to another directory still verifies, with no edit (spec US1 scenario 6, SC-009); `Report.Valid()` after the faults is false and `Report.Missing`, `Report.Changed`, `Report.Unreferenced` hold one entry each (`data-model.md` `Report`). Red: the stub reports a valid bundle, so the fault cases fail.
- [ ] T043 [US1] Implement the file rules, `Report` and `Verify` in `internal/bundle/verify.go` and `internal/bundle/report.go` until T042 passes.
- [ ] T044 [US1] Test the RIB and template rules in `internal/bundle/verify_rib_test.go` (bundles written by a helper `writeBundle(t, files)`): every rule id of [contracts/bundle-format.md](contracts/bundle-format.md) "Verification rules" that is not a file rule: `absolute-path` (file, line, statement and path reported; a path under a `shared_roots` entry is accepted; `template.json` and `parameter_values.json` are scanned too), `display-outside-output`, `display-stub`, `display-framebuffer`, `no-display`, `sequence-without-framebegin` (spec US1 scenario 4), `output-collision`, `make-statement` (P-11), `path-character`, `archive-name-length` (256 bytes or more), `binary-rib`, `frames-mismatch`, `template` (the job-model validator's errors with their JSON paths in `Report.TemplateErrors`); the fixtures T035 each fail with the rule the quickstart names; all violations of one bundle are reported in the same pass. Red: the stub verifier reports none of them.
- [ ] T045 [US1] Implement `internal/bundle/verify_rib.go` (using `internal/rib`, T041 and `internal/jobmodel`) until T044 passes.

### Collect (`bundle collect`)

- [ ] T046 [US1] Test copying and rewriting in `internal/bundle/collect_rewrite_test.go` (stub `internal/bundle/collect_rewrite.go`), after [contracts/bundle-format.md](contracts/bundle-format.md) "Collect" and FR-027: absolute references are rewritten to the copy's bundle-relative path in exactly three places (the name of a `ReadArchive`; each absolute element of an `Option "searchpath"` value, leaving `&`, `@`, `.` and `%VAR%` as written; a string parameter of any statement whose value is an absolute path to an existing file); every other absolute path is left as written; the files are copied into `scene/`, `textures/` or `shaders/`; archives are followed transitively; a gzip RIB is rewritten and written back compressed; a RIB with nothing to rewrite is copied byte for byte; no scene RIB is written by the tool. The input trees are built in `t.TempDir()` with absolute paths of that directory. Red: the stub copies nothing.
- [ ] T047 [US1] Implement `internal/bundle/collect_rewrite.go` (using `rib.Rewrite`) until T046 passes. Two referenced files that would land on the same bundle path: collect fails with an error naming both sources, and the test for it is part of T046.
- [ ] T048 [US1] Test assembly in `internal/bundle/collect_test.go` (stub `internal/bundle/collect.go`) with a fake `openrender.Runner`: collecting T033 gives `template.json` (from `jobmodel.NewRenderJob`, FR-002), `parameter_values.json` holding `Frames` (canonical), `ThreadsPerTask` and `OpenRenderHome` `auto` and none of `BundleRoot`, `OutputDir`, `GeneratedDir` ([contracts/bundle-format.md](contracts/bundle-format.md)), the manifest with layout `per-frame`, pattern and padding, frames `1-3`, the concrete `outputs` of every frame (P-4), and the listed files; collecting T034 with `--layout sequence` gives `scene.file`; `--frames` restricts the frames recorded; `--shader` and `--texture` add `presteps` entries and the matching pre-steps in the template; `--shared-root` is recorded; the manifest's openRender version is the override or the probed one, and neither is `ErrNoVersion` (exit 7, P-18); `--out` that exists and is not empty is refused; collect ends by running verify, and a bundle from T035 fails with the rule named in the quickstart and still leaves the inspectable directory (exit 3). Cites `data-model.md` `Manifest.scene.layout`, `Manifest.outputs`, `Manifest.frames`, `Manifest.openrender_version`. Red: the stub writes no bundle.
- [ ] T049 [US1] Implement `internal/bundle/collect.go` until T048 passes.
- [ ] T050 [US1] Test `Show` in `internal/bundle/show_test.go` (stub `internal/bundle/show.go`): job name, frames, layout, pre-steps, parameters with their values, openRender version, flagged procedurals, file count and total size, for a collected bundle, as a typed value that renders to text and to JSON; an unreadable bundle is an error. Red: stub returns the zero summary.
- [ ] T051 [US1] Implement `internal/bundle/show.go` until T050 passes.

### Command line

- [ ] T052 [US1] Test `bundle collect`, `bundle verify` and `bundle show` in `internal/cli/bundle_test.go` (stub registration in `internal/cli/bundle.go`) through `cli.Main`, after [contracts/cli.md](contracts/cli.md): every option of the collect table; `--json` prints one JSON object on stdout; the report text goes to stdout and diagnostics to stderr; exit codes 0, 2 (missing `--out`, an option after an operand), 3 (verify fails, collect's own verify fails), 7. The independent test of US1 is one table case: collect T033, verify (exit 0), change one file, delete another, add a third, verify (exit 3, all three reported by name), restore, move the bundle, verify (exit 0) (SC-006, SC-009). Red: the registered stub subcommands exit 0 and print nothing, so the exit-3 and report assertions fail.
- [ ] T053 [US1] Implement `internal/cli/bundle.go` (the three subcommands, over `internal/bundle`, `internal/openrender` and the real `procexec` runner) until T052 passes.
- [ ] T054 [US1] Phase 3 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p3-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p3-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p3-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US1 is independently demonstrable: quickstart section 4 runs by hand against the built binary (collect, verify, show, three seeded faults, relocation).

---

## Phase 4: User Story 2 - A valid, farm-neutral job template (Priority: P1)

**Goal**: the template is the one contract every farm adapter consumes: validated in Go, accepted by `openjd check`, extensible by adapters without a second model.

**Independent Test**: construct jobs through the model types, serialise, decode, compare, validate; run `openjd check` over every generated template where it is installed (skip with the visible reason otherwise).

The model, the validator, the generator and `ToOrender` already exist (Phase 2: US1 needs them). Their tests cover US2 scenarios 1 to 5 (see Traceability). This phase adds what no earlier story needs.

- [ ] T055 [P] [US2] Test the farm-adapter additions in `internal/jobmodel/extend_test.go` and `internal/jobmodel/testdata/valid/adapter-additions.json` (FR-010): a generated job with `jobEnvironments`, `stepEnvironments` and `hostRequirements` added through the exported types validates and round-trips equal; invalid additions are rejected with the rule ids and JSON paths of the contract: `data-model.md` `Job.JobEnvironments` (names unique across job and step environments), `Environment.Variables` (at least one of `Script` and `Variables`; variable names `[A-Za-z_][A-Za-z0-9_]*`, 1 to 256 characters), `HostRequirements` (at most 50 entries; names checked), `Cancelation.NotifyPeriodInSeconds` (allowed only with `NOTIFY_THEN_TERMINATE`). No second job-model type is introduced by the test. Red: the structural validator ignores environments, so the invalid cases fail on "expected an error".
- [ ] T056 [US2] Implement the environment and host-requirement rules in `internal/jobmodel/validate_env.go` until T055 passes.
- [ ] T057 [P] [US2] Add the conformance test `internal/jobmodel/conformance_test.go` (FR-011, SC-001): it builds a non-empty table of generated templates (no pre-step, shader pre-step, texture pre-step, both, `Frames` of several shapes), writes each to `t.TempDir()`, requires `Validate` to accept it, then runs `exec.LookPath("openjd")`; when found it runs `openjd check <file>` as an argument vector and requires exit 0; otherwise it calls `t.Skip("openjd not installed: conformance check skipped (install openjd-cli to run it)")`, the exact text of [contracts/template-subset.md](contracts/template-subset.md). A mutation case feeds `openjd check` (or, when absent, a fake runner) a template with `extensions: ["TASK_CHUNKING"]` and requires rejection. Expected: passes or skips visibly; a failure is a generator bug, and gets its own red test in Phase 2's files before it is fixed.
- [ ] T058 [US2] Test `template validate` in `internal/cli/template_test.go` (stub `internal/cli/template.go`) through `cli.Main`: `internal/jobmodel/testdata/valid/render-prestep.json` exits 0; `internal/jobmodel/testdata/invalid/cycle.json` exits 3 and names `steps[...].dependencies` with rule `dependency-cycle` (the quickstart section 3 commands); every error line carries its JSON path; `--json` prints one object listing `{path, rule, message}` per error; an unreadable file exits 3. Red: the stub exits 0.
- [ ] T059 [US2] Implement `internal/cli/template.go` until T058 passes.
- [ ] T060 [US2] Phase 4 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p4-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p4-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p4-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US2 is independently demonstrable (quickstart section 3); the conformance test either passed or printed its skip reason.

---

## Phase 5: User Story 3 - Run a bundle on the local machine (Priority: P1)

**Goal**: `orender-dispatch run <bundle>` runs the pre-steps, then the frame tasks with bounded concurrency, each through the launcher, and judges each task by exit status and outputs.

**Independent Test**: run stub-backed bundles through every outcome (exit 0, 1, 255, signal, timeout, missing output, cancellation) and assert the reasons, the order and the bound; the real-openRender comparison (SC-003) is in the Polish phase. This phase runs one attempt per task; retries are US4.

### Process groups and a fuller stub

- [ ] T061 [US3] Test process groups in `internal/procexec/group_test.go` (stub `internal/procexec/group.go`) with real processes through the stub: `Start` puts the child in its own process group with stdout and stderr connected straight to given files (P-19); `Signal` reaches a grandchild the stub spawned (its recorded pid is gone after SIGKILL to the group: a fake cannot prove this, plan note 2); `Wait` reports exit code or signal; `Terminate(grace)` sends SIGTERM and, only if the group is still alive after `grace`, SIGKILL; a stub that ignores SIGTERM proves the escalation, one that exits on SIGTERM proves SIGKILL is not sent; grace periods in these tests are at most 1 s. Red: the stub's `Start` returns an error.
- [ ] T062 [US3] Implement `Start`, `Process.Signal`, `Process.Wait` and `Process.Terminate` in `internal/procexec/group.go` (`syscall.SysProcAttr{Setpgid: true}`, `syscall.Kill(-pgid, sig)`) until T061 passes. `procexec` stays the only package importing `os/exec` and `syscall`.
- [ ] T063 [US3] Test the stub's remaining behaviours in `internal/teststub/teststub_runner_test.go`: per-attempt scripts (exit codes by frame and attempt number, counter files in `t.TempDir()`), a stub `oshader` and `otexmake`, a concurrency gauge (the stub increments and decrements a count in a shared file under an `O_EXCL` lock file and records the maximum; it never reads `ps`, plan note 4), and a snapshot of `$ORENDERHOME/.orenderrc` and the nine scrubbed variables at start (FR-014). Red: the Phase 2 stub has none of these behaviours.
- [ ] T064 [US3] Extend `internal/teststub/script.go` and `internal/teststub/teststub.go` until T063 passes.

### Launcher (`internal/launcher`, `launch`)

- [ ] T065 [US3] Test `Request` parsing in `internal/launcher/request_test.go` (stub `internal/launcher/request.go`), after [contracts/launcher.md](contracts/launcher.md) "Invocation" and `data-model.md` `Request`: modes `render`, `shaders`, `textures`; every option is required, and a missing one is a usage error (exit 2) so a template mistake fails loudly; `--openrender-home auto` means "not given" (P-13). Red: the stub accepts anything.
- [ ] T066 [US3] Implement `internal/launcher/request.go` until T065 passes.
- [ ] T067 [US3] Test the pre-checks in `internal/launcher/checks_test.go` (stub `internal/launcher/checks.go`), launcher steps 1 to 3: a missing or unreadable manifest is a configuration error (exit 3); `--output` and `--generated` must name `<bundle>/output` and `<bundle>/generated` by `os.SameFile` after both exist (created if missing), else exit 3 naming both paths (FR-023); a frame that is not in the manifest's `frames` is exit 3. Red: the stub passes every request.
- [ ] T068 [US3] Implement `internal/launcher/checks.go` until T067 passes.
- [ ] T069 [US3] Test the pure `Plan` for mode `render` in `internal/launcher/plan_test.go` (stub `internal/launcher/plan.go`), the main unit surface of FR-013 to FR-016 and FR-014, with fake installs of both layouts: the working directory is the bundle root; argv is `[orender, "-t:<T>", <frame RIB path>]` for `per-frame` and `[orender, "-t:<T>", "-f", framerange.ToOrender(n), <scene file>]` for `sequence`, and never `-P`, `-s` or any other option; `ExpectedOutputs` is the manifest's `outputs[frame]`; `RCLines` is exactly the six `Option "searchpath"` lines of launcher step 5 in that order, bundle directories first (`generated/shaders:shaders:...`, `generated/textures:textures:...`, `scene:...`), no `&`, `@`, `.` or `%VAR%` element and no other statement (the test reads every line and fails on any other); `textures`, `ribs` and `procedurals` are written as the layout's path even when absent; `Env` has none of `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES`, `GEOMETRIES`, `SHADERS_INCLUDE`, `PPINC` and no `ORENDERHOME`, whatever the launcher's own environment sets; **P-27**: an install with no home or layout, or with no `shaders`, `displays` or `geometry` directory, gives `ErrIncomplete` and no `Plan` (the test also asserts no file was written and no process started); an install directory containing `:`, `"`, `\` or a control character is a configuration error (exit 3). Cites `data-model.md` `Plan.RCLines`, `Plan.Env`, `Plan.ExpectedOutputs`. Red: the stub returns a zero `Plan`.
- [ ] T070 [US3] Implement `Plan` for mode `render` in `internal/launcher/plan.go` until T069 passes.
- [ ] T071 [US3] Test the pre-step modes in `internal/launcher/plan_prestep_test.go` (stub `internal/launcher/plan_prestep.go`), after [contracts/launcher.md](contracts/launcher.md) "Modes `shaders` and `textures`": for each `presteps.shaders` entry the argv `[oshader, "-I", "shaders", ...includes, ("--jit"), "-o", "generated/shaders/<name>.<ext>", "shaders/<source>"]`; for each `presteps.textures` entry `[otexmake, (mode flag), ...options, "textures/<input>", "generated/textures/<output>"]`; entries run in manifest order and the first failure stops the mode; the rc lines, private directory and environment rules are those of `render` (including the removal of `SHADERS_INCLUDE` and `PPINC`); the outputs must exist and be non-empty. Red: the stub plans nothing.
- [ ] T072 [US3] Implement `internal/launcher/plan_prestep.go` until T071 passes.
- [ ] T073 [US3] Test the judgement and exit codes in `internal/launcher/judge_test.go` (stub `internal/launcher/judge.go`), after `data-model.md` `Outcome.Kind` and the table of [contracts/launcher.md](contracts/launcher.md): the order cancelled, signal, exit 1, exit 255, another non-zero status, missing output, empty output, success; each `Outcome.Kind` (`ok`, `exit-1`, `exit-255`, `exit-other`, `signal`, `missing-output`, `empty-output`, `not-found`, `config`, `cancelled`) maps to its exit code (0, 21, 22, 23, 24, 25, 26, 20, 3, 27); a stale output present before the attempt does not turn a failed attempt into a success (it is deleted first, P-20). Red: the stub maps every outcome to 0.
- [ ] T074 [US3] Implement `internal/launcher/judge.go` until T073 passes.
- [ ] T075 [US3] Test `Attempt` in `internal/launcher/attempt_test.go` (stub `internal/launcher/attempt.go`) with a fake `Executor` and a fake `MkdirTemp` declared in the package: it creates the private directory under the worker's temporary directory, outside the bundle, writes `.orenderrc` into it with mode 0600 and exactly the plan's six lines, appends `ORENDERHOME=<dir>` to the environment, deletes stale expected outputs, prints the log record on stderr (received arguments, working directory, argv, environment changes, the generated lines), runs the tool with stdin from `/dev/null`, and removes the directory on every outcome: success, each failure kind and cancellation (FR-014, P-1); a failure to create or write the directory is exit 3; the pre-step modes run entries one after another. Red: the stub creates nothing.
- [ ] T076 [US3] Implement `internal/launcher/attempt.go` until T075 passes.
- [ ] T077 [US3] Test the direct-run helper in `internal/launcher/direct_test.go` (stub `internal/launcher/direct.go`): `DirectRun(request, install, getenv)` returns the generated `.orenderrc` text and the scrubbed environment the launcher would use, so the end-to-end test (FR-051) renders its reference frames with exactly the launcher's environment; for the same inputs it returns the same lines and environment as `Plan` (asserted by comparing against `Plan`'s fields). Red: the stub returns empty text.
- [ ] T078 [US3] Implement `internal/launcher/direct.go` on top of `Plan` until T077 passes.
- [ ] T079 [US3] Test `launch` in `internal/cli/launch_test.go` (stub `internal/cli/launch.go`) through `cli.Main`: the three modes, usage errors exit 2, and the launcher's exit codes become the process's exit code; `launch` has no JSON form. Red: the stub exits 0.
- [ ] T080 [US3] Implement `internal/cli/launch.go` until T079 passes.
- [ ] T081 [US3] Test signal forwarding with real processes in `internal/launcher/launcher_proc_test.go` (external package `launcher_test`, `TestMain` using `teststub.Dispatch` with `cli.Main` as the `orender-dispatch` main): the launcher runs a hanging stub `orender`, receives SIGTERM, forwards it to the stub's pid, exits 27, and its private directory is gone; SIGINT likewise; a stub that exits 255 gives 22 and removes the directory; the stub's recorded `ORENDERHOME` is a directory outside the bundle holding only the generated `.orenderrc`, none of the nine variables is set in the stub whatever the test's own environment sets, and a worker `.orenderrc` under a fake `ORENDERHOME` is never read (FR-014); no `/bin/sh` appears in any recorded argv. Red: the `launch` process is not terminated by the forwarded signal (the stub keeps running until the test's deadline), so the exit-27 and directory-removed assertions fail.
- [ ] T082 [US3] Implement signal forwarding in `internal/launcher/attempt.go` (`os/signal` channel, injected; the process handle comes from `internal/procexec`) until T081 passes.

### Runner (`internal/runner`) and human progress

- [ ] T083 [US3] Test the event types and the human emitter in `internal/progress/human_test.go` (stub `internal/progress/event.go`, `internal/progress/human.go`), after `data-model.md` `Event` and [contracts/progress-events.md](contracts/progress-events.md): the typed events for `run`, `step`, `task` (states `queued`, `started`, `retried`, `succeeded`, `failed`, `cancelled`, `skipped`) and `warning` (codes `openrender_version_mismatch`, `windows_path_rule_ignored`, `oversubscribed`); the human emitter writes one readable line per event to a writer (the test asserts the failed task's line carries frame, attempt and reason); the `Emitter` interface is declared by its consumer in `internal/runner`. Red: the stub writes nothing.
- [ ] T084 [US3] Implement `internal/progress/event.go` and `internal/progress/human.go` until T083 passes. The reserved task state `progress` is added in Phase 7.
- [ ] T085 [US3] Test parameters and format strings in `internal/runner/params_test.go` (stub `internal/runner/params.go`): the effective value of each job parameter is the template default, then `parameter_values.json`, then `--param Name=value`; an override is checked against its definition (`data-model.md` `Options.ParamOverrides`, `ParameterDefinition.Type`, `ParameterDefinition.AllowedValues`, `ParameterDefinition.MinValue`, `ParameterDefinition.MaxValue`, `ParameterDefinition.MinLength`, `ParameterDefinition.MaxLength`) and an unknown name is an error; a relative `PATH` value is joined with the bundle directory and cleaned; `{{Param.X}}` and `{{Task.Param.X}}` in `onRun` `command` and `args` are resolved; `PathMapper` is an interface declared by the runner whose default is the identity (US7 supplies the real one); `{{RawParam.X}}` is never mapped. Red: the stub resolves nothing.
- [ ] T086 [US3] Implement `internal/runner/params.go` until T085 passes.
- [ ] T087 [US3] Test `Options` in `internal/runner/options_test.go` (stub `internal/runner/options.go`), after `data-model.md` `Options.Processes`, `Options.Threads`, `Options.Oversubscribe`, `Options.Timeout`, `Options.Grace`, `Options.Progress`: with an injected core count C, defaults are T = 2 and P = max(1, floor(C/T)) (spec US3 scenario 2: C = 8 gives P = 4, C = 1 gives P = 1, C = 3 gives P = 1); `Processes` and `Threads` are at least 1; P times T above C is an error unless `Oversubscribe`, which emits the `oversubscribed` warning; `Timeout` 0 means none; `Grace` is 1 s to 600 s and defaults to the template's `notifyPeriodInSeconds`; the thread count comes from `--threads`, else `ThreadsPerTask` of `parameter_values.json`, else 2. Red: the stub returns zero options.
- [ ] T088 [US3] Implement `internal/runner/options.go` until T087 passes.
- [ ] T089 [US3] Test the task graph in `internal/runner/graph_test.go` (stub `internal/runner/graph.go`), after `data-model.md` `Task.ID` (`<step>` for a pre-step, `<step>/frame=<n>` for a frame task) and `Task.Frames`: pre-step tasks and one frame task per frame of the `Frames` value, in dependency order; a frame task is not ready until every pre-step succeeded (FR-033); a step whose task failed cancels its dependants with reason `dependency-failed` while independent tasks continue (FR-038); a step is `succeeded` when all its tasks succeeded or were skipped. Red: the stub builds no tasks.
- [ ] T090 [US3] Implement `internal/runner/graph.go` until T089 passes.
- [ ] T091 [US3] Test one attempt in `internal/runner/attempt_test.go` (stub `internal/runner/attempt.go`) with a fake `ProcessStarter` declared in the runner, after `data-model.md` `Task.Argv` and `Task.ExpectedOutputs` (the run directory is `<bundle>/run/`; `--run-dir` arrives in US4): the resolved `onRun` argv has its command `orender-dispatch` replaced by the injected executable path (P-21, FR-012: the local runner never looks the launcher up on `PATH`); the launcher's exit code maps to the result reasons `ok`, `exit_1`, `exit_255`, `exit_nonzero`, `signal`, `missing_output`, `empty_output`, `openrender_not_found`, `config`, `cancelled`; on launcher exit 25 or 26 the runner lists the missing or empty expected outputs itself (the manifest's `outputs`), naming frame and file (spec US3 scenario 3), rather than parsing stderr; starting the launcher failing with `ErrNotFound` is reason `launcher_not_found`; any other start failure is `start_error`; each attempt's stdout and stderr go straight to `<run dir>/logs/<step>/<task>/attempt-<n>.stdout.log` and `.stderr.log` (FR-040, P-19); the result carries start, end and duration. Red: the stub starts nothing.
- [ ] T092 [US3] Implement `internal/runner/attempt.go` until T091 passes.
- [ ] T093 [US3] Test scheduling in `internal/runner/scheduler_test.go` (stub `internal/runner/runner.go`) with a fake `ProcessStarter` and an injected `Clock`: no more than P attempts run at once (a concurrency gauge in the fake, SC-008) and the bound holds under `-race` with 200 frame tasks; a failing task does not stop independent tasks; every goroutine is owned by `Run`, ends when its context is cancelled and `Run` returns only after all have ended (a goroutine count before and after); the run's counts and exit status (0 succeeded, 4 a task failed permanently). Red: the stub runs nothing.
- [ ] T094 [US3] Implement `Run` in `internal/runner/runner.go` (one attempt per task in this phase; the `Emitter` interface it consumes is declared here) until T093 passes.
- [ ] T095 [US3] Test timeout and cancellation in `internal/runner/cancel_test.go` (stub `internal/runner/cancel.go`) with real processes through the stub: with a per-attempt timeout the process group gets SIGTERM, then SIGKILL after the grace period, and the result reason is `timeout`; a user cancellation (the run's context) does the same with reason `cancelled`; cancelling while a pre-step runs starts no frame task and ends the run as cancelled (spec edge case); the group, a grandchild included, is gone within the grace period plus 5 seconds (SC-012); grace periods are at most 1 s (set through `--grace`, never a widened tolerance, plan note 2). Red: the stub never signals.
- [ ] T096 [US3] Implement `internal/runner/cancel.go` until T095 passes.
- [ ] T097 [US3] Test the version warning in `internal/runner/version_test.go` (stub `internal/runner/version.go`): with an installed version that differs from the manifest's, exactly one `openrender_version_mismatch` warning event with `details` `installed` and `manifest` reaches the emitter and one line reaches the run log writer, and the run continues (FR-028, spec US3 scenario 6); equal versions emit none. Red: the stub emits nothing.
- [ ] T098 [US3] Implement `internal/runner/version.go` until T097 passes.
- [ ] T099 [US3] Test `run` end to end with the stub in `internal/cli/run_test.go` (external test package `cli_test`, `TestMain` using `teststub.Dispatch` with `cli.Main` as `orender-dispatch`), bundles collected from T033: no frame task starts before every pre-step task succeeded (the stub's record order); with P = 2 and T = 2 at most 2 `orender` run at once, each with `-t:2`, and `-P` and `-s` never appear (SC-008, the shared-file gauge); exit 0 with a missing output, exit 255, exit 1, death by a signal and a timeout each end as a failed task with reasons `missing_output`, `exit_255`, `exit_1`, `signal`, `timeout`, and none as a success (SC-004); a `-f` range that matches no frame (exit 0, nothing written) fails on missing outputs (spec edge case); preflight order of [contracts/cli.md](contracts/cli.md) steps 1, 2, 4, 5, 7: an invalid bundle exits 3 before any process, an `orender` found nowhere exits 7 with the three places named; SIGINT to the tool cancels the run and exits 5; the exit status is 0, 4 or 5; the run reads the bundle's own `template.json` (D2) and no other. Red: `run` is not registered, so every case exits 2.
- [ ] T100 [US3] Implement `internal/cli/run.go` (options `--processes`, `--threads`, `--oversubscribe`, `--timeout`, `--grace`, `--param`, `--openrender-home`) wiring `internal/runner`, `internal/launcher`'s `Request` arguments, the real `procexec` starter, the executable path from `os.Executable()` (injected, P-21) and the human emitter, until T099 passes.
- [ ] T101 [US3] Phase 5 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p5-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p5-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p5-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US3 is demonstrable against the stub (quickstart section 5, first command); the real-openRender comparison is run in Phase 10.

---

## Phase 6: User Story 4 - Survive failures: retries, timeouts, resume (Priority: P2)

**Goal**: failed tasks are retried with a back-off, an interrupted run resumes and redoes only what is not done, and every attempt is logged.

**Independent Test**: a stub that fails a frame once succeeds on attempt 2; interrupt a run, change one finished output, resume, and exactly the unfinished tasks and the changed one are redone (SC-005).

- [ ] T102 [US4] Test the retry loop in `internal/runner/retry_test.go` (stub `internal/runner/retry.go`) with a fake `Clock` that never sleeps (plan note 3), after `data-model.md` `Options.Retries` (at least 0; default 2) and P-2: a task that fails once succeeds on attempt 2 with a `retried` event carrying `backoff_ms`; the back-off is 2 s, 4 s, ... doubling, capped at 60 s, no jitter (table of five attempts); a task that fails every attempt is `failed` after `Retries + 1` attempts, the run continues with independent tasks, its dependants are `cancelled` with `dependency-failed`, and the exit status is 4 (spec US4 scenarios 1 and 2); `MaxAttempts` is `Task.MaxAttempts` of `data-model.md`. Red: the stub never retries.
- [ ] T103 [US4] Implement `internal/runner/retry.go` and the retry loop of `Run` until T102 passes. Add `Retries` to `Options`.
- [ ] T104 [P] [US4] Test the run state in `internal/runstate/state_test.go` (stub `internal/runstate/state.go`), after `data-model.md` section 7: fields `format` `orender-dispatch.runstate`, `version` `1.0.0`, `run_id` (random 128-bit hexadecimal), `identity.manifest_sha256`, `identity.template_sha256`, `identity.parameters_sha256` (excluding `ThreadsPerTask` and `OpenRenderHome`, so a thread-count change does not change identity), `tasks[id]` with `state`, `attempts[]` (`n`, `started`, `ended`, `outcome`, `exit_code`, `signal`, `reason`, `stdout_log`, `stderr_log`) and `outputs[]` (`path`, `size`, `sha256`); the write is atomic (temporary file, `fsync`, `rename`, asserted by a fake filesystem that records the order and by a fault injected between the steps leaving the old file intact); the resume decision: a different identity is refused with a reason, a task recorded `succeeded` whose every output still exists with the recorded size and SHA-256 is `skipped`, every other task is queued, and a changed or deleted output is redone (spec US4 scenarios 3 and 4). Red: the stub decides nothing.
- [ ] T105 [US4] Implement `internal/runstate/state.go` and `internal/runstate/atomic.go` until T104 passes.
- [ ] T106 [US4] Test resume in `internal/runner/resume_test.go` (stub in `internal/runner/resume.go`) and `internal/runner/resume_proc_test.go` (external package `runner_test`, real stub processes): after each attempt the state is written; a run cancelled midway then resumed renders 0 times again every task that was done with matching outputs and renders every unfinished task and the one whose output was changed (SC-005, counted from the stub's record); `skipped` events carry reason `outputs-match`; `--restart` discards the state; `--run-dir` moves state and logs; a state of another bundle or template is refused (exit 6) and nothing starts (spec edge case); an unwritable run directory is exit 7. Cites `data-model.md` `Options.RunDir`, `Options.Restart`. Red: the stub always queues every task.
- [ ] T107 [US4] Implement `internal/runner/resume.go`, the output checksum recording (streaming SHA-256 after a successful attempt) and the state writes in `Run`, until T106 passes. Add `RunDir` and `Restart` to `Options`.
- [ ] T108 [US4] Test logs in `internal/runner/logs_test.go` (stub `internal/runner/logs.go`): each attempt has two separate files (stdout and stderr) whose contents differ and are read back non-empty (stub writes distinct text to each); `<run dir>/run.log` holds the human run log including retries and the version warning; paths in events are relative to the run directory (spec US4 scenario 5, FR-040). Red: the stub writes no run log.
- [ ] T109 [US4] Implement `internal/runner/logs.go` (a tee of the human emitter into `run.log`) until T108 passes.
- [ ] T110 [US4] Test `resume` and `status` and the new `run` options in `internal/cli/resume_test.go` (stub `internal/cli/resume.go`, `internal/cli/status.go`) through `cli.Main`: `resume` is `run` without `--restart`, and a missing state file is exit 6; `status [--json] [--run-dir] <bundle>` prints each task's state, attempts, last reason and outputs, and exits 6 when there is no state or it belongs to another bundle; `run` resumes automatically on a matching identity and exits 4 when a task failed permanently; `--retries`, `--run-dir`, `--restart` parse; preflight step 6 (run directory identity) runs after step 5. Red: the stubs exit 0.
- [ ] T111 [US4] Implement `internal/cli/resume.go`, `internal/cli/status.go` and the new options in `internal/cli/run.go` until T110 passes.
- [ ] T112 [US4] Phase 6 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p6-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p6-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p6-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US4 is demonstrable (quickstart section 5: retry, resume, logs, `status`).

---

## Phase 7: User Story 5 - Machine-readable progress for the Blender add-on (Priority: P2)

**Goal**: `run --progress json` writes a versioned, published JSON Lines stream to stdout and human text to stderr.

**Independent Test**: run stub bundles with `--progress json` and validate every line against the published schema; run without the option and see human text.

- [ ] T113 [US5] Test the published schema in `internal/progress/schema_test.go` (stub `internal/progress/schema.go`): the embedded copy equals, byte for byte, `specs/001-job-model-local-runner/contracts/progress-events.schema.json` (read through a path relative to the package directory; the test fails when either file is missing or empty), parses as JSON, carries `$id` `https://github.com/v2-labs/orender-dispatch/schemas/progress-events/1.0.0`, and `Schema()` returns it. `//go:embed` cannot reach `specs/`, so the copy lives in the package; the equality test is what keeps the two from drifting. Red: nothing is embedded yet.
- [ ] T114 [US5] Copy the schema byte-identically to `internal/progress/schema/progress-events.schema.json` and add `internal/progress/schema.go` (`//go:embed`, `Schema() []byte`) until T113 passes. Never edit the copy alone.
- [ ] T115 [P] [US5] Test the validator in `internal/schemacheck/schemacheck_test.go` (stub `internal/schemacheck/schemacheck.go`) after research R9, for exactly the keywords the schema uses (`type` including type arrays, `required`, `additionalProperties` `false` or a schema, `enum`, `const`, `minimum`, `maximum`, `pattern`, `items`, `$ref` to `$defs`, `oneOf`, `properties`): accepting cases, and **mutation cases that must fail**: a missing required field, a wrong type, an unknown field, a wrong enum value, an out-of-range number, a pattern mismatch, none-or-two `oneOf` matches, and an empty input (so the check cannot pass on empty input). Red: the stub accepts everything, so every mutation case fails.
- [ ] T116 [US5] Implement `internal/schemacheck/schemacheck.go` (`regexp` for `pattern`) until T115 passes. It is used by tests only.
- [ ] T117 [US5] Test the JSON Lines emitter and the shared emitter contract in `internal/progress/jsonlines_test.go` and `internal/progress/emitter_contract_test.go` (stub `internal/progress/jsonlines.go`): one compact JSON object per line ended by `\n`; `schema` `orender-dispatch.progress`, `version` `1.0.0`, `seq` from 1 and increasing by 1, `time` RFC 3339 UTC with milliseconds, `run_id`, `kind`; each kind and state carries exactly the fields the contracts list (the test builds one event of each state and validates it with T116 against T114); a task `failed` event without `result` or a `started` one without `logs` fails validation; the reserved task state `progress` (`attempt`, `fraction` 0 to 1) validates when built by hand and no emitter in this spec produces it; a contract suite runs the same checks against **both** emitters (`Human`, `JSONLines`): ordering under concurrent `Emit` from 16 goroutines with no interleaved line (`-race`), one writer, and nothing but events on the JSON stream (FR-041, Liskov). Red: the stub writes nothing.
- [ ] T118 [US5] Implement `internal/progress/jsonlines.go` (a mutex around the writer) and add the reserved `progress` state to `internal/progress/event.go`, with the comment that its detection and forwarding is deferred to v2-labs/orender-dispatch#7 and that nothing emits it, until T117 passes.
- [ ] T119 [US5] Test the run's stream in `internal/cli/progress_test.go` (external test package `cli_test`, stub-backed bundles): with `--progress json` every stdout line of each scenario (success, retry then success, permanent failure, cancellation, resume with skipped tasks, version warning) validates against the embedded schema, at least one event was read per scenario and every scenario's event kinds match the expected set, each event carries `version`, a failing task's events carry the frame numbers, attempt, exit code or signal, reason and timings (spec US5 scenario 2), stdout holds only JSON lines and stderr holds only text that is not JSON; no `progress` task event ever appears; without `--progress` the output is human-readable text (spec US5 scenario 4); `schema progress-events` prints exactly the embedded bytes and exits 0 (P-8); an unknown `--progress` value exits 2. Spec US5 scenario 3's first branch (forwarding Spec 067's per-frame progress) has no task by design: FR-042 defers it to v2-labs/orender-dispatch#7, and the second branch (state transitions only) is what this test asserts. Red: `--progress json` is not recognised.
- [ ] T120 [US5] Implement the `--progress human|json` option in `internal/cli/run.go`, the event emission at every state change in `internal/runner/runner.go` and `internal/runner/retry.go`, and `internal/cli/schema.go` (`schema progress-events`), until T119 passes.
- [ ] T121 [US5] Phase 7 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p7-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p7-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p7-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US5 is demonstrable (quickstart section 5, by-hand block: `events.jsonl` holds only JSON lines, `human.txt` only text).

---

## Phase 8: User Story 6 - Refuse code that was not allowed (Priority: P2)

**Goal**: collect flags procedurals and native code in the manifest; `bundle verify` reports them; `run` refuses a flagged bundle before any process starts unless allowed for that run.

**Independent Test**: collect a bundle that uses `RunProgram`, run it without permission (nothing starts), then with permission (SC-010).

- [ ] T122 [US6] Test the procedural flags in `internal/bundle/flags_procedural_test.go` (stub `internal/bundle/flags_procedural.go`) and fixtures `internal/bundle/testdata/runprogram/scene.rib` (a `Procedural "RunProgram"`) and `internal/bundle/testdata/dynamicload/scene.rib`: collect records a `ProceduralFlag` (`data-model.md` `ProceduralFlag`: kind, file, line, statement) for every `RunProgram` and `DynamicLoad` use, found inside archives too; `bundle verify` and `bundle show` report them without failing (FR-047). Red: the stub flags nothing.
- [ ] T123 [US6] Implement `internal/bundle/flags_procedural.go` and call it from collect, until T122 passes.
- [ ] T124 [US6] Test native-code detection in `internal/bundle/flags_native_test.go` (stub `internal/bundle/flags_native.go`) and fixture `internal/bundle/testdata/native/` (collect inputs written at run time: a file with an ELF header, one with a Mach-O header, a file named `driver.dsply`, a `Display` of type `mydriver`), after FR-053 and `data-model.md` `NativeFlag.kind` (`mach-o`, `elf` by magic number confirmed with `debug/macho` or `debug/elf`; `library-name` for `*.so`, `*.dylib`, `*.dsply`; `display-type`) and `NativeFlag.statement` (RIB file and line, empty for file kinds); `StandardDisplayTypes(install)` (P-28) is tested from both sources with a table: with an install, the built-in names `file`, `tiff`, `png`, `shadow`, `zfile`, `tsm` plus the base name of each `*.dsply` in the install's display directory; with `nil`, the ten names of [contracts/bundle-format.md](contracts/bundle-format.md) "Standard display types" (`file`, `tiff`, `png`, `shadow`, `zfile`, `tsm`, `openexr`, `rgbe`, `oiio`, `framebuffer`); the comparison is exact and case-sensitive and a type containing `/` is never standard; collect still succeeds with no install found; `bundle verify` and `bundle show` report the flags without failing. Red: the stubs flag nothing and `StandardDisplayTypes` returns an empty set.
- [ ] T125 [US6] Implement `internal/bundle/flags_native.go` and call it from collect and from `bundle verify`, until T124 passes.
- [ ] T126 [US6] Test the refusal in `internal/runner/preflight_test.go` (stub `internal/runner/preflight.go`) and `internal/cli/refuse_test.go` (external package `cli_test`, stub-backed): a manifest with `procedurals` or `native` entries and no permission exits 6 before any process starts, the message names every flagged statement and file (spec US6 scenario 1 and 3); `--allow-run-program` permits only `RunProgram`, `--allow-dynamic-load` only `DynamicLoad`, `--allow-native-code` only native code (`data-model.md` `Options.AllowRunProgram`, `Options.AllowDynamicLoad`); SC-010 is asserted by the stub's record (it holds no entry, so not even the launcher or `orender -v` ran) and a positive control run with permission records at least one entry; the check is preflight step 3, after the bundle check and before locating `orender`. Red: the stub allows everything.
- [ ] T127 [US6] Implement `internal/runner/preflight.go` and the three `--allow-*` options of `internal/cli/run.go` until T126 passes.
- [ ] T128 [US6] Test that no shell is started (FR-018, FR-048, spec US6 scenario 2) in `internal/procexec/noshell_test.go`: a function `findShellStarts(src)` parses Go source with `go/parser` and reports any call of `exec.Command`/`exec.CommandContext` whose first argument is `sh`, `bash`, `zsh` or ends in `/sh`, any argument `-c`, and any import of `os/exec` or `syscall` outside `internal/procexec`; it is unit-tested on synthetic source (a shell start must be found, a clean file must not) and then run over every non-test `.go` file of the module (the test asserts it parsed at least 30 files). Red: `findShellStarts` is a stub that reports nothing, so the synthetic positive case fails.
- [ ] T129 [US6] Implement `findShellStarts` in `internal/procexec/noshell_test.go` (test-only helper) until T128 passes; fix any real violation it finds in the production code.
- [ ] T130 [US6] Phase 8 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p8-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p8-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p8-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US6 is demonstrable (quickstart section 6: `runprogram` and `native` bundles verify with exit 0 and show their flags, run exit 6 without permission).

---

## Phase 9: User Story 7 - Test shared-storage path mapping on one machine (Priority: P3)

**Goal**: OpenJD `pathmapping-1.0` rules applied to the template's `PATH` parameters by the local runner.

**Independent Test**: the contract's unit table, and a local run of a bundle addressed through a mapped path.

- [ ] T131 [US7] Test `internal/pathmap/pathmap_test.go` (stub `internal/pathmap/pathmap.go`) with every row of the table in [contracts/path-mapping.md](contracts/path-mapping.md) (hand-copied: the longest-components rule, no match, a trailing separator, repeated separators, `render2` not matching `render`, last of equal rules, WINDOWS never matching) and `Parse` errors, after `data-model.md` `Rules.Version` (only `pathmapping-1.0`), `Rule.SourcePath` (absolute), `Rule.DestinationPath` (non-empty), `Rule.SourcePathFormat` (`POSIX` or `WINDOWS`; `URI` is a parse error, P-10), each error naming the rule index. Red: the stub maps nothing.
- [ ] T132 [US7] Implement `internal/pathmap/pathmap.go` until T131 passes.
- [ ] T133 [US7] Test the runner's use of the rules in `internal/runner/mapping_test.go` and `internal/cli/pathmapping_test.go` (stub-backed, a symlinked alias of the bundle directory as in quickstart section 7): (`data-model.md` `Options.PathMapping`) only `PATH` parameters (`BundleRoot`, `OutputDir`, `GeneratedDir`) are mapped when `{{Param.X}}` is resolved, `{{RawParam.X}}` and `STRING` parameters (`OpenRenderHome`, `Frames`) never; a relative `PATH` value is joined with the bundle directory, cleaned, then mapped; the launcher arguments the stub records show the mapped bundle path (spec US7 scenario 1 to 3); a RIB that holds an absolute path is passed to `orender` unchanged, asserted by comparing the RIB bytes in the bundle before and after the run (FR-031, scenario 4); a malformed rules file exits 2 naming the rule index; a `WINDOWS` rule emits the `windows_path_rule_ignored` warning once (event and run log). Red: the runner uses the identity mapper.
- [ ] T134 [US7] Implement the `PathMapper` adapter in `internal/runner/mapping.go` and the `--path-mapping <rules.json>` option in `internal/cli/run.go` until T133 passes.
- [ ] T135 [US7] Phase 9 gates. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p9-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p9-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p9-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Checkpoint: US7 is demonstrable (quickstart section 7).

---

## Phase 10: Polish and cross-cutting concerns

**Purpose**: the checks that span stories (static linking, no listener, no `git`, schema publication, the real-openRender comparison), the quickstart validation and the final gates. Each task here either adds a new failing test first or is a by-hand verification with its command written out.

- [ ] T136 [P] Test static linking in `cmd/orender-dispatch/static_test.go` (FR-046, SC-011, P-15): the test runs `go build -p 2 -buildvcs=false` with `CGO_ENABLED=0` for the host target into `t.TempDir()` (directly, never through `cpujob`: the suite already holds the lock), opens the result with `debug/elf` (Linux: no `PT_INTERP`, no `DT_NEEDED`) or `debug/macho` (macOS: imported libraries are only `libSystem`); the policy is a pure function `staticViolations(info)` unit-tested with a table (interpreter present, a needed library, a non-libSystem import, a clean binary) so the check cannot pass on empty input, and the extraction is asserted to have read at least one program header or load command. Red: `staticViolations` is a stub that reports nothing.
- [ ] T137 Implement the checker in `cmd/orender-dispatch/static_test.go` until T136 passes.
- [ ] T138 [P] Test that nothing listens (FR-043) in `cmd/orender-dispatch/nolisten_test.go`: a `findListeners(src)` function over `go/parser` reports an import of `net` or `net/http` or a call of `Listen`, `ListenAndServe`, `ListenPacket` or `Serve`; unit-tested on synthetic source (positive and negative) and run over every non-test `.go` file of the module (asserting at least 30 were parsed). Red: stub reports nothing, so the synthetic positive case fails.
- [ ] T139 Implement `findListeners` until T138 passes.
- [ ] T140 [P] Test that nothing calls `git` (FR-052) in `cmd/orender-dispatch/nogit_test.go`: the same scan reports any `exec.Command` of a program whose base name is `git` (the string is built from parts so the test file does not match itself), in test and non-test files alike; the unit test has a positive synthetic case. Red: stub reports nothing.
- [ ] T141 Implement the scan until T140 passes.
- [ ] T142 Run, by hand, one package's tests with a `PATH` that holds no `git` (plan note 5): create a scratch directory holding only a symlink to the `go` binary and run `~/.claude/bin/cpujob 001-nogit env PATH=<scratch> go -C "$W" test -p 4 ./internal/framerange ./internal/pathmap`; they pass, confirming `go test` stamps no version-control information. A failure is a new red test, not an edit of this task.
- [ ] T143 [P] Create the end-to-end fixture scene (P-22, FR-051) under `internal/e2e/testdata/`: `sequence/scene.rib` (10 `FrameBegin` blocks) and `per-frame/frame.0001.rib` to `frame.0010.rib` plus the shared archive `per-frame/set.rib`; the same ten frames in both layouts, a small scene using only shaders openRender ships, one `Display` per frame writing an 8-bit PNG under `output/`. Written for this repository; no copied scene.
- [ ] T144 Test the end to end run in `internal/e2e/e2e_test.go` (`TestEndToEnd`, external package, `TestMain` using `teststub.Dispatch` with `cli.Main`): skip with `t.Skip("no openRender installation found: <the three places searched>")` when `openrender.Locate` finds none; otherwise, for each layout, collect the fixture into a bundle, run it through the runner at P times T at most 4 (spec US3 scenario 7, SC-003), render each of the ten frames directly with `orender -t:<T> -f <n>` using `launcher.DirectRun`'s environment and `.orenderrc`, again at a different `-t`, decode every image with `image/png` and compare every pixel (each image must have non-zero dimensions and the ten frames must differ from each other, so a blank output cannot pass); a subtest renders one frame with a worker `.orenderrc` that sets other search paths under a fake `ORENDERHOME` and requires the same pixels as without it (FR-014, real-`orender` form); another confirms a shipped `Display` type loads from the install's display directory (research R1). Red where an install exists: nothing assembles the bundles yet; where none exists the visible skip is the expected result.
- [ ] T145 Make T144 pass where an install exists: wire the helpers in `internal/e2e/e2e_test.go` and fix any defect it reveals in the production code, each fix preceded by its own red test in the owning package.
- [ ] T146 Run the end-to-end test by hand on macOS arm64 before converge (FR-051), with an installed openRender (`ORENDERHOME` set or `orender` on `PATH`): `~/.claude/bin/cpujob 001-e2e go -C "$W" test -p 2 -run TestEndToEnd -v ./internal/e2e`, P times T at most 4 (the test uses P = 2, T = 2). Expected: 10 of 10 frames equal at both thread counts in both layouts, no skip. Keep the `-v` output for the converge stage.
- [ ] T147 Before converge, run the whole suite and the end-to-end test by hand on the maintainer's Linux x64 validation host (over ssh), in a per-spec tree, through that host's `cpujob` at `-p 2` (P times T at most 4), covering the Linux halves of FR-051 and SC-011. On that host: `cpujob 001-linux-test go test -p 2 -race -cover ./...` (all pass, the static-link test checks the ELF binary: no `PT_INTERP`, no `DT_NEEDED`), then `cpujob 001-linux-e2e go test -p 2 -run TestEndToEnd -v ./internal/e2e` with an installed openRender (10 of 10 frames equal at both thread counts in both layouts, no skip), and `go build -p 2 -buildvcs=false` of `./cmd/orender-dispatch` with `CGO_ENABLED=0`. The host details are supplied at run time by the coordinator; this task names none. Keep the `-v` output for the converge stage.
- [ ] T148 Cross-build by hand through the lock for the three targets of SC-011 (quickstart section 2): `~/.claude/bin/cpujob 001-xbuild env CGO_ENABLED=0 GOOS=<os> GOARCH=<arch> go -C "$W" build -p 4 -buildvcs=false -o <scratch>/orender-dispatch-<os>-<arch> ./cmd/orender-dispatch` for `darwin/arm64`, `linux/amd64`, `linux/arm64`; all succeed.
- [ ] T149 Walk quickstart.md sections 1 to 8 by hand against the built binary and record every divergence between the guide and the behaviour. A divergence is fixed by a new red test and a code change, or reported to the maintainer if the guide is wrong; quickstart.md itself is not edited by this task.
- [ ] T150 Final gates for the whole feature. Run, all must pass: (1) `gofmt -l "$W"` prints nothing; (2) `~/.claude/bin/cpujob 001-p10-vet go -C "$W" vet -p 4 ./...` is clean; (3) `~/.claude/bin/cpujob 001-p10-test go -C "$W" test -p 4 -race -cover ./...` passes; (4) `~/.claude/bin/cpujob 001-p10-build go -C "$W" build -p 4 -buildvcs=false ./...` succeeds. The phase is then one commit unit. Then re-run `~/.claude/bin/cpujob 001-final-race go -C "$W" test -p 2 -race -count=1 ./...` once to expose a flaky concurrency test (runner scheduling, emitter contract); a flake is a defect to fix with a deterministic test, never a retry. Checkpoint: every FR and SC of the traceability table below has a passing test or a recorded by-hand run.

---

## Dependencies and execution order

- **Phase 1 -> Phase 2 -> every story.** Phase 2 blocks all stories: US1 needs `jobmodel`, `framerange`, `formatstring`, `rib`, `openrender`, `procexec` (the version probe) and the `cli` skeleton.
- **US2 is placed after US1 although US1 needs the model.** The model, the validator, the generator and `ToOrender` are shared code that US1's `collect` and `verify` consume, so they are built in Phase 2. US2's own phase adds the environment and host-requirement rules, the `openjd check` conformance test and `template validate`; it depends only on Phase 2 and can be built any time after it.
- **US3 depends on Phase 2 and US1** (it runs bundles that collect writes). It needs the stub and process groups it builds itself.
- **US4 depends on US3** (retries and resume extend the runner). **US5 depends on US3** (and uses US4's events for its retry and skip scenarios, so run it after US4). **US6 depends on US1** (the flags are written by collect) and **US3** (the refusal is a run preflight). **US7 depends on US3** (the runner's `PathMapper`).
- **Phase 10 depends on every story.**
- Within a story: fixtures, then each test task, then its implementation task; models and pure functions before the services that use them; `cli` last.

## Parallel opportunities

- **Phase 2:** T004 with T008, T010, T018, T020 and T022 (five independent packages); each implementation task follows its own test.
- **Phase 3:** T033, T034 and T035 together.
- **Phase 4:** T055, T057 and T058 touch different files.
- **Phase 5:** the launcher chain (T065 to T082) and the runner's pure parts (T083, T085, T087, T089) do not depend on each other until T091; T063 and T061 are independent of both. Only tasks marked [P] are safe to run concurrently.
- **Phase 6:** T104 (`runstate`) alongside T102.
- **Phase 7:** T115 (`schemacheck`) alongside T113.
- **Phase 10:** T136, T138, T140 and T143 together.
- One agent works one job at a time through `cpujob`; [P] only says the tasks do not depend on each other.

## Implementation strategy

- **MVP.** Phases 1 to 5 (Setup, Foundational, US1, US2, US3): all three P1 stories. After Phase 5 a bundle can be assembled, verified and run locally against the stub. The smallest independently valuable slice is Phases 1 to 3 (collect and verify a bundle). Stop and validate at each phase gate.
- **Incremental delivery.** P2 (US4, US5, US6) follows, then P3 (US7), then Polish. Each phase is one commit by the maintainer, green on the four gates.
- **TDD discipline.** The red run and the green run of every test and implementation pair is the evidence; do not batch several pairs into one red run.

## Decisions resolved by the maintainer

- The progress schema copy under `internal/progress/schema/` is canonical; T113 fails when `contracts/progress-events.schema.json` differs.
- Decode keeps `extensions` and `CHUNK[INT]`; `Validate` reports rule `chunking` with its JSON path (T011).
- The phase order stands: the shared model is built in Phase 2 and US2's phase stays thin.
- A hand run on the Linux x64 host covers the Linux halves of FR-051 and SC-011 (T147).
- Collect refuses two referenced files with the same base name, naming both sources (T047).
- Overlapping range elements are a parse error (T004).

## Traceability

### Functional requirements

| FR | Tasks |
|---|---|
| FR-001, FR-002 | T010, T011, T017 |
| FR-003 | T016, T017 |
| FR-004, FR-005, FR-006 | T012, T016 |
| FR-007 | T006, T007, T069 |
| FR-008 | T012, T014, T058 |
| FR-009 | T010, T055 |
| FR-010 | T055, T056 |
| FR-011 | T057 |
| FR-012 | T016, T091, T079 |
| FR-013, FR-015, FR-016 | T069, T099 |
| FR-014 | T069, T075, T081, T144 |
| FR-017 | T073, T075 |
| FR-018, FR-048 | T128, T081 |
| FR-019 | T018, T099 |
| FR-020, FR-021 | T036, T048, T042 |
| FR-022 | T044 |
| FR-023 | T040, T044, T067 |
| FR-024, FR-025 | T036, T038, T044 |
| FR-026 | T042, T044 |
| FR-027 | T046, T069 |
| FR-028 | T097 |
| FR-029, FR-030, FR-031, FR-032 | T131, T133 |
| FR-033 | T089, T099 |
| FR-034 | T087, T093, T099 |
| FR-035 | T102, T095 |
| FR-036 | T061, T095 |
| FR-037 | T091, T099 |
| FR-038 | T089, T102 |
| FR-039 | T104, T106, T110 |
| FR-040 | T091, T108 |
| FR-041 | T083, T117, T119 |
| FR-042 | T117, T118, T119. The reserved state is implemented and validated; detection and forwarding of Spec 067 progress have no task by design (v2-labs/orender-dispatch#7). |
| FR-043 | T138 |
| FR-044 | T052, T058, T079, T099, T110, T119 |
| FR-045 | T030, T052, T099 |
| FR-046 | T136, T148 |
| FR-047 | T122, T126 |
| FR-049 | the unit tests of Phases 2, 3, 5 and 9 |
| FR-050 | T099, T095, T106, T119 |
| FR-051 | T144, T146, T147 |
| FR-052 | T140, T142 |
| FR-053 | T124, T126 |

### Success criteria

| SC | Tasks |
|---|---|
| SC-001 | T012, T016, T057 |
| SC-002 | T006 |
| SC-003 | T144, T146, T147 |
| SC-004 | T091, T099 |
| SC-005 | T106 |
| SC-006 | T042, T052 |
| SC-007 | T117, T119 |
| SC-008 | T093, T099 |
| SC-009 | T042, T052 |
| SC-010 | T126 |
| SC-011 | T136, T148, T147 |
| SC-012 | T095 |

Every FR and SC has at least one task except FR-042's forwarding half (deferred by the spec itself).

### Acceptance scenarios

| Story | Scenarios and the tasks that test them |
|---|---|
| US1 | 1: T048; 2: T042; 3: T044; 4: T044; 5: T044, T040; 6: T042, T052 |
| US2 | 1, 2, 4: T016; 3: T006; 5: T012, T014; 6: T057 |
| US3 | 1: T099; 2: T087, T099; 3: T091, T099; 4: T091, T099; 5: T095; 6: T097; 7: T144, T146 |
| US4 | 1, 2: T102; 3, 4: T104, T106; 5: T108, T091 |
| US5 | 1, 2, 4: T119; 3: second branch T119, first branch no task by design (v2-labs/orender-dispatch#7) |
| US6 | 1, 3: T122, T124, T126; 2: T128 |
| US7 | 1, 2, 3: T131; 4: T133 |

