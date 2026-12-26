# Data model: Job model (OpenJD), job bundle, path mapping and local runner

**Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Research**: [research.md](research.md)

This file lists the Go types each package owns, their fields, their validation rules and their
state transitions. JSON field names are the ones written on disk. Wire formats are specified in
[contracts/](contracts/). Items marked **(P-n)** follow the decision of that number in plan.md (all approved 2026-12-17).

## 1. Job model (`internal/jobmodel`)

The model is the OpenJD `jobtemplate-2023-09` subset of research R5. A Go field maps one-to-one to
the template's JSON field. Optional fields are pointers or `omitempty` slices, so a round trip
gives an equal value (FR-009).

### Job

| Field | JSON | Type | Rule |
|---|---|---|---|
| SpecificationVersion | `specificationVersion` | string | Always `jobtemplate-2023-09`. |
| Name | `name` | string | 1 to 128 code points, no control characters. A format string limited to `Param.*`. |
| Description | `description` | *string | At most 2048 code points. |
| Parameters | `parameterDefinitions` | []ParameterDefinition | 1 to 50 when present. Names unique. |
| JobEnvironments | `jobEnvironments` | []Environment | Names unique among the job environments. A step environment name may not equal one of them. |
| Steps | `steps` | []Step | At least 1. Names unique. |

Job-level rules (FR-004, FR-008):

- Exactly one step is the frame step, the one with a `Frame` task parameter.
- Every other step is a pre-step.
- The frame step's dependencies name every pre-step.
- The dependency graph has no cycle.
- Every format-string reference names a defined parameter and appears in a field where its scope is
  allowed (R5).

### ParameterDefinition

| Field | JSON | Type | Rule |
|---|---|---|---|
| Name | `name` | string | Identifier: `[A-Za-z_][A-Za-z0-9_]*`, 1 to 64 characters. |
| Type | `type` | ParameterType | `STRING`, `INT`, `FLOAT` or `PATH`. |
| Description | `description` | *string | |
| Default | `default` | *Value | Of the parameter's type. A `PATH` default is relative and does not escape the template directory. |
| AllowedValues | `allowedValues` | []Value | |
| MinValue, MaxValue | `minValue`, `maxValue` | *Value | `INT` and `FLOAT` only. min ≤ max. |
| MinLength, MaxLength | `minLength`, `maxLength` | *int | `STRING` and `PATH` only. |
| ObjectType | `objectType` | *ObjectType | `PATH` only: `FILE` or `DIRECTORY`. |
| DataFlow | `dataFlow` | *DataFlow | `PATH` only: `NONE`, `IN`, `OUT` or `INOUT`. |

`Value` is a tagged union of an integer, a float and a string. An `INT` value decodes from a JSON
number or an integer string, as OpenJD allows.

### Step

| Field | JSON | Type | Rule |
|---|---|---|---|
| Name | `name` | string | 1 to 64 code points, no control characters, unique. |
| Description | `description` | *string | |
| Dependencies | `dependencies` | []Dependency | At least 1 entry when present. Each `dependsOn` names an existing step other than itself. |
| ParameterSpace | `parameterSpace` | *ParameterSpace | Absent for a pre-step (one task). |
| Script | `script` | StepScript | Required. |
| StepEnvironments | `stepEnvironments` | []Environment | Written by farm adapters only. Names unique within the step; different steps may reuse a name (OpenJD 2023-09 section 4). |
| HostRequirements | `hostRequirements` | *HostRequirements | Written by farm adapters only (FR-010). |

### ParameterSpace and TaskParameter

- `ParameterSpace{TaskParameterDefinitions []TaskParameter}` holds 1 to 16 entries, with no
  `combination`.
- `TaskParameter{Name, Type, Range}`:
  - `Type` is `INT` only (FR-006: never `CHUNK[INT]`).
  - `Range` is a string, either an `IntRangeExpr` or a format string that resolves to one
    (`{{Param.Frames}}`).

### StepScript, Action, Cancelation

- `StepScript{Actions{OnRun Action}}`.
- `Action{Command string; Args []string; Timeout *int; Cancelation *Cancelation}`:
  - `Command` is required and non-empty.
  - `Timeout`, when set, is a positive number of seconds.
- `Cancelation{Mode; NotifyPeriodInSeconds *int}`:
  - `Mode` is `NOTIFY_THEN_TERMINATE` or `TERMINATE`.
  - The period is 1 to 600 and is allowed only with `NOTIFY_THEN_TERMINATE`.

### Environment and HostRequirements

- `Environment{Name; Description; Script *EnvironmentScript; Variables map[string]string}`
  (OpenJD 2023-09-Template-Schemas, sections 1.1, 3 and 4). The rules, all of rule `environment`:
  - `Name` is 1 to 64 code points with no control character.
  - Job environment names are unique among the job environments. Step environment names are unique
    within one step and differ from every job environment name. Different steps may use one step
    environment name.
  - At least one of `Script` and `Variables` is present.
  - A variable name is `[A-Za-z_][A-Za-z0-9_]*`, 1 to 256 characters. A variable value is 0 to 2048
    code points.
- `EnvironmentScript{Actions{OnEnter, OnExit *Action}}`.
- `HostRequirements{Amounts []AmountRequirement; Attributes []AttributeRequirement}` (section 3.3).
  These are carried for adapters. The tool emits none. The rules, all of rule `host-requirement`:
  - An object that is given defines amounts, attributes or both, at most 50 entries together.
  - A capability name is `[<Identifier>:]amount.<Identifier>[.<Identifier>]*` for an amount and
    `[<Identifier>:]attr.<Identifier>[.<Identifier>]*` for an attribute, with `Identifier` =
    `[A-Za-z_][A-Za-z0-9_]*` (the vendor prefix too, so no hyphen), 1 to 100 characters. Two
    amounts, or two attributes, may not share a name, compared without case.
  - `AmountRequirement`: `Min` is a non-negative number, `Max` a positive one, and at least one is
    given. A `Max` below `Min` is not a violation (the schema does not make it one).
  - `AttributeRequirement`: at least one of `AnyOf` and `AllOf` is given, and both may be. A list
    that is given holds 1 to 50 values. A value is 1 to 100 characters of letters, digits, `_` and
    `-`, starting with a letter or `_`. For `attr.worker.os.family` and `attr.worker.cpu.arch`, an
    `AllOf` holds at most one value. No reserved-word check is made on `worker`, `job`, `step` or
    `task`.

### ValidationError

`ValidationError{Path string; Rule string; Message string}`:

- `Path` is the JSON path of the offending element, for example `steps[2].dependencies[0].dependsOn`.
- `Validate` returns every violation, joined with `errors.Join`.
- `Rule` comes from the fixed list in
  [contracts/template-subset.md](contracts/template-subset.md) ("Validation rules"), so tests
  compare it.

## 2. Frame ranges (`internal/framerange`)

- `List` is the sorted `[]int` an OpenJD `IntRangeExpr` expands to. Elements of the expression must not overlap (OpenJD, R5): an overlap is a parse error.
- `Parse(expr string) (List, error)` accepts the OpenJD grammar of R5 (subset of P-17). An error
  names the offending element.
- `Canonical(List) string` gives the shortest OpenJD form, for example `1-9:2`.
- `ToOrender(expr string) (string, error)` implements FR-007:
  - `n` becomes `n`;
  - `a-b` becomes `a:b`;
  - `a-b:s` becomes `a:s:b`.
  - It rejects an empty string, non-integers, a comma list, a zero or negative step, and a > b, each
    with a reason, because `orender -f` has no form for them.

## 3. Path mapping (`internal/pathmap`)

- `Rule{SourcePathFormat; SourcePath; DestinationPath}`, with JSON fields `source_path_format`,
  `source_path` and `destination_path`.
- `Rules{Version string; Rules []Rule}`, with JSON fields `version` (`pathmapping-1.0`) and
  `path_mapping_rules`.
- `Parse` rejects:
  - a version other than `pathmapping-1.0`;
  - a relative source path;
  - an empty destination;
  - a `URI` format.
- `Map(path string) (mapped string, rule *Rule)` matches whole components. The rule with the most
  source components wins, and of those the last in the list. Empty components are ignored. No match
  returns the input unchanged. A `WINDOWS` rule never matches (P-10).

## 4. Bundle and manifest (`internal/bundle`)

### Bundle layout (FR-020, FR-021, FR-023)

The layout is a fixed set of names relative to the bundle root:

- `template.json`
- `parameter_values.json`
- `asset_references.json`, optional (P-3)
- `manifest.json`
- `scene/`
- `textures/`
- `shaders/`
- `output/`
- `generated/` (P-5)
- `run/`, the default run directory (P-12)

The format is specified in [contracts/bundle-format.md](contracts/bundle-format.md).

### Manifest (`manifest.json`)

| Field | Type | Meaning |
|---|---|---|
| `format` | string | `orender-dispatch.manifest`. |
| `version` | string | The manifest format's SemVer, `1.0.0`. |
| `openrender_version` | string | The version the bundle was written for (P-18): an opaque word with no space or control character, as `orender -v` prints it (`1.4.0`, `1.4.0-nightly.20261224`, `1.4.0-dev.0.18`). Compared by equality, never parsed. |
| `scene.layout` | `per-frame` \| `sequence` | FR-021. |
| `scene.pattern` | string | `per-frame` only: for example `scene/frame.####.rib`, where `#` marks the zero-padded digits. |
| `scene.padding` | int | `per-frame` only: the count of `#`. |
| `scene.file` | string | `sequence` only: the sequence RIB. |
| `frames` | string | The canonical OpenJD range of every frame the scene holds. |
| `outputs` | map[string][]string | Frame number (as a decimal string) to the output files, relative to the bundle root, all under `output/`. |
| `directories` | []DirEntry | `output/`, `generated/` and `run/`, recorded as directories with `contents: "ignored"`. |
| `files` | []FileEntry | Every file outside the ignored directories (FR-024). |
| `procedurals` | []ProceduralFlag | Every `RunProgram`/`DynamicLoad` use (FR-047). |
| `native` | []NativeFlag | Every piece of native code the bundle carries (FR-053, P-25). |
| `shared_roots` | []string | Absolute roots whose paths `bundle verify` accepts (FR-026). |
| `presteps.shaders` | []ShaderJob | `{source, output, format: rslo\|slo, includes []string}`. `source` is a path relative to `shaders/` (the launcher passes `shaders/<source>`); `output` is the object's file name, written to `generated/shaders/<output>`; `format` is `rslo` or `slo`; `includes` lists the headers collect copied for this shader, sorted, each a bundle-relative path under `shaders/` that is also a `files` entry (FR-054). |
| `presteps.textures` | []TextureJob | `{input, output, mode, options []string}`; `input` is a path relative to `textures/` (the launcher passes `textures/<input>`); `output` is the baked file's name, written to `generated/textures/<output>`; `mode` is `texture`, `shadow`, `envlatl` or `envcube`; `options` are the `otexmake` arguments from collect's `--texture-option` (FR-054), never empty strings. |

- `FileEntry{path, size, sha256}`. The path is relative, slash-separated and valid UTF-8, with no
  `..` component, no `:` and no control characters. Paths are compared byte for byte; the tool does
  not normalise Unicode (A-1: Principle I leaves no normalisation table), so a file system that
  decomposes names can make a path read as `missing` on another host. Entries are sorted by path.
- `ProceduralFlag{kind: RunProgram|DynamicLoad, file, line, statement}`.
- `NativeFlag{path, kind: mach-o|elf|library-name|display-type, statement}`. `path` is the
  bundle-relative path of the flagged file for the file kinds, and of the RIB that holds the
  `Display` for `display-type`.
  - `mach-o` and `elf` are found by the file's magic number.
  - `library-name` is a file named `*.so`, `*.dylib` or `*.dsply`, or `.so` followed by one or
    more numeric version parts (`libfoo.so.1`, `libfoo.so.1.2`), compared without regard to case.
  - `display-type` is a `Display` whose type is not standard. `statement` is `file:line: <Display
    statement>`: its RIB file, line and statement text. It is empty for the file kinds.
- `StandardDisplayTypes(install *openrender.Install) map[string]bool` (P-28):
  - with an install, the built-in names that need no driver plus the base names of the install's
    `*.dsply` files;
  - with `nil`, the built-in list of [contracts/bundle-format.md](contracts/bundle-format.md)
    ("Standard display types").

Manifest rules:

- Every frame of `frames` has a non-empty `outputs` entry.
- No output path appears under two frames (spec edge case: collisions).
- The manifest does not list itself.
- Unknown fields are an error when the manifest is read.

### Verification report

`Report{Missing, Changed, Unreferenced []string; AbsolutePaths []AbsolutePath; RuleViolations
[]Violation; TemplateErrors []jobmodel.ValidationError; Procedurals []ProceduralFlag; Native
[]NativeFlag; Notes []Violation}`:

- `AbsolutePath{file, line, statement, path}`.
- `Violation{rule, file, line, statement, message}`. Its `rule` is one of the rule ids in
  [contracts/bundle-format.md](contracts/bundle-format.md) ("Verification rules") other than
  `missing`, `changed`, `unreferenced`, `absolute-path` and `template`, which have their own lists.
- `Procedurals` and `Native` are the flags **recomputed** from the RIB scan and the bundle's files
  (A-2), whatever the manifest says. They are information, not failures.
- `Notes` holds the non-failing findings. Today it holds one rule, `flags-divergence`: the
  recomputed flags differ from the manifest's `procedurals` or `native` (an entry missing from the
  manifest, or one the files no longer justify). `run` refuses on the union of the manifest's flags
  and `Procedurals`/`Native`.
- `Valid()` is true when `Missing`, `Changed`, `Unreferenced`, `AbsolutePaths`, `RuleViolations`
  and `TemplateErrors` are empty. `Procedurals`, `Native` and `Notes` never make it false.
- `Verify` takes the install as an input: `nil` means "no install", and the display-type flags then
  use the built-in list (P-28). The bundle check inside `run` (preflight step 2) passes `nil`; the
  `bundle verify` subcommand passes the install it finds.
- `bundle verify` gathers all of them in one pass (FR-026, SC-006).

## 5. openRender installation (`internal/openrender`)

- `Install{Home string; Layout SelfContained|FHS|Unknown; Orender, Oshader, Otexmake string;
  SearchDirs map[SearchKind][]string; Version string}`.
- `Locate(option string, env Getenv, look LookPath, fs StatFS) (Install, error)` follows R2.
- `ErrNotFound` lists the places searched: only the option when it is given (I-1).
- `ErrIncomplete` (P-27) names the missing install directories: no home or layout, or no
  `shaders`, `displays` or `geometry` directory. The launcher maps both errors to exit 20.
- `ProbeVersion(ctx, Runner) (string, error)` runs `orender -v` with stdin from `/dev/null` and a
  timeout.

## 6. Launcher (`internal/launcher`)

- `Request{Mode: render|shaders|textures; BundleRoot, OutputDir, GeneratedDir string; Frame int;
  Threads int; OpenRenderHome string}`. It is parsed from the `launch` arguments.
- `Plan{Dir string; Argv []string; Env []string; RCLines []string; ExpectedOutputs []string}` is
  pure: it is built from a Request, the manifest, an Install and the launcher's environment. It
  returns `ErrIncomplete` instead of a Plan when a required install directory is missing (P-27). It is
  the main unit-test surface for FR-013 to FR-016.
  - `RCLines` is the generated `.orenderrc`: exactly six `Option "searchpath"` lines
    ([contracts/launcher.md](contracts/launcher.md) step 5, research R1, P-1 alternative b).
  - `Env` is the launcher's environment without `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`,
    `PROCEDURALS`, `MODULES`, `GEOMETRIES`, `SHADERS_INCLUDE` and `PPINC`, and without any
    `ORENDERHOME`.
- `Attempt` performs a Plan.
  - It creates the private directory (`os.MkdirTemp` under the temporary directory; the function is
    injected for tests) and writes `RCLines` to `<dir>/.orenderrc`.
  - It appends `ORENDERHOME=<dir>` to `Env`, deletes stale outputs and runs the tool.
  - It removes the directory on every outcome.
- `Outcome{Kind; ExitCode int; Signal string; Missing, Empty []string}`:
  - `Kind` is one of `ok`, `exit-1`, `exit-255`, `exit-other`, `signal`, `missing-output`,
    `empty-output`, `not-found` (not found or incomplete, exit 20), `config` and `cancelled`.
  - It maps to the launcher's exit code ([contracts/launcher.md](contracts/launcher.md)).
  - **Two vocabularies, on purpose.** `Outcome.Kind` is the launcher's (hyphens: `exit-1`,
    `missing-output`). The runner's result `reason` and the event field `result.reason` are the
    runner's (underscores: `exit_1`, `missing_output`, plus the runner-only `timeout`,
    `launcher_not_found`, `start_error`). The runner maps one to the other from the launcher's exit
    code, never by parsing text.

## 7. Runner (`internal/runner`) and run state (`internal/runstate`)

### Options

`Options{Processes, Threads int; Oversubscribe bool; Retries int; Timeout time.Duration;
Grace time.Duration; AllowRunProgram, AllowDynamicLoad, AllowNativeCode bool; PathMapping *pathmap.Rules;
ParamOverrides map[string]string; RunDir string; Restart bool; Progress json|human}`.

Rules:

- `Processes ≥ 1` and `Threads ≥ 1`.
- Defaults (A-3): `Threads` is T0, which is 2 or `ThreadsPerTask` when `parameter_values.json` sets
  one, and `Processes` is `max(1, floor(NumCPU / Threads))`. When that product would exceed `NumCPU`
  (one core), `Threads` degrades to `min(T0, NumCPU)` and `Processes` to 1. A default never produces
  an error or a warning.
- `Processes × Threads ≤ NumCPU` applies **only to values the user supplied** (`--processes`,
  `--threads`), unless `Oversubscribe`; the error is a usage error (exit 2).
- `Retries ≥ 0`.
- `Timeout ≥ 0`, where 0 means none.
- `Grace` is between 1 s and 600 s. Its default is the template's `notifyPeriodInSeconds`.

### Task

- `TaskID` is `<step name>` for a pre-step and `<step name>/frame=<n>` for a frame task.
- `Task{ID; Step string; Frames []int; Argv []string; ExpectedOutputs []string; MaxAttempts int}`.
  `Argv` is the resolved `onRun` command and arguments (format strings substituted, `PATH` values
  mapped).
- `ExpectedOutputs` (A-6):
  - a frame task: the manifest's `outputs[<frame>]`;
  - the shaders pre-step: `generated/shaders/<ShaderJob.output>` for every `presteps.shaders`
    entry;
  - the textures pre-step: `generated/textures/<TextureJob.output>` for every `presteps.textures`
    entry.
  - All are relative to the bundle root. The runner checksums them after a successful attempt and
    records them in the state like frame outputs, so a pre-step whose outputs still match is
    `skipped` on resume.

### Task state machine (FR-033, FR-038; event names of FR-041)

```text
queued ──► started ──► succeeded
              │
              ├──► retried ──(back-off)──► started      (attempt < MaxAttempts, and the failure is not permanent)
              ├──► failed                               (attempt == MaxAttempts, or a permanent failure at any attempt)
              └──► cancelled                            (user cancel or run abort)
queued ──► cancelled                                    (a dependency failed or the run was cancelled)
queued ──► skipped                                      (resume: done and outputs match)
```

- A failure is permanent when its result reason is `openrender_not_found`, `config` or
  `launcher_not_found` (FR-038): the task fails at once, with no `retried` event and no back-off.
  Every other reason (a non-zero exit, a missing or empty output, a signal, a timeout,
  `start_error`) is retried while attempts remain. A cancelled attempt is never retried.
- A step is `succeeded` when all its tasks succeeded or were skipped.
- A step is `failed` when any task failed; then its dependants are `cancelled` with the reason
  `dependency-failed`.
- The run ends `succeeded`, `failed` or `cancelled`.
- `skipped` is a terminal state reported as an event (resume, FR-039, SC-005).

### Run state file (`<run dir>/state.json`)

| Field | Meaning |
|---|---|
| `format`, `version` | `orender-dispatch.runstate`, `1.0.0`. |
| `run_id` | A random 128-bit hexadecimal identifier, made at the first start. |
| `identity.manifest_sha256` | SHA-256 of `manifest.json` at the first start. |
| `identity.template_sha256` | SHA-256 of `template.json`. |
| `identity.parameters_sha256` | SHA-256 of the effective parameter values, excluding `Frames`, `ThreadsPerTask` and `OpenRenderHome`. The frames only say which tasks there are, so a run of a wider or narrower range is the same run; the other two do not change the images. |
| `tasks[id]` | `{state, attempts: [{n, started, ended, outcome, exit_code, signal, reason, stdout_log, stderr_log}], outputs: [{path, size, sha256}]}` |

- The file is written atomically (temporary file, `fsync`, `rename`) after every attempt.
- Resume rule (FR-039):
  - a run directory whose identity differs from the current bundle's is refused with a reason;
  - a task recorded `succeeded` whose every output still exists with the recorded size and SHA-256
    is `skipped`;
  - every other task of the current range is queued;
  - a task of the state that is not in the current range (a frame that left it) is not run, and its
    record is kept in the state as it was;
  - a task that is queued again keeps its recorded attempts and loses its recorded outputs. Its
    new attempts are numbered from the highest recorded `n` plus one (4, 5, 6 after 1 to 3), and it
    has its full retry count again: `max_attempts` of its events is that number plus the retries,
    and its first back-off is the first of the schedule. `--restart` starts a state of its own, so
    its numbering starts at 1.

### Logs (FR-040)

- `<run dir>/run.log` is the human-readable run log.
- `<run dir>/logs/<step>/<task>/attempt-<n>.stdout.log` and `.stderr.log` hold each attempt's
  output. `<step>` is the step name and `<task>` is the part of the task ID after the step: `frame=<n>`
  for a frame task, and `task` for a pre-step (a step with one task and no parameter), so the path
  is `logs/<step>/frame=<n>/...` or `logs/<step>/task/...`.
- Attempt numbers continue across a resume (see the resume rule), so a log of an earlier attempt is
  never overwritten by one of a resume. A resume numbers a task's next attempt past the highest
  attempt in the state and the highest `attempt-<n>.*` log in the task's log directory, so the
  partial logs of an attempt that never reached the state (killed with SIGKILL, or the machine
  died) are kept too; the number it skips is not in the state.
- The attempt's standard output and error are connected straight to those files. They never pass
  through the runner's own stdout (P-19).

## 8. Progress events (`internal/progress`)

- `Event` is a tagged union by `kind`: `run`, `step`, `task`, `warning`. The common fields are
  `schema`, `version`, `seq`, `time` and `run_id`.
- `Emitter` is an interface with two implementations:
  - `JSONLines` writes one compact JSON object per line to stdout, under a mutex;
  - `Human` writes text to stderr.
- With `--progress json` the human text still goes to stderr, so the two streams never mix
  (FR-041).
- The schema is specified in [contracts/progress-events.md](contracts/progress-events.md) and
  [contracts/progress-events.schema.json](contracts/progress-events.schema.json).
