# Contract: command line

**Covers**: FR-012, FR-041, FR-043 to FR-048. Subcommand and option names follow the approved
decisions plan.md P-7, P-16, P-2, P-12, P-25 and P-26.

## Conventions

- **One binary,** `orender-dispatch`. Subcommands are words, and options are long options:
  - `--name value` or `--name=value`;
  - options come before operands (POSIX Utility Syntax Guideline 9);
  - an option after an operand is a usage error.
- **`--json`** on any subcommand except `run`, `resume` and `launch` prints one JSON object on
  stdout instead of text. `run` and `resume` use `--progress json` (below). `launch` writes for the
  farm log and has no JSON form.
- **Human-readable diagnostics** always go to stderr.
- **No subcommand opens a listening socket,** forks into the background or installs itself as a
  service (FR-043).
- **Every command the tool starts is an argument vector.** No `sh -c`, no `exec.Command("sh", ...)`
  (FR-018, FR-048).
- **`--help`** on any subcommand prints its usage on stdout and exits 0.

## Exit codes (FR-045)

The same codes apply to every subcommand except `launch`, which has its own table in
[launcher.md](launcher.md).

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | Internal or I/O error not covered below, with a message. |
| 2 | Usage error: unknown subcommand or option, bad value, option after operand. |
| 3 | Invalid bundle or template: verification or validation failed. |
| 4 | Failed run: at least one task failed permanently. |
| 5 | Cancelled: the user interrupted the run (SIGINT or SIGTERM to the tool). |
| 6 | Refused: the bundle uses `RunProgram`/`DynamicLoad` (FR-047) or carries flagged native code (FR-053) without permission, or resume refused a foreign run directory (FR-039). |
| 7 | Environment: `orender` not found (FR-019), or a run directory that cannot be written. |

## Subcommands

### `orender-dispatch bundle collect [options] <scene RIB>...`

Builds a bundle from the producer's RIB files and the assets they reference (FR-027). It copies
files into `scene/`, `textures/` and `shaders/`, rewrites absolute references inside the statements
it understands, and writes `manifest.json`, `template.json` and `parameter_values.json`.

| Option | Default | Meaning |
|---|---|---|
| `--out <dir>` | required | The bundle root to create. Must not exist, or must be empty. |
| `--layout per-frame\|sequence` | `per-frame` | The scene layout (FR-021). |
| `--frames <range>` | all frames found | Restrict the frames recorded. |
| `--shared-root <dir>` | none, repeatable | Absolute roots left as written and accepted by verify. |
| `--shader <file.sl>` | none, repeatable | Add a shader source and an `oshader` pre-step entry. |
| `--shader-format rslo\|slo` | `rslo` | The pre-step's object format. |
| `--texture <in>=<out>[,mode=...]` | none, repeatable | Add a texture bake job (`otexmake` pre-step). |
| `--openrender-version <v>` | probed | The manifest's version (P-18). |
| `--openrender-home <dir>` | lookup | As for `launch`. |
| `--threads <n>` | 2 | The template default of `ThreadsPerTask`. |
| `--name <job name>` | the first RIB's base name | The template's `name`. |

Collect ends by running the same checks as `bundle verify` and exits 3 when they fail. The bundle
it leaves is then incomplete and can be inspected.

### `orender-dispatch bundle verify [--json] <bundle>`

Checks everything about a bundle in one pass and reports every problem (FR-026, SC-006):

- the manifest's files: missing, changed, unreferenced;
- absolute paths outside the shared roots;
- the RIB rules of [bundle-format.md](bundle-format.md);
- the template, through the job-model validator.

Exits 0 or 3.

### `orender-dispatch bundle show [--json] <bundle>`

Prints a summary: job name, frames, layout, pre-steps, parameters with their values, openRender
version, flagged procedurals, file count and total size. Exits 0, or 3 when the bundle cannot be
read.

### `orender-dispatch template validate [--json] <template.json>`

Validates a template against the supported subset and the job-model rules (FR-008), and prints every
error with its JSON path. Exits 0 or 3. When `openjd` is installed, the tests run `openjd check` on
the same files. That run is not part of this command.

### `orender-dispatch run [options] <bundle>`

Runs the bundle locally (FR-033 to FR-042). It resumes when the run directory holds a state file
that belongs to this bundle (FR-039).

| Option | Default | Meaning |
|---|---|---|
| `--processes <P>` | max(1, floor(cores / T)) | Concurrent `orender` processes (FR-034). |
| `--threads <T>` | 2, or `ThreadsPerTask` from `parameter_values.json` when set | Threads per process; overrides the parameter. |
| `--oversubscribe` | off | Allow P × T above the core count. |
| `--retries <n>` | 2 | Retries after the first attempt (P-2). |
| `--timeout <duration>` | none | Per-attempt timeout, as a Go duration (`45m`, `2h`) (P-2). |
| `--grace <duration>` | the template's `notifyPeriodInSeconds` | SIGTERM to SIGKILL grace period (P-2). |
| `--allow-run-program` | off | Permit `Procedural "RunProgram"` for this run (P-2). |
| `--allow-dynamic-load` | off | Permit `Procedural "DynamicLoad"` for this run (P-2). |
| `--allow-native-code` | off | Permit the bundle's flagged native code: shared objects, display drivers or shadeops inside the bundle (FR-053, P-25). |
| `--path-mapping <rules.json>` | none | OpenJD `pathmapping-1.0` rules (FR-032). |
| `--param <Name>=<value>` | none, repeatable | Override a job parameter (for example `Frames=1-5`). |
| `--run-dir <dir>` | `<bundle>/run` | Where state and logs go (P-12). |
| `--restart` | off | Discard an existing state of this bundle and start again. |
| `--progress human\|json` | `human` | `json`: JSON Lines events on stdout, text on stderr (FR-041). |
| `--openrender-home <dir>` | lookup | Passed to every launcher call when given. |

**Order of checks, before any process starts:**

1. Parse the options.
2. Read and verify the bundle (exit 3).
3. Check the flagged procedurals against the allow options (exit 6, SC-010).
4. Locate `orender` (exit 7).
5. Probe its version; a mismatch is a warning (FR-028).
6. Open or create the run directory and check its identity (exit 6).
7. Start tasks.

**Exit status:** 0 when every task succeeded or was skipped, 4 when any task failed permanently, 5
when cancelled.

### `orender-dispatch resume [options] <bundle>`

The same as `run` without `--restart`, except that a missing state file is an error (exit 6).

### `orender-dispatch status [--json] [--run-dir <dir>] <bundle>`

Reads the state file and prints each task's state, attempts, last reason and outputs. Exits 0, or 6
when there is no state or it belongs to a different bundle.

### `orender-dispatch launch <mode> [options]`

The worker-side task launcher (FR-012 to FR-019). `<mode>` is `render`, `shaders` or `textures`. See
[launcher.md](launcher.md).

### `orender-dispatch schema progress-events`

Prints the embedded JSON Schema of the progress events ([progress-events.md](progress-events.md))
and exits 0 (P-8).

### `orender-dispatch version [--json]`

Prints the tool's version, the Go version it was built with, its target, and the progress-event
schema version. The tool's version is set at build time with `-ldflags "-X ...version=<v>"` and is
`dev` otherwise. It is never read from version-control stamping, because builds use
`-buildvcs=false` (P-26).
