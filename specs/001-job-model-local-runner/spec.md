# Feature Specification: Job model (OpenJD), job bundle, path mapping and local runner

**Feature Branch**: `001-job-model-local-runner`

**Created**: 2026-12-17

**Status**: Draft (clarified 2026-12-17; plan decisions applied 2026-12-17)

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
  name was fixed at plan, P-7), installed on every worker. There is no interpreter dependency and no
  shell script on workers.
- **D4. The bundle's template and parameter files are JSON only** (`template.json`,
  `parameter_values.json`). No YAML anywhere.

The task-launcher form (formerly Q12), the use of an existing runtime library for the runner
(formerly Q3) and the implementation-language floor (formerly Q5) are settled by D1 to D3.

## Clarifications

### Session 2026-12-17

- Q: Task granularity: one frame per task or `CHUNK[INT]` chunks? → A: One frame per task (an `INT` task parameter). No `CHUNK[INT]` in this spec; chunking may come in a later spec.
- Q: Bundle layout: Deadline Cloud job bundle or a layout of our own? → A: An AWS Deadline Cloud job bundle from the start: `template.json`, `parameter_values.json` and an optional `asset_references.json` at its root.
- Q: Default scene layout? → A: One RIB per frame plus shared archives. One RIB per sequence stays supported; the producer chooses.
- Q: Which pre-steps? → A: Shader compilation (`oshader`) and texture baking (`otexmake`) only. A GI pre-pass is out of scope.
- Q: How far does collect rewrite absolute paths? → A: Only in the RIB statements it understands (`ReadArchive`, `Option "searchpath"`, string parameters that name existing files). Anything else is left as written and `bundle verify` reports it.
- Q: Worker `.orenderrc`? → A: The launcher ignores the worker's `$ORENDERHOME/.orenderrc` and passes the search paths explicitly.
- Q: `RunProgram` and `DynamicLoad`? → A: A bundle that uses either is refused unless it is allowed explicitly per run.
- Q: Default retries and timeout? → A: 2 retries (3 attempts) with back-off, and no timeout unless the user sets one; both overridable per run.
- Q: Progress transport? → A: With `--progress json`, JSON Lines events go to stdout and human-readable text goes to stderr.
- Q: Where may a `Display` write? → A: Every `Display` path lies under `output/`; the output `PATH` parameter names that directory; any other `Display` path fails the bundle check.
- Q: No listening port? → A: Confirmed as a requirement: no subcommand opens a listening network port or runs a server or a daemon.
- Q: How does the template find the launcher on a worker? → A: The template runs the launcher by name, `orender-dispatch`, found on each worker's `PATH`.
- Q: Defaults of P and T? → A: Default T = 2 threads per process; default P = as many processes as fit under the core-count cap (floor(cores/2), at least 1); both overridable; P times T is capped by the core count unless overridden.
- Q: Files under `output/` and the manifest? → A: The manifest records `output/` as a directory and lists none of its files; `bundle verify` ignores its contents; the run's state file records the rendered outputs and their checksums.
- Q: openRender version differing from the manifest's? → A: One warning (in the run log and as a progress event); the run continues.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Assemble and verify a job bundle (Priority: P1)

A producer (the Blender add-on, a script, a person) has RIB files and the assets they read. They
ask the tool to collect them into one directory, a job bundle, that can be moved as a unit to
shared storage or another machine. The bundle is laid out as an AWS Deadline Cloud job bundle and
holds the OpenJD template, its parameter values, the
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
   `textures/`, `shaders/`, `output/` and `manifest.json` (and `asset_references.json` where one is
   written), and the manifest lists every file outside `output/`, `generated/` and `run/` with
   relative path, size and SHA-256.
2. **Given** a valid bundle, **When** one file is changed, one is deleted and an unlisted file outside `output/`, `generated/` and `run/` is
   added, **Then** `bundle verify` reports the changed, the missing and the unreferenced file and
   exits with the invalid-bundle code.
3. **Given** a bundle whose RIB names an absolute path outside any declared shared root, **When** it
   is verified, **Then** verification fails and names the file, the statement and the path.
4. **Given** a sequence RIB without `FrameBegin` blocks, **When** the bundle check runs, **Then** it
   refuses to split the sequence into per-frame tasks, with a reason.
5. **Given** a RIB whose `Display` writes outside `output/`, **When** the
   bundle is checked, **Then** the check fails and names the statement.
6. **Given** a bundle moved to a different directory, **When** it is verified and run, **Then** it
   behaves identically, because every path inside it is relative to the bundle root.
7. **Given** a per-frame scene file name the layout cannot use, or a `--frames` value that asks for
   a frame the scene does not hold, **When** the user collects, **Then** collect exits 2 with a
   usage error before anything is written.

---

### User Story 2 - A valid, farm-neutral job template (Priority: P1)

A farm adapter author, or the add-on, needs one canonical description of a render job. The tool
builds an Open Job Description template (`specificationVersion: jobtemplate-2023-09`) from a typed
model: job parameters, optional pre-steps (shader compilation, texture baking), and one frame step
whose tasks (one frame each) run `orender` through the task launcher. The tool validates the model before it writes
the template, and the template it writes is accepted by `openjd check`.

**Why this priority**: The template is the contract between this tool and every farm. If it is
wrong, every adapter is wrong.

**Independent Test**: Construct jobs in Go through the model types, serialise them to JSON, decode
the JSON back and compare for equality; run the tool's own validator over valid and invalid
models; where `openjd check` is installed, run it over every generated template.

**Acceptance Scenarios**:

1. **Given** a job with a frame range, threads per task, a bundle root and an output directory,
   **When** the template is generated, **Then** it declares the bundle root as a `PATH` parameter of
   `objectType: DIRECTORY`, the output directory and the pre-step directory (`GeneratedDir`) as
   `PATH` parameters with `dataFlow: OUT`, and the frame range, the threads per task and the
   openRender install root as parameters (FR-003).
2. **Given** pre-steps for shader compilation and texture baking, **When** the template is
   generated, **Then** each is a step of its own and the frame step lists them in `dependsOn`.
3. **Given** a frame range written as an OpenJD range (`a-b` or `a-b:s`), **When** it is converted
   for `orender` (the launcher does this for the sequence layout), **Then** the result is `a:b` or `a:s:b` (the step sits in the middle) from one
   function with its own tests, and an invalid or empty range is rejected with a reason.
4. **Given** a frame step, **When** the template is generated, **Then** its task parameter is a
   single `INT` frame per task, and no `CHUNK[INT]` parameter or `TASK_CHUNKING` extension appears in
   the template.
5. **Given** a model that violates a rule (an unknown parameter reference, a dependency cycle, a
   duplicate step name, a step with no script, a range that is not an integer range), **When** it is
   validated, **Then** the validator returns an error that names the offending element.
6. **Given** a generated template and an installed `openjd check`, **When** the conformance test
   runs, **Then** `openjd check` accepts it; **When** `openjd check` is not installed, **Then** the
   test is skipped and the skip reason is visible in the test output.

---

### User Story 3 - Run a bundle on the local machine (Priority: P1)

A user runs `orender-dispatch run <bundle>`. The tool runs the pre-steps first, then renders the
frames with bounded concurrency (P processes times T threads), each task (one frame) through the
task launcher.
A task succeeds only if `orender` exited 0 and every expected output file of the task's frames
exists and is non-empty. The user ends with the images in the bundle's output directory.

**Why this priority**: This is the first working end-to-end value, and the reference behaviour that
every farm must match.

**Independent Test**: Run a 10-frame bundle built from a scene written for this repository (FR-051) with P times
T at most 4, then render each frame directly with `orender -f n` and compare every image decoded
pixel by pixel; repeat the direct runs with a different `-t`. Separately, run bundles against a
stub `orender` that exits 0, 1 or 255, omits outputs, hangs or dies by a signal.

**Acceptance Scenarios**:

1. **Given** a bundle with pre-steps and a frame step, **When** it runs, **Then** no frame task
   starts before every pre-step task has succeeded.
2. **Given** P = 2 and T = 2, **When** the frame step runs, **Then** at most 2 `orender` processes
   run at once, each with `-t:2`, and `-P` and `-s` are never passed. **Given** no P and no T on a
   machine of C cores, **Then** T is 2 and P is max(1, floor(C/2)); on C = 1 they degrade to P = 1
   and T = 1 with no error. **Given** a P and a T the user supplied whose product exceeds C and no
   `--oversubscribe`, **Then** the run is refused with a usage error; **Given** `--param
   ThreadsPerTask=N` with a product above C, **Then** it is refused the same way, because it is
   user-supplied like `--threads`.
3. **Given** an `orender` that exits 0 but wrote no output for one frame, **When** the task ends,
   **Then** the task fails with the reason "missing output" naming the frame and the file.
4. **Given** an `orender` that exits 255, exits 1, dies by a signal or exceeds the timeout, **When**
   the task ends, **Then** the task fails with a reason that distinguishes the four cases.
5. **Given** a task running, **When** the user cancels the run, **Then** the task's process group
   receives SIGTERM and, after the grace period, SIGKILL.
6. **Given** the installed `orender` and a bundle whose manifest names an openRender version,
   **When** the versions differ, **Then** the tool reports the difference as one warning (in the run
   log and as a progress event) and the run continues. **Given** an `orender` whose version cannot
   be read, **Then** the tool gives one `openrender_version_unreadable` warning and the run
   continues.
7. **Given** the 10-frame test bundle (FR-051), **When** it renders through the runner at P times T at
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

1. **Given** a task that fails once and then succeeds, **When** the default retry policy (2 retries,
   3 attempts) applies, **Then** the task succeeds on attempt 2 and the run log and the events show
   both attempts with a back-off between them.
2. **Given** a task that fails on every attempt, **When** the 3 attempts (or the count the user set)
   are exhausted, **Then** the
   task is failed, the run continues with the other independent tasks, and the run's exit status is
   the failed-run code.
3. **Given** an interrupted run, **When** the run is resumed, **Then** tasks recorded as done with
   output files whose checksums still match are skipped, and every other task is redone.
4. **Given** a recorded output file that was changed or deleted since the run, **When** the run is
   resumed, **Then** its task is redone. **Given** a re-run with another `--frames` range,
   **Then** it resumes the same state, and the attempts of a task that is redone are numbered past
   its earlier ones, with its full retry count again.
5. **Given** any attempt, **When** it ends, **Then** its standard output and standard error are in
   two separate log files for that attempt, and the run has a run log.

---

### User Story 5 - Machine-readable progress for the Blender add-on (Priority: P2)

The Blender add-on starts `orender-dispatch run --progress json` as a separate process and reads a
stream of JSON Lines events: run, step and task events (queued, started, retried, succeeded, failed,
cancelled, skipped), with frame numbers, attempts, exit codes and timings. The event schema is versioned and
published, so the add-on can parse it without guessing. Humans get readable output by default.

**Why this priority**: The add-on cannot show progress or errors without it, but the runner is
useful from a terminal without it.

**Independent Test**: Run stub-`orender` bundles with `--progress json` and validate every emitted
line against the published schema; run without the option and confirm human-readable output.

**Acceptance Scenarios**:

1. **Given** `--progress json`, **When** a run completes, **Then** every JSON Lines event on stdout
   validates against the published schema and carries the schema version, and the human-readable
   text goes to stderr only.
2. **Given** a failing task, **When** its events are read, **Then** they carry the frame numbers,
   the attempt number, the exit code or signal, the reason and the timings.
3. **Given** an installed `orender` that reports JSON progress (openRender Spec 067, found through
   its capability report), **When** the runner runs, **Then** per-frame progress appears inside the
   runner's events and the event schema does not change; **Given** an `orender` that does not,
   **Then** a task's progress is its state transitions only.
4. **Given** no `--progress` option, **When** the run proceeds, **Then** the output is
   human-readable.
5. **Given** `--progress json` and a reader of stdout that goes away, **When** the next event is
   written, **Then** the run is cancelled as an interrupt cancels it and exits with status 5.

---

### User Story 6 - Refuse code that was not allowed (Priority: P2)

A bundle is code: RIB can name `RunProgram` and `DynamicLoad`, which run programs and load shared
objects on every worker. A bundle can also carry native code that `orender` can load from inside
the bundle: shared objects, display drivers, shader DSO operands, and `Display` types that are not
openRender's standard ones (FR-053). The collection step flags every such use in the manifest, and the local
runner refuses a flagged bundle unless the user has allowed it explicitly for that run.

**Why this priority**: It protects the user's machine from a bundle they did not write, and the rule
must exist before any farm runs a bundle on shared workers.

**Independent Test**: Verify a bundle that flags a `RunProgram` use, run it without permission
(nothing starts), then run it with permission.

**Acceptance Scenarios**:

1. **Given** a bundle whose manifest flags a `RunProgram` or `DynamicLoad`, **When** it is run
   without the explicit per-run permission, **Then** the run is refused before any process
   starts, with a message naming the flagged statements.
2. **Given** any command the tool starts, **When** it starts, **Then** it is started as an argument
   vector, never through a shell.
3. **Given** a bundle that holds a Mach-O or ELF file, a `.so`, `.dylib` or `.dsply` file, or a
   `Display` of a type that is not standard (FR-053), **When** it is collected and verified,
   **Then** the manifest flags it (a file named `.so` followed by numeric version parts, such as
   `libfoo.so.1.2`, is flagged by name) and `bundle verify` reports it. **When** it is run without
   `--allow-native-code`, **Then** the run is refused before any process starts, naming the flagged
   files and statements.
4. **Given** a bundle whose `manifest.json` was edited by hand so that `procedurals` and `native`
   are empty although the scene uses `RunProgram` or holds a Mach-O file, **When** it is run without
   permission, **Then** the run is refused all the same, because the runner recomputes the flags
   from the RIB and the files; `bundle verify` notes the difference (`flags-divergence`).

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
- A producer asks for chunked tasks: not supported in this spec; every task is one frame.
- A bundle root or output path containing spaces, non-ASCII characters or a trailing separator:
  handled without a shell, so no quoting is involved.
- Two tasks writing the same output file: the bundle check reports the collision.
- The run directory already holds state from a different bundle or a changed template: resume
  refuses it, with a reason, rather than skipping tasks.
- Disk full or output not writable: the task fails with the underlying reason and is retried
  according to the retry policy. A failure to prepare the attempt's private directory or its
  `.orenderrc` is a permanent configuration failure (launcher exit 3, `config`) and is not
  retried, while a failed write by `orender` itself (exit 255) is retried.
- The user cancels while a pre-step runs: no frame task starts, and the run ends as cancelled.
- A worker's own `$ORENDERHOME/.orenderrc` changes search paths: the launcher ignores it and passes
  the search paths explicitly, so the render is unchanged.
- `orender-dispatch` is not on a worker's `PATH`: the task fails with a "command not found"
  reason; the tool does not search elsewhere. The local runner does not look the launcher up on
  `PATH` at all; it starts its own executable (FR-012).
- The installed openRender differs from the manifest's version: one warning, the run continues.
- A bundle flags `RunProgram` or `DynamicLoad` and no permission was given: refused before any
  process starts.
- An absolute path in a RIB statement the collect step does not understand: left as written, and
  `bundle verify` reports it.
- Output files of an earlier run exist before a new run starts: a task is judged by outputs that
  exist after its own attempt, so a stale file must not turn a failed attempt into a success. The
  launcher deletes the task's expected outputs before it starts `orender` (FR-017).
- `orender` is not found through the option, `ORENDERHOME` or `PATH`: the run fails before any task
  starts, with a message that names the places searched. A given `--openrender-home` with no
  executable `orender` fails the same way and names that directory: no other place is tried.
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
  the output directory (`PATH`, `dataFlow: OUT`), the directory the pre-steps write to
  (`GeneratedDir`, `PATH`, `objectType: DIRECTORY`, `dataFlow: OUT`, the bundle's `generated/`),
  the frame range, the threads per task, and the openRender install root (`OpenRenderHome`, a
  `STRING`, so it is never path-mapped; the value `auto` means the worker's `ORENDERHOME`, then
  `PATH`).
- **FR-004**: A job MUST have zero or more pre-steps and exactly one frame step. Every pre-step MUST
  be a step of its own, and the frame step MUST depend on them through `dependsOn`.
- **FR-005**: The pre-steps MUST be shader compilation (`oshader`) and texture baking
  (`otexmake`), and MUST NOT include a pass that writes a GI cache or photon map that the frames read (out of
  scope).
- **FR-006**: The frame step's task parameter MUST be the frame range, as one `INT` frame per task.
  The tool MUST NOT emit a `CHUNK[INT]` parameter or the `TASK_CHUNKING` extension.
- **FR-007**: The tool MUST convert an OpenJD range (`a-b`, `a-b:s`) into `orender`'s `-f` syntax
  (`a:b`, `a:s:b`) through one function, and MUST reject an invalid, empty or non-integer range with
  a reason. The launcher uses it to convert a frame range for the one-RIB-per-sequence layout.
  Single frames, ranges and stepped ranges MUST each have table-driven tests with hand-written
  expectations.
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
  `launch`, fixed at plan, P-7) installed on every worker. The template MUST run it by name, `orender-dispatch`, found through each
  worker's `PATH`. The launcher MUST be the single place that turns a task into an
  `orender` run, and every farm adapter MUST reuse it. The local runner instead starts its own
  executable as the launcher. It takes the path from `os.Executable()` and receives it as an
  injected dependency, so runner and launcher are always the same version. On the local machine the
  launcher is therefore not looked up on `PATH`; on a worker it always is.
- **FR-013**: The launcher MUST change to the mapped bundle root as its working directory, because
  OpenJD has no working-directory field.
- **FR-014**: The launcher MUST ignore the worker's `$ORENDERHOME/.orenderrc` and pass the search
  paths explicitly, as follows.
  - For each attempt it creates a private temporary directory under the worker's temporary
    directory (`os.MkdirTemp`). It writes there a generated `.orenderrc` and removes the directory
    after the attempt. Nothing is written into the bundle or shared storage.
  - In `orender`'s environment, `ORENDERHOME` points at that directory.
  - The generated file holds exactly six `Option "searchpath"` lines, one each for the `shader`,
    `texture`, `archive`, `display`, `procedural` and `geometry` paths. No line is ever left out, so
    no path keeps its compiled-in default, which begins with `.` (the bundle root).
  - Each line lists the bundle's directories first, relative to the bundle root (`generated/shaders`
    and `shaders`; `generated/textures` and `textures`; `scene`), then the openRender install's
    directories, found by its layout.
  - The lines contain no `&`, `@`, `.` or `%VAR%` element, so they replace the compiled-in defaults
    entirely.
  - The launcher also removes `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES` and
    `GEOMETRIES` from `orender`'s environment, and `SHADERS_INCLUDE` and `PPINC` (read by `oshader`)
    from the pre-steps' environment, so a worker's own values cannot reach a search path.
  - When the launcher cannot determine the install's directories, it MUST refuse the task with an
    environment error, before any tool starts, naming what is missing. The directories cannot be
    determined when no install home or layout is found, or when the install's `shaders`, `displays`
    or `geometry` directory does not exist. It MUST NOT write a line without them.
  - The tests MUST check:
    - that the generated file holds the six `Option "searchpath"` lines and nothing else;
    - that a task whose install lacks its `shaders`, `displays` or `geometry` directory, or has no
      home, is refused with the environment error and starts no process;
    - that a worker `.orenderrc` setting other search paths gives the same render as no such file.
- **FR-015**: The launcher MUST convert the task's frame into `orender`'s arguments for the bundle's
  scene layout: for one RIB per frame, the frame's file name and no `-f`; for one RIB per sequence,
  `-f` for the frame.
- **FR-016**: The launcher MUST run `orender` with `-t:N`, where N is the threads-per-task
  parameter, and MUST NOT pass `-P` or `-s`.
- **FR-017**: The launcher MUST check that every expected output file of the task's frames exists
  and is non-empty after `orender` ends, and MUST exit 0 only when `orender` exited 0 and every
  output exists. Otherwise it MUST exit non-zero and report which condition failed (non-zero exit,
  exit 255, exit 1, death by signal, missing output, empty output). Before it starts `orender`, the
  launcher MUST delete every expected output file of the task's frames that already exists, so that
  only files written by this attempt count.
- **FR-018**: The launcher MUST NOT start any command through a shell; every command is an argument
  vector.
- **FR-019**: The launcher MUST find `orender` through an option, then `ORENDERHOME`, then `PATH`,
  and MUST fail before starting a render when none finds it. When the option is given (not `auto`),
  it is the only place searched, so a wrong value never selects another install. An `ORENDERHOME`
  that holds no executable `orender` is passed over for `PATH`.

**Job bundle**

- **FR-020**: A bundle MUST be one directory movable as a unit, holding `template.json`, `parameter_values.json` and, optionally,
  `asset_references.json` at its root, named and laid out as an AWS Deadline Cloud job bundle so
  that spec 002 can submit it as is.
- **FR-021**: A bundle MUST hold `scene/` with the RIB and the archives it reads, in one of two
  layouts, and the manifest MUST record which: one RIB per frame, named by a pattern whose
  zero-padding is recorded in the manifest (for example `frame.####.rib`), or one RIB per sequence
  with `FrameBegin`/`FrameEnd` blocks. The default layout is one RIB per frame plus shared archives. Both layouts
  MUST be supported, and the producer chooses.
- **FR-022**: The bundle check MUST refuse to split a sequence RIB that has no `FrameBegin`,
  because `-f` acts only at `FrameBegin`.
- **FR-023**: A bundle MUST hold `textures/`, `shaders/` (sources and optionally compiled objects)
  and any other file the scene reads, and an `output/` directory that the RIB's `Display`
  statements write to, relative to the bundle root. The output `PATH` parameter MUST name this
  directory. Every `Display` path MUST lie under it, and any other `Display` path MUST
  fail the bundle check, naming the statement.
- **FR-024**: The manifest (`manifest.json`) MUST record:
  - every file outside `output/`, `generated/` and `run/`, with relative path, size and SHA-256;
  - the openRender version the bundle was written for;
  - the scene layout;
  - the frame list;
  - each frame's expected output files;
  - a flag for every `RunProgram` or `DynamicLoad` the scene uses;
  - a flag for every piece of native code the bundle carries (FR-053).

  It MUST record `output/`, `generated/` (written by the pre-steps) and `run/` (the local runner's
  default run directory) as directories and MUST NOT list any file under them. `bundle verify` MUST
  ignore their contents. The run state records the rendered outputs and their checksums (FR-039).
- **FR-025**: Every path inside the bundle (RIB, template, manifest) MUST be relative to the bundle
  root. A bundle path MUST be valid UTF-8 with no `..` component, no `:` and no control character.
  Paths are compared byte for byte: the tool does not normalise Unicode, so a producer on a host whose
  file system decomposes names (macOS) and one that does not (Linux) can disagree about a name, and
  `bundle verify` then reports the file as missing or unreferenced rather than silently matching it.
- **FR-026**: `bundle verify` MUST check every checksum and MUST report all missing, changed and
  unreferenced files in one run, and any absolute path inside the bundle unless the path lies under
  a declared shared root. It accepts an `asset_references.json` and ignores the absolute paths in it
  (spec 002 writes that file; P-3).
- **FR-027**: The tool MUST NOT write scene RIB itself. The one exception is the launcher's
  generated per-attempt `.orenderrc` (FR-014). It is configuration only, holds only
  `Option "searchpath"` lines, lives in a temporary directory outside the bundle, and is removed
  after the attempt. A bundle is assembled from RIB and assets that a producer supplies, through a collection step that copies referenced files in and rewrites
  absolute references to relative ones, and relative names that contain a directory to the
  bundle path of their copy, only in the RIB statements it understands (`ReadArchive`,
  `Procedural "DelayedReadArchive"`, `Option "searchpath"`, and string parameters that name
  existing files). A bare relative name (no `/`) stays as written. `DelayedReadArchive` is handled
  like `ReadArchive`: its file is copied and followed, and its name is rewritten and checked, but
  it is not expanded in place, because `orender` reads it at render time. It MUST leave any other
  absolute path as written, and `bundle verify` MUST report it (FR-026).
- **FR-028**: A mismatch between the installed openRender's version and the manifest's version MUST
  be reported as one warning, in the run log and as a progress event, and the run MUST continue.
  The version is an opaque word, compared by equality: any shape `orender -v` prints is accepted
  (`1.4.0`, `1.4.0-nightly.20261224`, `1.4.0-dev.0.18`). When `orender -v` cannot be run or read,
  the run gives one warning, `openrender_version_unreadable` ("could not read the openRender
  version: <cause>"), and continues; no mismatch warning is made then.

**Path mapping**

- **FR-029**: Path-mapping rules MUST use OpenJD's format (`source_path_format`, `source_path`,
  `destination_path`) and MUST apply only to the template's `PATH` parameters (the bundle root, the
  output directory and the pre-step directory).
- **FR-030**: Mapping MUST follow POSIX path rules, choose the longest matching source prefix, leave
  an unmatched value unchanged, and handle a trailing separator.
- **FR-031**: Absolute paths inside RIB MUST NOT be rewritten at run time.
- **FR-032**: The local runner MUST apply the same mapping rules, so a mapped bundle can be tested
  on one machine.

**Local runner**

- **FR-033**: `orender-dispatch run <bundle>` MUST build a frame queue in dependency order, pre-steps
  first, and MUST NOT start a task before the steps it depends on have succeeded.
- **FR-034**: The runner MUST bound concurrency to P processes times T threads, with P times T capped
  by the machine's core count unless the user overrides it. The default T is 2 threads per process;
  the default P is as many processes as fit under the cap, floor(cores/T) (floor(cores/2) with the
  default T), and at least 1. The user MUST be able to override both. It MUST NOT use `-P` or `-s`.
  `--param ThreadsPerTask=N` is user-supplied like `--threads`: it is subject to the cap and to
  `--oversubscribe`, where the bundle's own `ThreadsPerTask` is only a default.
  - The cap is an error (exit 2) only for values the user supplied: P and T both given, or one given
    so that P times T exceeds the cores, unless `--oversubscribe`.
  - A default never errors. P defaults to max(1, floor(cores/T)); when that product would exceed
    the cores (one core), T degrades to min(its default, cores), so the default P times T never exceeds the
    cores and a bare `run` works on every machine.
- **FR-035**: The runner MUST run each task through the launcher. The default is 2 retries
  (3 attempts) with back-off and no timeout; the user MUST be able to override the retry count and
  set a per-attempt timeout per run.
- **FR-036**: The runner MUST cancel a task with SIGTERM to its process group and SIGKILL after a
  grace period (OpenJD `NOTIFY_THEN_TERMINATE` semantics), on timeout and on user cancellation.
- **FR-037**: A task MUST succeed only with exit status 0 and every expected output file of its
  frames existing and non-empty. Exit 255, exit 1, death by signal, a timeout, a missing output or
  an empty output MUST be a failure with a reason.
- **FR-038**: The runner MUST retry a failed task up to the configured count with a back-off, and
  MUST continue other independent tasks when one task fails permanently. A failure that another
  attempt cannot change, with the result reason `openrender_not_found`, `config` or
  `launcher_not_found`, MUST fail the task at once, with no retry and no back-off; every other
  failure is retried.
- **FR-039**: The runner MUST keep a state file in the bundle's run directory that records each
  task's result, its output files and their checksums.
  - The run directory is `<bundle>/run/` by default and can be overridden with `--run-dir`.
  - A re-run (`run` resumes automatically when the state's identity matches) or `resume` MUST skip
    tasks that are done and whose outputs still match, and MUST redo the rest.
  - `--restart` discards the state.
  - Resume MUST refuse a run directory that belongs to a different bundle or template, with the
    refused-run exit code.
  - The `Frames` parameter is not part of the run's identity (nor are `ThreadsPerTask` and
    `OpenRenderHome`): a re-run with another range resumes the same state, and the record of a
    frame that left the range is kept as it was.
  - Attempt numbers continue across a resume, and a task that is queued again has its full retry
    budget again. A resume numbers a task's next attempt past the highest attempt in the state and
    past the highest attempt log in the task's log directory, so the logs of an attempt that never
    reached the state (a SIGKILL, a machine that died) are never overwritten.
- **FR-040**: The runner MUST write one log file per task attempt, with standard output and standard
  error kept apart, and a run log.
- **FR-041**: The runner MUST emit human-readable output by default and, with `--progress json`,
  JSON Lines events (run, step and task; queued, started, retried, succeeded, failed, cancelled,
  skipped, and a warning event) with frame numbers, attempts, exit codes and timings. The events MUST go to
  stdout and the human-readable text to stderr. A progress stream that breaks (the first failed
  write of an event to stdout, a closed pipe included) MUST cancel the run as an interrupt does and
  end it with exit status 5; the process is not ended by SIGPIPE.
- **FR-042**: The event schema MUST be versioned and documented, and each event MUST carry the
  version. A task's progress MUST be its state transitions only.
  - Schema 1.0.0 MUST reserve a task state `progress` (with the attempt and a fraction from 0 to 1),
    so that forwarding openRender Spec 067's per-frame progress later does not change the schema.
  - This spec emits no `progress` event.
  - Detecting 067 through `orender`'s capability report, and forwarding its progress, are deferred
    to the follow-up issue v2-labs/orender-dispatch#7. No task of this spec covers that half.
- **FR-043**: No subcommand MAY listen on a network port or run as a server or daemon.

**Command line, platforms, security**

- **FR-044**: The tool MUST provide subcommands (names fixed at plan, P-7) to create or collect a
  bundle, validate it (template validation and `bundle verify`), show a summary, run it locally,
  report a run's status, resume a run, and `launch` (the worker-side launcher). A per-frame scene
  file name that the layout cannot use, and a `--frames` value that asks for a frame the scene does
  not hold, are usage errors (exit 2), reported before anything is written.
- **FR-045**: Every subcommand except `launch` MUST have human-readable and JSON output (for `run` and
  `resume`, JSON is `--progress json`; for the others, `--json`), documented exit codes (0 for
  success; distinct non-zero codes for a usage error, an invalid bundle and a failed run) and
  POSIX-style options. `launch` writes for the farm log, has no JSON form and has its own exit-code
  table.
- **FR-046**: The tool MUST build as one binary with `CGO_ENABLED=0` for macOS arm64, Linux x64
  and Linux arm64.
  - On Linux the binary MUST be statically linked: no program interpreter (`PT_INTERP`) and no
    needed library (`DT_NEEDED`).
  - On macOS, where Go always links the system library dynamically, it MUST import no library but
    `libSystem` and `libresolv` (both ship with macOS; Go's `os` package binds `libresolv` with or without cgo).
  - A test MUST check the host binary with `debug/elf` and `debug/macho`.
  - The tool MUST NOT bundle openRender and MUST check the installed version against the manifest
    (FR-028).
- **FR-047**: The manifest MUST flag every `RunProgram` or `DynamicLoad` that the scene uses, and the
  local runner MUST refuse a flagged bundle, before any process starts, unless the user has allowed
  it explicitly for that run. The manifest is not trusted for this decision: `bundle verify` and
  `run` recompute the flags from the RIB scan and the bundle's files, and `run` refuses on the union
  of the manifest's flags and the recomputed ones. A difference between the two is reported by
  `bundle verify` as a note (rule `flags-divergence`), not as a failure.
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
- **FR-051**: An end-to-end test MUST render a 10-frame bundle through the local runner (P times T at
  most 4) and compare every image, decoded pixel by pixel, with a direct `orender -f n` run of the
  same frame, also at a different `-t`.
  - The scene is written for this repository, in both scene layouts, and uses only shaders openRender
    ships.
  - It writes 8-bit PNG images, decoded with the standard library's `image/png`.
  - The direct runs use the launcher's environment, including the generated `.orenderrc` (FR-014).
  - The test needs an installed openRender, MUST be skipped with a visible reason where there is
    none, and is run by hand before merge on macOS arm64 and Linux x64.
- **FR-052**: No test MAY need the network, and no test or build step MAY call `git`.

**Native code**

- **FR-053**: A bundle can carry native code that `orender` loads without `RunProgram` or
  `DynamicLoad`: for instance a `Display` whose type names a driver file inside the bundle, because
  `orender` opens a name that contains a directory as written. The rules:
  - The collection step MUST flag in the manifest:
    - every Mach-O or ELF file in the bundle;
    - every file named `.so`, `.dylib` or `.dsply`, or `.so` followed by one or more numeric version
      parts (`libfoo.so.1`, `libfoo.so.1.2`), compared without regard to case;
    - every `Display` type that is not standard:
      - with an install found, the standard types are those the install ships (its `*.dsply`
        drivers and the names built into `orender`);
      - with no install found (for instance when only `--openrender-version` is given), they are a
        built-in list of openRender's standard display types, and collect still succeeds.
  - `bundle verify` MUST report these flags, recomputed from the bundle's files and RIB, and MUST
    note any difference from the manifest's (rule `flags-divergence`, not a failure).
  - The local runner MUST refuse a flagged bundle, before any process starts, unless the user has
    allowed it explicitly for that run with `--allow-native-code`. It refuses on the union of the
    manifest's flags and the flags it recomputes, so a manifest edited to drop a flag does not open
    the bundle. The bundle check inside `run` (preflight step 2) has no install yet, so it classifies
    `Display` types with the built-in list and the runner does not refuse on those provisional
    flags. It decides display types against the install's own list once it has located the install,
    still before any process starts.

**Collect: shader includes and texture options**

- **FR-054**: The collection step MUST follow the `#include` lines of every shader it copies for an
  `oshader` pre-step, recursively, resolving each as `oshader -I` does: first the including file's
  own directory, then each `--shader-include` directory in the order given. It MUST copy every
  header it finds into `shaders/` (keeping the path under the directory it was found in, so
  `#include "sub/x.slh"` still resolves through `-I shaders`) and record the copies in the
  pre-step's `includes`. A header that no directory resolves, or two headers that would land on the
  same bundle path, MUST fail the collection with an error naming the shader, the line and the
  directories searched. It MUST accept a repeatable `--texture-option <opt>` that fills every
  texture pre-step's `options` (arguments passed to `otexmake`, never to a shell).

### Key Entities

- **Job**: the canonical description of one render: parameters, pre-steps, the frame step. It
  serialises to an OpenJD template and is the contract every farm adapter consumes.
- **Step**: a named unit of work with a script, optional dependencies on other steps, and an
  optional parameter space. Pre-steps and the frame step are steps.
- **Task**: one execution of a step for one value of its parameter space; for the frame step, one
  frame.
- **Parameter**: a named, typed job input (`PATH`, `INT`, and so on) with its data-flow direction
  where it is a path.
- **Environment**: the environment variables and setup a step or the job needs on a worker.
- **Job bundle**: one directory, laid out as an AWS Deadline Cloud job bundle, holding the template,
  parameter values, scene, textures, shaders, output directory and manifest.
- **Manifest**: the record of every bundle file outside `output/`, `generated/` and `run/`
  (relative path, size, SHA-256; those three are recorded as directories only), the openRender
  version, the scene layout, the frame list, each frame's expected outputs, the flags for
  `RunProgram` and `DynamicLoad`, and the flags for native code (FR-053).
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
  frame, range, stepped range) and rejects 100% of the invalid inputs in the
  table, each with a reason.
- **SC-003**: A 10-frame bundle renders through the local runner at P times T at most 4, and all 10
  images equal, pixel by pixel, the same frame rendered directly with `orender -f n`, at the same
  `-t` and at a different `-t`. The scene is written for this repository, in both layouts, with
  shipped shaders only. Its images are 8-bit PNG, decoded with `image/png`.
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
- **SC-010**: A bundle that flags `RunProgram`, `DynamicLoad` or native code starts 0 processes
  when it is run without the matching explicit per-run permission, including a bundle whose manifest
  was edited to list no flags (the runner's recomputed flags decide).
- **SC-011**: The tool builds with `CGO_ENABLED=0` for each of macOS arm64, Linux x64 and Linux
  arm64. The Linux binaries have no program interpreter and no needed library. The macOS binary
  imports only `libSystem` and `libresolv` (both ship with macOS; Go's `os` package binds `libresolv` with or without cgo). A test checks the host binary with `debug/elf` and `debug/macho`. The
  unit and stub-runner test suites pass on macOS arm64 and Linux x64 with 0 tests needing the
  network and 0 calls to `git`.
- **SC-012**: A cancelled task's process group is gone within the grace period plus 5 seconds in the
  cancellation test.

## Assumptions

- The user installs openRender; the tool never ships, downloads or installs it.
- The tool targets macOS arm64, Linux x64 and Linux arm64; Windows is not supported.
- Non-GI renders are bit-identical at any `-t`, and a frame rendered alone equals the same frame of
  the sequence, so retries, resume and splitting frames across tasks are safe. A frame that uses
  GI is subject to the same property only as far as openRender guarantees it.
- `orender` facts relied on (measured against openRender master `3a332e31`; the plan's and the
  research's source reading, such as the display-type list, was done at master `693abcb7`): `-f n`, `-f a:b`, `-f a:step:b`; `-f`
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
- A server or daemon of any kind, including any listening network port.
- A GI pre-pass (writing an irradiance cache or photon map that the frames read).
- Chunked tasks (`CHUNK[INT]`, `TASK_CHUNKING`); a later spec may add them.
