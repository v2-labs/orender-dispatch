# Contract: command line

**Covers**: FR-012, FR-041, FR-043 to FR-048. Subcommand and option names follow the approved
decisions plan.md P-7, P-16, P-2, P-12, P-25 and P-26.

## Conventions

- **One binary,** `orender-dispatch`. Subcommands are words, and options are long options:
  - `--name value` or `--name=value`;
  - options come before operands (POSIX Utility Syntax Guideline 9);
  - an option after an operand is a usage error.
- **`--json`** on any subcommand except `run`, `resume`, `launch` and `schema` prints one JSON
  object on stdout instead of text. `run` and `resume` use `--progress json` (below). `launch`
  writes for the farm log and has no JSON form. `schema` prints the JSON Schema itself (FR-045).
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
| 7 | Environment: `orender` not found (FR-019), or a run directory that cannot be written; for `bundle collect`, no openRender version given and none probed (P-18). |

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
| `--shader <file.sl>` | none, repeatable | Add a shader source and an `oshader` pre-step entry. Its `#include` lines are followed and the headers copied into `shaders/` (FR-054). |
| `--shader-include <dir>` | none, repeatable | A directory searched for a shader's `#include`, after the including file's own directory, in the order given (FR-054). |
| `--shader-format rslo\|slo` | `rslo` | The pre-step's object format. |
| `--texture <in>=<out>[,mode=...]` | none, repeatable | Add a texture bake job (`otexmake` pre-step). |
| `--texture-option <opt>` | none, repeatable | An `otexmake` argument, appended in order to the `options` of every `--texture` entry (FR-054). Requires at least one `--texture` (else exit 2); an empty option is exit 2. |
| `--openrender-version <v>` | probed | The manifest's version (P-18): any word with no space or control character, such as `1.4.0`, `1.4.0-nightly.20261224` or `1.4.0-dev.0.18`. |
| `--openrender-home <dir>` | lookup | As for `launch`. |
| `--threads <n>` | 2 | The template default of `ThreadsPerTask`. A value below 1, `0` included, is a usage error (exit 2) naming the option; leaving it out gives the default. |
| `--name <job name>` | the first RIB's base name | The template's `name`. |

Collect ends by running the same checks as `bundle verify` and exits 3 when they fail. The bundle
it leaves is then incomplete and can be inspected.

With `--layout per-frame`, a scene file name the layout cannot use is a usage error, exit 2, before
anything is written: no frame number in the name, a name that does not follow the pattern of the
first file, a frame number too large to use, a frame number written with another width than the
other files, or two files for the same frame.
A `--frames` value that asks for a frame the scene does not hold (no scene file in a per-frame
scene, no `FrameBegin` block in a sequence) is a usage error too, exit 2.

Three rules stop collect earlier (D4): `output-collision`, `sequence-without-framebegin` and
`archive-expansion` (the archives of a scene expand to more than 10 million statements). It exits
3 before it writes a manifest, and `--out` is left as it was. The message on stderr names the rule
id and the files. A sequence with no `FrameBegin` stops the same way with or without `--frames`.

### `orender-dispatch bundle verify [--json] <bundle>`

Checks everything about a bundle in one pass and reports every problem (FR-026, SC-006):

- the manifest's files: missing, changed, unreferenced;
- absolute paths outside the shared roots;
- the RIB rules of [bundle-format.md](bundle-format.md);
- the template, through the job-model validator.

It also reports the procedural and native-code flags, **recomputed** from the RIB scan and the files
(A-2), and notes a difference from the manifest's lists as rule `flags-divergence`. Flags and notes
never change the exit code. Display types are compared against the install it finds, else the
built-in list. Exits 0 or 3.

### `orender-dispatch bundle show [--json] <bundle>`

Prints a summary: job name, frames, layout, pre-steps, parameters with their values, openRender
version, flagged procedurals and native code (recomputed, as `bundle verify` does), file count and
total size. Exits 0, or 3 when the bundle cannot be
read.

### `orender-dispatch template validate [--json] <template.json>`

Validates a template against the supported subset and the job-model rules (FR-008), and prints every
error with its JSON path. Exits 0 or 3. When `openjd` is installed, the tests run `openjd check` on
the same files. That run is not part of this command.

Output, on stdout:

- **Text.** `ok` when the template is valid. Otherwise one line for each error:
  `<JSON path>: <message> (rule <rule id>)`. A problem with the document as a whole has no path and
  the line starts with `template`.
- **`--json`.** One object on one line: `{"valid": <bool>, "errors": [{"path": "...", "rule": "...",
  "message": "..."}]}`. `errors` is `[]` when there are none, never `null`. `<`, `>` and `&` are
  written as they are in every `--json` output of the tool.
- A template that cannot be decoded is one error of rule `decode` (see
  [template-subset.md](template-subset.md)). A file that cannot be read is a message on stderr and
  exit 3, with nothing on stdout, with or without `--json`.

### `orender-dispatch run [options] <bundle>`

Runs the bundle locally (FR-033 to FR-042). It resumes when the run directory holds a state file
that belongs to this bundle (FR-039). The `Frames` parameter is not part of that identity: a re-run with another range resumes the same state, skips the frames that are done and match, queues the new ones and leaves the record of the frames that left the range as it was.

| Option | Default | Meaning |
|---|---|---|
| `--processes <P>` | max(1, floor(cores / T)) | Concurrent `orender` processes (FR-034). |
| `--threads <T>` | 2, or `ThreadsPerTask` from `parameter_values.json` when set | Threads per process; overrides `--param ThreadsPerTask=N`, which overrides the parameter file. `--threads` and `--param ThreadsPerTask=N` are both user-supplied. Only the value of the bundle's `parameter_values.json` (or the built-in 2) is a default: when it would give P × T above the cores, T degrades to min(its default, cores) with no error. |
| `--oversubscribe` | off | Allow a user-supplied P × T above the core count. Without it, a P or T the user gave (`--processes`, `--threads` or `--param ThreadsPerTask=N`) whose product exceeds the cores is a usage error (exit 2); defaults never are (A-3). |
| `--retries <n>` | 2 | Retries after the first attempt (P-2). A failure with the reason `openrender_not_found`, `config` or `launcher_not_found` is never retried (FR-038). |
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
2. Read and verify the bundle (exit 3). Recompute the procedural and native flags from the RIB scan
   and the files. There is no install yet, so display types use the built-in list (A-2).
3. Check procedurals and native code against the allow options (exit 6, SC-010), on the union of the
   manifest's flags and the recomputed ones. `display-type` flags are not decided here: step 2 had
   no install, so they are provisional.
4. Locate `orender` (exit 7). Then decide the `display-type` flags: every `Display` type the RIB
   scan found (and every `display-type` entry of the manifest) is compared with the install's own
   standard list, and a type that list does not hold is native code, refused with exit 6 unless
   `--allow-native-code` is given. No process has started yet (A-2).
5. Probe its version; a mismatch is a warning (FR-028). When the probe itself fails, the run gives
   one warning, `could not read the openRender version: <cause>` (code `openrender_version_unreadable`),
   in the run log and as a progress event like the mismatch warning, and goes on: each task's
   launcher finds out whether `orender` runs.
6. Open or create the run directory and check its identity (exit 6).
7. Start tasks.

**Exit status:** 0 when every task succeeded or was skipped, 4 when any task failed permanently, 5
when cancelled.

**A broken progress stream.** With `--progress json`, the first failed write of an event to stdout
(a closed pipe, `EPIPE`, or any other write error) cancels the run exactly as SIGINT does: the
running tasks get SIGTERM, then the grace period, then SIGKILL; the state is saved; and the run
exits 5. One line names the cause, on stderr and in `run.log`:
`orender-dispatch run: the progress output failed (<error>); the run is cancelled`. A write that
fails after every task has ended has nothing left to cancel: the line is the same without the
clause `; the run is cancelled`, and the exit status is the tasks' own. No event is
written to stdout after the failed one. The process is not ended by SIGPIPE: `run` and `resume`
ask to be notified of it during a JSON run. With `--progress human`
nothing changes: stdout is not written.

### `orender-dispatch resume [options] <bundle>`

The same as `run` without `--restart`, except that a missing state file is an error (exit 6). That
includes `--progress json` and its broken-stream rule: a reader that goes away cancels a resumed
run as it does a `run` ("A broken progress stream" above).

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
