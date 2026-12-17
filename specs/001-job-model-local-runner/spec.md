# Feature Specification: Job model (OpenJD), job bundle, path mapping and local runner

**Feature Branch**: `001-job-model-local-runner`

**Created**: 2026-12-17

**Status**: Draft (open questions remain for the clarify stage)

**Input**: User description: "Spec 001: job model (OpenJD), job bundle, path mapping and local runner" (GitHub issue v2-labs/orender-dispatch#1)

## Summary

`orender-dispatch` is a standalone command-line tool, written in Go (1.25 or later) using the
standard library only, licensed AGPL-3.0-or-later. It runs openRender frame sequences on the local
machine and submits them to render farms. This spec defines its foundation, which every farm
adapter (specs 002 to 005) and the Blender add-on reuse: the job model, the job bundle, path
mapping, the task launcher and the local runner.

The Blender add-on calls the tool only as a separate process; nothing links or imports it. A farm
adapter adds only what its farm needs (a queue environment, a storage profile, a job type), never a
second job model: the template is the contract.

## Decisions already taken (maintainer, 2026-12-17)

These are settled. They are not open questions and clarify does not reopen them.

- **D1. The OpenJD template model is implemented in Go.** The tool implements the subset of
  `jobtemplate-2023-09` that it emits, with validation in Go. Tests additionally run the external
  `openjd check` tool (openjd-cli) as an optional conformance check, skipped with a visible reason
  when that tool is not installed. No third-party OpenJD library is used by the tool.
- **D2. The local runner is the tool's own process supervisor.** There is no `openjd run`
  comparison mode.
- **D3. The task launcher is a subcommand of the same binary** (`orender-dispatch launch ...`; the
  exact name is final at plan), installed on every worker. There is no interpreter dependency and no
  shell script on workers.
- **D4. The bundle's template and parameter files are JSON only** (`template.json`,
  `parameter_values.json`). No YAML anywhere.

The task-launcher form (formerly Q12), the use of an existing runtime library for the runner
(formerly Q3) and the implementation-language floor (formerly Q5) are settled by D1 to D3.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Assemble and verify a job bundle (Priority: P1)

A producer (the Blender add-on, a script, a person) has RIB files and the assets they read. They
ask the tool to collect them into one directory, a job bundle, that can be moved as a unit to
shared storage or another machine. The bundle holds the OpenJD template, its parameter values, the
scene, textures, shaders, an output directory and a manifest of every file with its size and
SHA-256. Later, anyone can ask the tool to verify the bundle and learn whether any file is missing,
changed or unreferenced, or whether any absolute path remains inside it.

**Why this priority**: The bundle is the unit every other feature consumes: the runner runs it,
every farm adapter submits it, the add-on exports it. Without a trustworthy bundle there is nothing
to run or submit.

**Independent Test**: Build a bundle from a small hand-made scene, verify it (passes), then change
one file, delete another and add a third, and verify again: all three are reported in one run.
Move the bundle to another directory and verify again: it still passes with no edit.

**Acceptance Scenarios**:

1. **Given** RIB files and assets with relative references, **When** the user collects them into a
   bundle, **Then** the bundle holds `template.json`, `parameter_values.json`, `scene/`,
   `textures/`, `shaders/`, `output/` and `manifest.json`, and the manifest lists every file with
   relative path, size and SHA-256.
2. **Given** a valid bundle, **When** one file is changed, one is deleted and an unlisted file is
   added, **Then** `bundle verify` reports the changed, the missing and the unreferenced file and
   exits with the invalid-bundle code.
3. **Given** a bundle whose RIB names an absolute path outside any declared shared root, **When** it
   is verified, **Then** verification fails and names the file, the statement and the path.
4. **Given** a sequence RIB without `FrameBegin` blocks, **When** the bundle check runs, **Then** it
   refuses to split the sequence into per-frame or per-chunk tasks, with a reason.
5. **Given** a RIB whose `Display` writes outside `output/` [NEEDS CLARIFICATION: Q13], **When** the
   bundle is checked, **Then** the check fails and names the statement.
6. **Given** a bundle moved to a different directory, **When** it is verified and run, **Then** it
   behaves identically, because every path inside it is relative to the bundle root.

---

### User Story 2 - A valid, farm-neutral job template (Priority: P1)

A farm adapter author, or the add-on, needs one canonical description of a render job. The tool
builds an Open Job Description template (`specificationVersion: jobtemplate-2023-09`) from a typed
model: job parameters, optional pre-steps (shader compilation, texture baking), and one frame step
whose tasks run `orender` through the task launcher. The tool validates the model before it writes
the template, and the template it writes is accepted by `openjd check`.

**Why this priority**: The template is the contract between this tool and every farm. If it is
wrong, every adapter is wrong.

**Independent Test**: Construct jobs in Go through the model types, serialise them to JSON, decode
the JSON back and compare for equality; run the tool's own validator over valid and invalid
models; where `openjd check` is installed, run it over every generated template.

**Acceptance Scenarios**:

1. **Given** a job with a frame range, threads per task, a bundle root and an output directory,
   **When** the template is generated, **Then** it declares the bundle root as a `PATH` parameter of
   `objectType: DIRECTORY`, the output directory as a `PATH` parameter with `dataFlow: OUT`, the
   frame range, the threads per task and the openRender executable or install root as parameters.
2. **Given** pre-steps for shader compilation and texture baking, **When** the template is
   generated, **Then** each is a step of its own and the frame step lists them in `dependsOn`.
3. **Given** a frame range written as an OpenJD range (`a-b` or `a-b:s`), **When** it is converted
   for `orender`, **Then** the result is `a:b` or `a:s:b` (the step sits in the middle) from one
   function with its own tests, and an invalid or empty range is rejected with a reason.
4. **Given** a chunked frame step [NEEDS CLARIFICATION: Q1], **When** the template is generated,
   **Then** the chunk constraint is `CONTIGUOUS` and a NONCONTIGUOUS chunk is never emitted.
5. **Given** a model that violates a rule (an unknown parameter reference, a dependency cycle, a
   duplicate step name, a step with no script, a range that is not an integer range), **When** it is
   validated, **Then** the validator returns an error that names the offending element.
6. **Given** a generated template and an installed `openjd check`, **When** the conformance test
   runs, **Then** `openjd check` accepts it; **When** `openjd check` is not installed, **Then** the
   test is skipped and the skip reason is visible in the test output.

---

### User Story 3 - Run a bundle on the local machine (Priority: P1)

A user runs `orender-dispatch run <bundle>`. The tool runs the pre-steps first, then renders the
frames with bounded concurrency (P processes times T threads), each task through the task launcher.
A task succeeds only if `orender` exited 0 and every expected output file of the task's frames
exists and is non-empty. The user ends with the images in the bundle's output directory.

**Why this priority**: This is the first working end-to-end value, and the reference behaviour that
every farm must match.

**Independent Test**: Run a 10-frame bundle built from an openRender example scene with P times
T at most 4, then render each frame directly with `orender -f n` and compare every image decoded
pixel by pixel; repeat the direct runs with a different `-t`. Separately, run bundles against a
stub `orender` that exits 0, 1 or 255, omits outputs, hangs or dies by a signal.

**Acceptance Scenarios**:

1. **Given** a bundle with pre-steps and a frame step, **When** it runs, **Then** no frame task
   starts before every pre-step task has succeeded.
2. **Given** P = 2 and T = 2 [NEEDS CLARIFICATION: Q16 for the defaults], **When** the frame step
   runs, **Then** at most 2 `orender` processes run at once, each with `-t:2`, and `-P` and `-s` are
   never passed.
3. **Given** an `orender` that exits 0 but wrote no output for one frame, **When** the task ends,
   **Then** the task fails with the reason "missing output" naming the frame and the file.
4. **Given** an `orender` that exits 255, exits 1, dies by a signal or exceeds the timeout, **When**
   the task ends, **Then** the task fails with a reason that distinguishes the four cases.
5. **Given** a task running, **When** the user cancels the run, **Then** the task's process group
   receives SIGTERM and, after the grace period, SIGKILL.
6. **Given** the installed `orender` and a bundle whose manifest names an openRender version
   [NEEDS CLARIFICATION: Q18], **When** the versions differ, **Then** the tool reports the
   difference.
7. **Given** the 10-frame example bundle, **When** it renders through the runner at P times T at
   most 4, **Then** every image equals, pixel by pixel, the same frame rendered directly by
   `orender`, at the same and at a different `-t`.

---

### User Story 4 - Survive failures: retries, timeouts, resume (Priority: P2)

A long render is interrupted (a crash, a closed laptop, Ctrl-C), or a few frames fail. The user runs
the same command again, or `resume`, and the tool redoes only what is not done: tasks that succeeded
and whose output files still match their recorded checksums are skipped, the rest are rendered.
Failed tasks are retried automatically with a back-off.

**Why this priority**: Long sequences fail partially; without safe resume and retries the local
runner is a toy. It is P2 because a first run works without it.

**Independent Test**: Run a bundle with a stub `orender` that fails a chosen frame on the first
attempt only; confirm the retry succeeds. Interrupt a run midway, change one finished output file,
resume, and confirm that exactly the unfinished tasks and the changed task are redone.

**Acceptance Scenarios**:

1. **Given** a task that fails once and then succeeds, **When** the retry policy allows a retry
   [NEEDS CLARIFICATION: Q10], **Then** the task succeeds on attempt 2 and the run log and the
   events show both attempts with a back-off between them.
2. **Given** a task that fails on every attempt, **When** the attempts are exhausted, **Then** the
   task is failed, the run continues with the other independent tasks, and the run's exit status is
   the failed-run code.
3. **Given** an interrupted run, **When** the run is resumed, **Then** tasks recorded as done with
   output files whose checksums still match are skipped, and every other task is redone.
4. **Given** a recorded output file that was changed or deleted since the run, **When** the run is
   resumed, **Then** its task is redone.
5. **Given** any attempt, **When** it ends, **Then** its standard output and standard error are in
   two separate log files for that attempt, and the run has a run log.

---

### User Story 5 - Machine-readable progress for the Blender add-on (Priority: P2)

The Blender add-on starts `orender-dispatch run --progress json` as a separate process and reads a
stream of JSON Lines events: run, step and task events (queued, started, retried, succeeded, failed,
cancelled), with frame numbers, attempts, exit codes and timings. The event schema is versioned and
published, so the add-on can parse it without guessing. Humans get readable output by default.

**Why this priority**: The add-on cannot show progress or errors without it, but the runner is
useful from a terminal without it.

**Independent Test**: Run stub-`orender` bundles with `--progress json` and validate every emitted
line against the published schema; run without the option and confirm human-readable output.

**Acceptance Scenarios**:

1. **Given** `--progress json` [NEEDS CLARIFICATION: Q11], **When** a run completes, **Then** every
   event validates against the published schema and carries the schema version.
2. **Given** a failing task, **When** its events are read, **Then** they carry the frame numbers,
   the attempt number, the exit code or signal, the reason and the timings.
3. **Given** an installed `orender` that reports JSON progress (openRender Spec 067, found through
   its capability report), **When** the runner runs, **Then** per-frame progress appears inside the
   runner's events and the event schema does not change; **Given** an `orender` that does not,
   **Then** a task's progress is its state transitions only.
4. **Given** no `--progress` option, **When** the run proceeds, **Then** the output is
   human-readable.

---

### User Story 6 - Refuse code that was not allowed (Priority: P2)

A bundle is code: RIB can name `RunProgram` and `DynamicLoad`, which run programs and load shared
objects on every worker. The collection step flags every such use in the manifest, and the local
runner refuses a flagged bundle unless the user has allowed it.

**Why this priority**: It protects the user's machine from a bundle they did not write, and the rule
must exist before any farm runs a bundle on shared workers.

**Independent Test**: Verify a bundle that flags a `RunProgram` use, run it without permission
(nothing starts), then run it with permission.

**Acceptance Scenarios**:

1. **Given** a bundle whose manifest flags a `RunProgram` or `DynamicLoad`, **When** it is run
   without permission [NEEDS CLARIFICATION: Q9], **Then** the run is refused before any process
   starts, with a message naming the flagged statements.
2. **Given** any command the tool starts, **When** it starts, **Then** it is started as an argument
   vector, never through a shell.

---

### User Story 7 - Test shared-storage path mapping on one machine (Priority: P3)

A render farm mixes macOS and Linux workers over shared storage, so one bundle root has different
paths on different workers (for example `/Volumes/render` and `/mnt/render`). The user supplies
path-mapping rules in OpenJD's format; the tool maps the template's `PATH` parameters through them,
and the local runner applies the same rules, so a mapped bundle can be tested on one machine before
it goes to a farm.

**Why this priority**: Farm submission needs it, but the local runner works on an unmapped bundle
without it.

**Independent Test**: Unit tests of the mapping function (longest-prefix match, no match, trailing
separator), and a local run of a bundle addressed through a mapped path.

**Acceptance Scenarios**:

1. **Given** rules that map `/Volumes/render` to `/mnt/render`, **When** a `PATH` parameter value is
   under `/Volumes/render`, **Then** it maps to the corresponding path under `/mnt/render`.
2. **Given** overlapping rules, **When** a value matches several, **Then** the longest source prefix
   wins.
3. **Given** a value that matches no rule, **When** mapping runs, **Then** it is unchanged.
4. **Given** a RIB that holds an absolute path, **When** the bundle runs, **Then** the path is not
   rewritten at run time.

---

### Edge Cases

- A frame range that matches no frame of the bundle: `orender` exits 0 and writes nothing, so the
  task must fail on the missing outputs, not succeed on the exit status.
- An unknown option reaching `orender`: it is only a warning with exit 0; the launcher builds a
  closed argument set so none is ever passed, and the success rule still needs the outputs.
- A frame list with gaps or steps (`1-20:2`): outputs expected only for the listed frames.
- A chunk whose frames are not consecutive: refused, never emitted (one `-f` cannot express it).
- A bundle root or output path containing spaces, non-ASCII characters or a trailing separator:
  handled without a shell, so no quoting is involved.
- Two tasks writing the same output file: the bundle check reports the collision.
- The run directory already holds state from a different bundle or a changed template: resume
  refuses it, with a reason, rather than skipping tasks.
- Disk full or output not writable: the task fails with the underlying reason and is retried
  according to the retry policy.
- The user cancels while a pre-step runs: no frame task starts, and the run ends as cancelled.
- A worker's own `$ORENDERHOME/.orenderrc` changes search paths [NEEDS CLARIFICATION: Q8].
- Output files of an earlier run exist before a new run starts: a task is judged by outputs that
  exist after its own attempt, so a stale file must not turn a failed attempt into a success.
- `orender` is not found through the option, `ORENDERHOME` or `PATH`: the run fails before any task
  starts, with a message that names the three places searched.
- A `-f` range given to `orender` matches no `FrameBegin` in a sequence RIB: reported as missing
  outputs.

## Requirements *(mandatory)*

### Functional Requirements

**Job model and template**

- **FR-001**: The tool MUST expose the job model as Go types: job, step, task, parameter and
  environment.
- **FR-002**: The tool MUST serialise a job to an OpenJD template with
  `specificationVersion: jobtemplate-2023-09`, as JSON, built and validated by the tool in Go (D1,
  D4).
- **FR-003**: A job MUST have these parameters: the bundle root (`PATH`, `objectType: DIRECTORY`),
  the output directory (`PATH`, `dataFlow: OUT`), the frame range, the threads per task, and the
  openRender executable or install root.
- **FR-004**: A job MUST have zero or more pre-steps and exactly one frame step. Every pre-step MUST
  be a step of its own, and the frame step MUST depend on them through `dependsOn`.
- **FR-005**: The pre-steps MUST include shader compilation (`oshader`) and texture baking
  (`otexmake`), and MAY include a pass that writes a GI cache or photon map that the frames read
  [NEEDS CLARIFICATION: Q6; recommended: shader compilation and texture baking only].
- **FR-006**: The frame step's task parameter MUST be the frame range, as one `INT` frame per task
  [NEEDS CLARIFICATION: Q1; recommended: one frame per task] or as a `CHUNK[INT]` with
  `rangeConstraint: CONTIGUOUS` (the `TASK_CHUNKING` extension). The tool MUST NOT emit a
  NONCONTIGUOUS chunk.
- **FR-007**: The tool MUST convert an OpenJD range (`a-b`, `a-b:s`) into `orender`'s `-f` syntax
  (`a:b`, `a:s:b`) through one function, and MUST reject an invalid, empty or non-integer range with
  a reason. Single frames, ranges, steps and chunk boundaries MUST each have table-driven tests with
  hand-written expectations.
- **FR-008**: The tool MUST validate a job model before it writes a template and MUST return an
  error that names the offending element for each violated rule.
- **FR-009**: Serialising a template and decoding it again MUST give an equal model (round trip).
- **FR-010**: A farm adapter MUST be able to add only farm-specific content (a queue environment, a
  storage profile, a job type) to the template. The tool MUST NOT define a second job model.
- **FR-011**: When `openjd check` is installed, the tests MUST run it over every generated template
  and require acceptance; when it is not installed, the test MUST be skipped with a visible reason
  (D1).

**Task launcher**

- **FR-012**: Every task MUST run the task launcher, a subcommand of the tool's own binary (D3,
  `launch`, name final at plan) installed on every worker [NEEDS CLARIFICATION: Q15 for how the
  template finds that binary on a worker]. It MUST be the single place that turns a task into an
  `orender` run, and every farm adapter MUST reuse it.
- **FR-013**: The launcher MUST change to the mapped bundle root as its working directory, because
  OpenJD has no working-directory field.
- **FR-014**: The launcher MUST set `SHADERS`, `TEXTURES` and `RIBS` to directories inside the
  bundle, and MUST keep a worker's `.orenderrc` out of the run or use it, per the answer to Q8
  [NEEDS CLARIFICATION: Q8; recommended: ignore it and pass the search paths explicitly].
- **FR-015**: The launcher MUST convert the task's frame or chunk into `orender`'s arguments for the
  bundle's scene layout: for one RIB per frame, the frame's file name (or a chunk's file names in
  order) and no `-f`; for one RIB per sequence, `-f` for the frame or chunk.
- **FR-016**: The launcher MUST run `orender` with `-t:N`, where N is the threads-per-task
  parameter, and MUST NOT pass `-P` or `-s`.
- **FR-017**: The launcher MUST check that every expected output file of the task's frames exists
  and is non-empty after `orender` ends, and MUST exit 0 only when `orender` exited 0 and every
  output exists. Otherwise it MUST exit non-zero and report which condition failed (non-zero exit,
  exit 255, exit 1, death by signal, missing output, empty output).
- **FR-018**: The launcher MUST NOT start any command through a shell; every command is an argument
  vector.
- **FR-019**: The launcher MUST find `orender` through an option, then `ORENDERHOME`, then `PATH`,
  and MUST fail before starting a render when none finds it.

**Job bundle**

- **FR-020**: A bundle MUST be one directory movable as a unit, holding `template.json` and
  `parameter_values.json`, named and laid out as an AWS Deadline Cloud job bundle so that spec 002
  can submit it as is [NEEDS CLARIFICATION: Q2; recommended: Deadline Cloud layout from the start].
- **FR-021**: A bundle MUST hold `scene/` with the RIB and the archives it reads, in one of two
  layouts, and the manifest MUST record which: one RIB per frame, named by a pattern whose
  zero-padding is recorded in the manifest (for example `frame.####.rib`), or one RIB per sequence
  with `FrameBegin`/`FrameEnd` blocks. The default layout is [NEEDS CLARIFICATION: Q4;
  recommended: one RIB per frame plus shared archives]. Both layouts MUST be supported.
- **FR-022**: The bundle check MUST refuse to split a sequence RIB that has no `FrameBegin`,
  because `-f` acts only at `FrameBegin`.
- **FR-023**: A bundle MUST hold `textures/`, `shaders/` (sources and optionally compiled objects)
  and any other file the scene reads, and an `output/` directory that the RIB's `Display`
  statements write to, relative to the bundle root. The output `PATH` parameter MUST name this
  directory. A `Display` path outside it MUST fail the bundle check [NEEDS CLARIFICATION: Q13;
  recommended: every `Display` writes under `output/`].
- **FR-024**: The manifest (`manifest.json`) MUST record every file with relative path, size and
  SHA-256, the openRender version the bundle was written for, the scene layout, the frame list, each
  frame's expected output files, and a flag for every `RunProgram` or `DynamicLoad` the scene uses.
  Whether the files written under `output/` are listed is [NEEDS CLARIFICATION: Q17].
- **FR-025**: Every path inside the bundle (RIB, template, manifest) MUST be relative to the bundle
  root.
- **FR-026**: `bundle verify` MUST check every checksum and MUST report all missing, changed and
  unreferenced files in one run, and any absolute path inside the bundle unless the path lies under
  a declared shared root.
- **FR-027**: The tool MUST NOT write RIB itself. A bundle is assembled from RIB and assets that a
  producer supplies, through a collection step that copies referenced files in and rewrites
  absolute references to relative ones. The scope of the rewriting is [NEEDS CLARIFICATION: Q7;
  recommended: only in the RIB statements the tool understands].
- **FR-028**: A mismatch between the installed openRender's version and the manifest's version MUST
  be handled as [NEEDS CLARIFICATION: Q18; recommended: a warning]. The tool MUST report the
  difference.

**Path mapping**

- **FR-029**: Path-mapping rules MUST use OpenJD's format (`source_path_format`, `source_path`,
  `destination_path`) and MUST apply only to the template's `PATH` parameters (the bundle root and
  the output directory).
- **FR-030**: Mapping MUST follow POSIX path rules, choose the longest matching source prefix, leave
  an unmatched value unchanged, and handle a trailing separator.
- **FR-031**: Absolute paths inside RIB MUST NOT be rewritten at run time.
- **FR-032**: The local runner MUST apply the same mapping rules, so a mapped bundle can be tested
  on one machine.

**Local runner**

- **FR-033**: `orender-dispatch run <bundle>` MUST build a frame queue in dependency order, pre-steps
  first, and MUST NOT start a task before the steps it depends on have succeeded.
- **FR-034**: The runner MUST bound concurrency to P processes times T threads, with P times T capped
  by the machine's core count unless the user overrides it. The defaults are [NEEDS CLARIFICATION:
  Q16]. It MUST NOT use `-P` or `-s`.
- **FR-035**: The runner MUST run each task through the launcher under a timeout. The default retries
  and timeout are [NEEDS CLARIFICATION: Q10; recommended: 2 retries and no timeout unless set].
- **FR-036**: The runner MUST cancel a task with SIGTERM to its process group and SIGKILL after a
  grace period (OpenJD `NOTIFY_THEN_TERMINATE` semantics), on timeout and on user cancellation.
- **FR-037**: A task MUST succeed only with exit status 0 and every expected output file of its
  frames existing and non-empty. Exit 255, exit 1, death by signal, a timeout or a missing output
  MUST be a failure with a reason.
- **FR-038**: The runner MUST retry a failed task up to the configured count with a back-off, and
  MUST continue other independent tasks when one task fails permanently.
- **FR-039**: The runner MUST keep a state file in the bundle's run directory that records each
  task's result, its output files and their checksums. A re-run or `resume` MUST skip tasks that are
  done and whose outputs still match, and MUST redo the rest. Resume MUST refuse a run directory
  that belongs to a different bundle or template.
- **FR-040**: The runner MUST write one log file per task attempt, with standard output and standard
  error kept apart, and a run log.
- **FR-041**: The runner MUST emit human-readable output by default and, with `--progress json`,
  JSON Lines events (run, step and task; queued, started, retried, succeeded, failed, cancelled)
  with frame numbers, attempts, exit codes and timings. The transport is [NEEDS CLARIFICATION: Q11;
  recommended: JSON Lines on stdout].
- **FR-042**: The event schema MUST be versioned and documented, and each event MUST carry the
  version. Until openRender Spec 067 lands, a task's progress MUST be its state transitions only.
  When the installed `orender` reports 067's JSON progress through its capability report, the runner
  MUST forward the per-frame progress inside its own events without changing their schema.
- **FR-043**: No subcommand may listen on a network port or run as a server or daemon
  [NEEDS CLARIFICATION: Q14; recommended: confirm].

**Command line, platforms, security**

- **FR-044**: The tool MUST provide subcommands (names settled at plan) to create or collect a
  bundle, validate it (template validation and `bundle verify`), show a summary, run it locally,
  report a run's status, resume a run, and `launch` (the worker-side launcher).
- **FR-045**: Every subcommand MUST have human-readable and JSON output, documented exit codes (0
  for success; distinct non-zero codes for a usage error, an invalid bundle and a failed run) and
  POSIX-style options.
- **FR-046**: The tool MUST build as one statically linked binary, without cgo, for macOS arm64,
  Linux x64 and Linux arm64. It MUST NOT bundle openRender and MUST check the installed version
  against the manifest (FR-028).
- **FR-047**: The manifest MUST flag every `RunProgram` or `DynamicLoad` that the scene uses, and the
  local runner MUST refuse a flagged bundle unless the user has allowed it [NEEDS CLARIFICATION:
  Q9; recommended: refused unless allowed per run].
- **FR-048**: The tool MUST NOT run a shell; every command it starts MUST be an argument vector.

**Tests**

- **FR-049**: The unit tests MUST cover: the job model (each type, each validation error, the range
  conversion, serialisation round trips); path mapping (POSIX rules, longest-prefix match, no
  match, a trailing separator); the manifest and `bundle verify` (a changed, a missing and an extra
  file); the launcher (working directory, environment, argument conversion for both layouts, exit
  status).
- **FR-050**: The runner tests MUST use a stub `orender` (a helper program that exits 0, 1 or 255,
  writes or omits outputs, hangs, or dies by a signal) and MUST cover: success needing exit 0 and
  every output, retries, timeout, cancellation, resume after an interrupted run, and JSON events
  validated against their published schema.
- **FR-051**: An end-to-end test MUST render a 10-frame bundle from an openRender example scene
  through the local runner (P times T at most 4) and compare every image, decoded pixel by pixel,
  with a direct `orender -f n` run of the same frame, also at a different `-t`. It needs an
  installed openRender, MUST be skipped with a visible reason where there is none, and is run by
  hand before merge on macOS arm64 and Linux x64.
- **FR-052**: No test MAY need the network, and no test or build step MAY call `git`.

### Key Entities

- **Job**: the canonical description of one render: parameters, pre-steps, the frame step. It
  serialises to an OpenJD template and is the contract every farm adapter consumes.
- **Step**: a named unit of work with a script, optional dependencies on other steps, and an
  optional parameter space. Pre-steps and the frame step are steps.
- **Task**: one execution of a step for one value of its parameter space; for the frame step, one
  frame or one contiguous chunk of frames.
- **Parameter**: a named, typed job input (`PATH`, `INT`, and so on) with its data-flow direction
  where it is a path.
- **Environment**: the environment variables and setup a step or the job needs on a worker.
- **Job bundle**: one directory holding the template, parameter values, scene, textures, shaders,
  output directory and manifest.
- **Manifest**: the record of every bundle file (relative path, size, SHA-256), the openRender
  version, the scene layout, the frame list, each frame's expected outputs, and the flags for
  `RunProgram` and `DynamicLoad`.
- **Path-mapping rule**: `source_path_format`, `source_path` and `destination_path`, applied to
  `PATH` parameters.
- **Task launcher**: the worker-side subcommand that turns a task into an `orender` run and judges it.
- **Run**: one execution of a bundle by the local runner: tasks, attempts, results and logs.
- **Run state**: the file in the bundle's run directory recording each task's result, outputs and
  checksums, from which a run resumes.
- **Progress event**: one versioned JSON Lines record of a run, step or task state change.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% of the templates generated in the tests pass the tool's own validator, and, where
  `openjd check` is installed, 100% are accepted by it; where it is absent, the skip reason is
  printed.
- **SC-002**: The range conversion gives the hand-written result for every case of its table (single
  frame, range, stepped range, chunk boundaries) and rejects 100% of the invalid inputs in the
  table, each with a reason.
- **SC-003**: A 10-frame bundle built from an openRender example scene renders through the local
  runner at P times T at most 4, and all 10 images equal, pixel by pixel after decoding, the same
  frame rendered directly with `orender -f n`, at the same `-t` and at a different `-t`.
- **SC-004**: In the stub-`orender` tests, 100% of the runs of "exit 0 with a missing output",
  "exit 255", "exit 1", "death by signal" and "timeout" end as a failed task with the matching
  reason, and none ends as a success.
- **SC-005**: After an interrupted run is resumed, tasks that were done with matching outputs are
  rendered 0 times again, and 100% of the unfinished or changed tasks are rendered.
- **SC-006**: `bundle verify` reports 100% of the changed, missing and unreferenced files and of the
  absolute paths seeded in a test bundle, all in one run.
- **SC-007**: 100% of the events emitted in the runner tests validate against the published schema,
  and every event carries the schema version.
- **SC-008**: During a run the number of simultaneously running `orender` processes never exceeds P,
  and P times T never exceeds the core-count cap unless the user overrides it.
- **SC-009**: A bundle moved to a different directory verifies and renders without any edit.
- **SC-010**: A bundle that flags `RunProgram` or `DynamicLoad` starts 0 processes when it is run
  without permission.
- **SC-011**: The tool builds as one statically linked binary without cgo for each of macOS arm64,
  Linux x64 and Linux arm64, and the unit and stub-runner test suites pass on macOS arm64 and Linux
  x64 with 0 tests needing the network and 0 calls to `git`.
- **SC-012**: A cancelled task's process group is gone within the grace period plus 5 seconds in the
  cancellation test.

## Assumptions

- The user installs openRender; the tool never ships, downloads or installs it.
- The tool targets macOS arm64, Linux x64 and Linux arm64; Windows is not supported.
- Non-GI renders are bit-identical at any `-t`, and a frame rendered alone equals the same frame of
  the sequence, so retries, resume and splitting frames across tasks are safe. A frame that uses
  GI is subject to the same property only as far as openRender guarantees it.
- `orender` facts relied on (openRender master `3a332e31`): `-f n`, `-f a:b`, `-f a:step:b`; `-f`
  skips frames at `FrameBegin` but parses the whole stream; `-t:N` sets threads; exit 0 means
  success, 255 means a reported or severe error or a missing RIB, 1 means some malformed arguments;
  an unknown option is only a warning with exit 0; a `-f` range that matches no frame exits 0, so
  exit 0 does not prove images were written; errors go to stderr and warnings to stdout; there is
  no machine-readable progress before openRender Spec 067; the default search paths begin with `.`;
  one `orender` process runs per task.
- Each task runs one `orender` process, because openRender allows one render session per process.
- Until openRender Spec 067 lands, progress inside a task is not available; this is not a blocker.
- Specs 002 to 005 (farm adapters) and the Blender add-on consume the bundle and template defined
  here; they are blocked by this spec, not the other way round.

## Out of Scope

- Any farm adapter (specs 002 to 005).
- Writing RIB from a DCC (the Blender add-on's job).
- `orender -P` and `-s` network rendering.
- Windows.
- A GUI.
- A server or daemon of any kind, including any listening network port [NEEDS CLARIFICATION: Q14].

## Open questions for clarify

Questions Q3, Q5 and Q12 of issue #1 are settled by D1 to D3. Each question below keeps the
recommended option first. Requirements above are written with the recommended option and carry the
marker until the maintainer answers.

- **Q1. Task granularity.** (A, recommended) one frame per task: simplest retry and resume, one
  output set per task. (B) `CHUNK[INT]` chunks, CONTIGUOUS only: fewer, longer tasks, less
  per-task start-up cost, but a retry redoes the whole chunk and a chunk-capable farm is needed.
- **Q2. Bundle layout.** (A, recommended) lay the bundle out as an AWS Deadline Cloud job bundle
  from the start (`template.json`, `parameter_values.json`): spec 002 submits it as is. (B) a layout
  of our own with an export step: free layout, but spec 002 needs a conversion.
- **Q4. Scene layout default.** (A, recommended) one RIB per frame plus shared archives: a task
  parses only its own frames. (B) one RIB per sequence: one file to write, but `-f` still parses
  the whole stream, so each task pays the parse cost of every frame. The bundle supports both either
  way.
- **Q6. Pre-steps.** (A, recommended) shader compilation and texture baking only. (B) also a GI
  pre-pass writing a cache or photon map the frames read: frames then depend on one shared file and
  one more step type.
- **Q7. Absolute-path rewriting in collect.** (A, recommended) rewrite only in the RIB statements
  the tool understands: robust references, but a path in an unknown statement stays and fails
  `bundle verify`. (B) leave the RIB untouched and require a relative-path producer: simpler tool,
  more burden on every producer.
- **Q8. Worker `.orenderrc`.** (A, recommended) ignore it and pass search paths explicitly:
  reproducible runs, but a worker's own site settings do not apply. (B) use it: site settings
  apply, but two workers can render the same bundle differently.
- **Q9. `RunProgram` and `DynamicLoad`.** (A, recommended) refused unless allowed per run: a safe
  default and a deliberate opt-in. (B) always refused: safest, but some scenes cannot render.
  (C) always allowed: no friction, but a bundle runs code on every worker unchecked.
- **Q10. Default retries and timeout.** (A, recommended) 2 retries and no timeout unless set: a
  transient failure is absorbed and a legitimately long frame is never killed. (B) other values:
  tell us which.
- **Q11. Progress transport.** (A, recommended) JSON Lines on stdout: the add-on reads its child's
  pipe. (B) a file the add-on tails: survives a closed pipe, but needs a path and polling.
- **Q13. Output rule.** (A, recommended) every `Display` writes under `output/` and the output
  parameter names that directory: one mapped, downloadable directory. (B) the output parameter
  points anywhere and collect rewrites `Display` names: more freedom, but collect must rewrite
  statements.
- **Q14. No listening port.** (A, recommended) confirm that no subcommand listens on a network port
  and that there is no server or daemon, so the AGPL remote-interaction clause never applies to an
  unmodified local run. (B) allow an optional listening mode: a later feature, with its own
  licence consequences.
- **Q15 (new). How the template finds the launcher on a worker.** The launcher is the tool's own
  binary on every worker (D3), but D3 does not say how the template names it. (A, recommended) the
  template runs `orender-dispatch` by name, found through the worker's `PATH`: simple, and the
  worker's own install decides the version. (B) a job parameter holds the full path of the binary:
  explicit, but one more parameter to map. (C) a fixed absolute install path: nothing to
  configure, but one location on every platform.
- **Q16 (new). Defaults of P and T for a local run.** The description caps P times T by the core
  count but gives no values when the user passes none. (A, recommended) derive them from the core
  count: T defaults to a small fixed value and P to as many processes as fit under the cap; the
  user can override both. (B) default to P = 1 and T = all cores: one frame at a time, the fewest
  moving parts. (C) require the user to pass both: no surprise, more typing. Which fixed value T
  takes in (A) is part of the answer.
- **Q17 (new). Files under `output/` and the manifest.** A render writes into `output/` after the
  manifest is made, so listing those files would make `bundle verify` report them as changed or
  unreferenced. (A, recommended) the manifest records `output/` as a directory and lists none of its
  files, and `bundle verify` ignores its contents (the run state records the outputs). (B) the
  manifest lists them after a run and verify checks them: one place for all checksums, but a
  bundle changes meaning after it is rendered.
- **Q18 (new). openRender version mismatch.** The manifest records the version the bundle was
  written for and the tool checks the installed one. (A, recommended) report the difference as a
  warning and run: a patch release rarely changes a render, and the user decides. (B) refuse to run
  on any difference: strict reproducibility, but every upgrade blocks every old bundle. (C) refuse
  only when the major or minor version differs.
