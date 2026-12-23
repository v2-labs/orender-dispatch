# Contract: progress events (JSON Lines), schema 1.0.0

**Covers**: FR-041, FR-042, SC-007. The machine-readable form is
[progress-events.schema.json](progress-events.schema.json) (JSON Schema 2020-12). How it is
published and checked follows plan.md P-8. The reserved `progress` state is P-14 (FR-042): no
`progress` event is emitted in this spec.

## Transport

- **Opt-in.** The events are written with `run --progress json` (and `resume`).
- **One stream.** Each event is one line on **stdout**: a compact JSON object, UTF-8, ended by
  `\n`. Nothing else is written to stdout.
- **Human-readable text** (the run log's lines, warnings, the final summary) goes to **stderr** in
  both modes.
- **Attempt output.** `orender`'s own stdout and stderr go to the attempt's log files, never to
  either stream (P-19).
- **Order.** Events are written by one writer, in `seq` order. A line is never interleaved.
- **A reader that goes away.** The first failed write to stdout (for example `EPIPE`, when the
  reader closed its end) cancels the run as SIGINT does and the run exits 5; nothing more is
  written to stdout, so a stream never has a hole in it, and it simply ends, with no `run` event
  to close it. One line on stderr and in `run.log` names the cause (cli.md, `run`).

## Common fields (every event)

| Field | Type | Meaning |
|---|---|---|
| `schema` | `"orender-dispatch.progress"` | Identifies the stream. |
| `version` | `"1.0.0"` | The schema version (SemVer: MAJOR breaks, MINOR adds optional fields or values). |
| `seq` | integer ≥ 1 | Increases by 1 per event within a run invocation. |
| `time` | string | RFC 3339 UTC with milliseconds, for example `2026-12-17T10:00:00.123Z`. |
| `run_id` | string | The run's identifier, as in the state file. |
| `kind` | `run` \| `step` \| `task` \| `warning` | Selects the remaining fields. |

The published schema is strict: `additionalProperties: false` and closed enums. It is the schema of
exactly one version. A consumer that only parses must ignore fields and enum values it does not know
when `version` has the same MAJOR. A consumer that validates must validate against the schema of
the event's own `version`, as printed by `orender-dispatch schema progress-events` of the same tool.

## `kind: run`

| Field | Type | Present |
|---|---|---|
| `state` | `started` \| `succeeded` \| `failed` \| `cancelled` | always |
| `bundle` | string (the bundle root as given) | `started` |
| `resumed` | boolean | `started` |
| `processes`, `threads` | integer | `started` |
| `tasks_total` | integer | `started` |
| `counts` | object `{succeeded, failed, cancelled, skipped}` of integers | terminal states |
| `duration_ms` | integer | terminal states |
| `exit_code` | integer (the tool's exit code) | terminal states |

## `kind: step`

| Field | Type | Present |
|---|---|---|
| `step` | string | always |
| `state` | `queued` \| `started` \| `succeeded` \| `failed` \| `cancelled` | always |
| `tasks_total` | integer | `queued` |
| `reason` | string | `failed`, `cancelled` (always: `unknown` when the runner gave none) |

## `kind: task`

| Field | Type | Present |
|---|---|---|
| `step` | string | always |
| `task_id` | string (`Render/frame=12`, `CompileShaders`) | always |
| `frames` | array of integers (empty for a pre-step) | always |
| `state` | `queued` \| `started` \| `retried` \| `succeeded` \| `failed` \| `cancelled` \| `skipped` \| `progress` | always |
| `attempt` | integer ≥ 1 | `started`, `retried`, `succeeded`, `failed`, `cancelled` (once started), `progress` |
| `max_attempts` | integer ≥ 1 | `started` (the number of the last attempt this run may make: after a resume that follows attempts 1 to 3 with 2 retries, `attempt` 4 has `max_attempts` 6) |
| `result` | object, below | `retried`, `succeeded`, `failed`, `cancelled` (once started) |
| `backoff_ms` | integer | `retried` |
| `fraction` | number 0 to 1 | `progress` only (reserved, P-14) |
| `logs` | object `{stdout, stderr}`, paths relative to the run directory | `started` |
| `reason` | string | `cancelled` (`dependency-failed`, `run-cancelled`, `user-cancelled`), `skipped` (`outputs-match`) |

**Required fields per state.** "Present" in the tables above means required. The schema gives every
kind and state a branch of its own, with its own `required` list and `additionalProperties: false`.
A `failed` task event without `result`, or a `started` one without `logs`, therefore fails
validation, as does any field that its state does not carry. A `cancelled` task carries `attempt`
and `result` only when it had started.

`result`:

| Field | Type | Meaning |
|---|---|---|
| `reason` (see "Reasons" below) | `ok` \| `exit_1` \| `exit_255` \| `exit_nonzero` \| `signal` \| `timeout` \| `missing_output` \| `empty_output` \| `openrender_not_found` \| `launcher_not_found` \| `config` \| `cancelled` \| `start_error` | Why the attempt ended. |
| `exit_code` | integer or null | `orender`'s exit status (from the launcher's code; null when it did not exit normally). |
| `signal` | string or null | `SIGSEGV`, ... when `orender` died by a signal. |
| `launcher_exit_code` | integer or null | The launcher's own exit code. |
| `files` | array of strings | The missing or empty outputs for `missing_output` and `empty_output`. |
| `started` | string (RFC 3339) | The attempt's start. |
| `ended` | string (RFC 3339) | The attempt's end. |
| `duration_ms` | integer | The attempt's duration. |

**Reasons.** The runner maps the launcher's exit code (launcher.md) to a result reason, and the
judgement order is: the runner's own deadline gives `timeout`, then the run's cancellation gives
`cancelled`, and only then the launcher's code.

| Launcher exit code | `reason` | `exit_code`, `signal` |
|---|---|---|
| 0 | `ok` | `exit_code` 0 |
| 2, 3 | `config` | both null |
| 20 | `openrender_not_found` | both null |
| 21 | `exit_1` | `exit_code` 1 |
| 22 | `exit_255` | `exit_code` 255 |
| 23 | `exit_nonzero` | both null |
| 24 | `signal` | both null (the launcher does not say which signal) |
| 25 | `missing_output` | `exit_code` 0; `files` names them |
| 26 | `empty_output` | `exit_code` 0; `files` names them |
| 27 | `cancelled` | both null |
| any other code | `start_error` | both null |
| the launcher itself dies by a signal | `signal` | `signal` names it; `exit_code` and `launcher_exit_code` null |

`timeout` (the runner's own deadline), `launcher_not_found` (the runner cannot start the launcher
because its program is missing) and `start_error` (it cannot start it for another reason, or the
launcher exits with a code not listed) are the reasons only the runner gives. A launcher exit 27 or
death by a signal that the runner did not cause (no timeout, no cancellation of the run or of the
task) is a `failed` task with the reason `cancelled` (27) or `signal`, not a `cancelled` one, and
the run exits 4.

**Reasons of a `cancelled` task** (the `reason` field of the task event): `user-cancelled` for a
task that was running when the run was cancelled (a signal to `orender-dispatch`), `run-cancelled`
for a task that was still queued, `dependency-failed` for a task whose step depends on a step that
failed.

## `kind: warning`

| Field | Type | Meaning |
|---|---|---|
| `code` | `openrender_version_mismatch` \| `openrender_version_unreadable` \| `windows_path_rule_ignored` \| `oversubscribed` | Machine identifier (MINOR versions may add codes). |
| `message` | string | Human-readable text, the same as on stderr. |
| `details` | object of strings | For example `{"installed": "1.1.0", "manifest": "1.0.0"}`. `openrender_version_unreadable` carries `{"cause": "<why `orender -v` failed>"}` and the message `could not read the openRender version: <cause>`; it is given once per run, when the probe of step 5 fails (cli.md `run`). |

## Sequence of a run with one retry (example)

```json
{"schema":"orender-dispatch.progress","version":"1.0.0","seq":1,"time":"2026-12-17T10:00:00.000Z","run_id":"9f…","kind":"run","state":"started","bundle":"/tmp/b","resumed":false,"processes":2,"threads":2,"tasks_total":2}
{"schema":"orender-dispatch.progress","version":"1.0.0","seq":2,"time":"2026-12-17T10:00:00.001Z","run_id":"9f…","kind":"warning","code":"openrender_version_mismatch","message":"installed openRender 1.1.0 differs from the bundle's 1.0.0","details":{"installed":"1.1.0","manifest":"1.0.0"}}
{"schema":"orender-dispatch.progress","version":"1.0.0","seq":3,"time":"2026-12-17T10:00:00.002Z","run_id":"9f…","kind":"step","step":"Render","state":"queued","tasks_total":2}
{"schema":"orender-dispatch.progress","version":"1.0.0","seq":4,"time":"2026-12-17T10:00:00.003Z","run_id":"9f…","kind":"task","step":"Render","task_id":"Render/frame=1","frames":[1],"state":"queued"}
{"schema":"orender-dispatch.progress","version":"1.0.0","seq":6,"time":"2026-12-17T10:00:00.010Z","run_id":"9f…","kind":"task","step":"Render","task_id":"Render/frame=1","frames":[1],"state":"started","attempt":1,"max_attempts":3,"logs":{"stdout":"logs/Render/frame=1/attempt-1.stdout.log","stderr":"logs/Render/frame=1/attempt-1.stderr.log"}}
{"schema":"orender-dispatch.progress","version":"1.0.0","seq":8,"time":"2026-12-17T10:00:03.000Z","run_id":"9f…","kind":"task","step":"Render","task_id":"Render/frame=1","frames":[1],"state":"retried","attempt":1,"backoff_ms":2000,"result":{"reason":"exit_255","exit_code":255,"signal":null,"launcher_exit_code":22,"files":[],"started":"2026-12-17T10:00:00.010Z","ended":"2026-12-17T10:00:03.000Z","duration_ms":2990}}
```

(Lines for frame 2 and the `succeeded` events are omitted.)

## Versioning and publication (P-8)

- The schema file is versioned with `version` and carries `$id`
  `https://github.com/v2-labs/orender-dispatch/schemas/progress-events/1.0.0`, an identifier, never
  fetched.
- `orender-dispatch schema progress-events` prints the embedded copy.
- **The embedded copy is canonical.** `//go:embed` cannot reach `specs/`, so the binary carries
  `internal/progress/schema/progress-events.schema.json`, and that file is the schema the tool
  publishes. [progress-events.schema.json](progress-events.schema.json) in this directory is the
  design-time copy. Within this spec a test requires the two to be byte for byte equal, so they cannot
  drift while the spec is implemented. The equality is a guard for this spec only: a later spec that
  changes the schema changes the embedded copy and, with the maintainer's approval of the test
  change, this contract copy and the guard.
- A change that removes or renames a field or value, or changes a type, is MAJOR. A new optional
  field, a new `warning.code` or a new enum value a consumer may ignore is MINOR.
- The `progress` task state is reserved in 1.0.0. Until openRender Spec 067 lands no event carries
  it (FR-042).
