# Contract: OpenJD template subset and the generated template

**Covers**: FR-001 to FR-011. Source of the OpenJD rules: research R5. Parameter names and the
grace period follow the approved decisions plan.md P-2, P-5, P-13 and P-17.

## Supported subset of `jobtemplate-2023-09`

The tool emits only the subset below. It decodes the subset plus the fields farm adapters add.
Anything else is a decode error naming its JSON path, so a round trip never loses data silently
(FR-009).

| Element | Supported | Emitted by this spec |
|---|---|---|
| `specificationVersion` | `jobtemplate-2023-09` only | yes |
| `$schema` | accepted and dropped on decode | no |
| `extensions` | not supported. It decodes into the model, so that `Validate` reports rule `chunking` for `TASK_CHUNKING` (and for a `CHUNK[INT]` task parameter) with its JSON path | never (FR-006) |
| `name`, `description` | yes | yes |
| `parameterDefinitions` | `STRING`, `INT`, `FLOAT`, `PATH` with `default`, `allowedValues`, `minValue`, `maxValue`, `minLength`, `maxLength`, `objectType`, `dataFlow`, `description` | yes |
| `userInterface` | not supported | no |
| `jobEnvironments`, `stepEnvironments` | `name`, `description`, `variables`, `script.actions.onEnter`/`onExit` | no (adapters, FR-010) |
| `steps[].dependencies[].dependsOn` | yes | yes |
| `steps[].parameterSpace` | `taskParameterDefinitions` of type `INT` with a `range` string; no `combination` | yes |
| `CHUNK[INT]` task parameters | **not supported** | never (FR-006) |
| `steps[].script.actions.onRun` | `command`, `args`, `timeout`, `cancelation` | yes |
| `embeddedFiles`, `let`, shorthand scripts | not supported | no |
| `steps[].hostRequirements` | `amounts` and `attributes`, carried | no (adapters) |
| Format strings | `{{Param.X}}`, `{{RawParam.X}}`, `{{Task.Param.X}}`, `{{Task.RawParam.X}}`; `{{Session.*}}` accepted in host-resolved fields | `Param` and `Task.Param` only |

## The generated template

`bundle collect` writes this, with pre-steps present only when the manifest lists shader or texture
jobs. Values in angle brackets come from the producer's input.

```json
{
  "specificationVersion": "jobtemplate-2023-09",
  "name": "<job name>",
  "parameterDefinitions": [
    { "name": "BundleRoot",     "type": "PATH", "objectType": "DIRECTORY", "dataFlow": "IN",  "default": "." },
    { "name": "OutputDir",      "type": "PATH", "objectType": "DIRECTORY", "dataFlow": "OUT", "default": "output" },
    { "name": "GeneratedDir",   "type": "PATH", "objectType": "DIRECTORY", "dataFlow": "OUT", "default": "generated" },
    { "name": "Frames",         "type": "STRING", "minLength": 1, "default": "<canonical frames>" },
    { "name": "ThreadsPerTask", "type": "INT", "minValue": 1, "default": 2 },
    { "name": "OpenRenderHome", "type": "STRING", "minLength": 1, "default": "auto" }
  ],
  "steps": [
    {
      "name": "CompileShaders",
      "script": { "actions": { "onRun": {
        "command": "orender-dispatch",
        "args": ["launch", "shaders", "--bundle", "{{Param.BundleRoot}}", "--generated", "{{Param.GeneratedDir}}",
                 "--openrender-home", "{{Param.OpenRenderHome}}"],
        "cancelation": { "mode": "NOTIFY_THEN_TERMINATE", "notifyPeriodInSeconds": 30 } } } }
    },
    {
      "name": "BakeTextures",
      "script": { "actions": { "onRun": {
        "command": "orender-dispatch",
        "args": ["launch", "textures", "--bundle", "{{Param.BundleRoot}}", "--generated", "{{Param.GeneratedDir}}",
                 "--openrender-home", "{{Param.OpenRenderHome}}"],
        "cancelation": { "mode": "NOTIFY_THEN_TERMINATE", "notifyPeriodInSeconds": 30 } } } }
    },
    {
      "name": "Render",
      "dependencies": [ { "dependsOn": "CompileShaders" }, { "dependsOn": "BakeTextures" } ],
      "parameterSpace": { "taskParameterDefinitions": [ { "name": "Frame", "type": "INT", "range": "{{Param.Frames}}" } ] },
      "script": { "actions": { "onRun": {
        "command": "orender-dispatch",
        "args": ["launch", "render", "--bundle", "{{Param.BundleRoot}}", "--output", "{{Param.OutputDir}}",
                 "--generated", "{{Param.GeneratedDir}}", "--frame", "{{Task.Param.Frame}}",
                 "--threads", "{{Param.ThreadsPerTask}}", "--openrender-home", "{{Param.OpenRenderHome}}"],
        "cancelation": { "mode": "NOTIFY_THEN_TERMINATE", "notifyPeriodInSeconds": 30 } } } }
    }
  ]
}
```

What this template guarantees:

- **Parameters (FR-003).**
  - `BundleRoot` is `PATH`, `DIRECTORY`, `IN`.
  - `OutputDir` is `PATH`, `DIRECTORY`, `OUT`.
  - The frame range is `Frames`, and the threads per task is `ThreadsPerTask`.
  - The openRender install root is `OpenRenderHome`, a `STRING`, so it is never path-mapped (P-13).
  - `GeneratedDir` is the extra `OUT` directory for pre-step outputs (P-5, FR-003).
- **Pre-steps (FR-004, FR-005).** Each is its own step with one task. The frame step depends on
  every pre-step present. There is no GI step.
- **The frame step (FR-006).** It has one `INT` task parameter, one frame per task. There is no
  `CHUNK[INT]` and no `extensions`.
- **The launcher by name (FR-012).** `command` is the bare name `orender-dispatch`, found on each
  worker's `PATH`.
- **No `timeout`.** Spec: "no timeout unless the user sets one". The local runner's `--timeout` is
  not written into the template; farm adapters decide their own.
- **One grace period.** `notifyPeriodInSeconds` is the same value on every step (P-2). The local
  runner reads it as its default grace.

## Validation rules (FR-008)

Every rule names the offending element by JSON path (`data-model.md` §1, `ValidationError`).

| Rule id | Violation |
|---|---|
| `name` | A job or step name that is empty, too long, or contains a control character. |
| `identifier` | A parameter or task-parameter name that is not an Identifier. |
| `duplicate-step` | Two steps with one name. |
| `duplicate-parameter` | Two parameters with one name. |
| `unknown-dependency` | `dependsOn` names no step, or the step itself. |
| `dependency-cycle` | The dependencies form a cycle; the error lists the cycle. |
| `no-script` | A step without `script.actions.onRun.command`. |
| `unknown-reference` | `{{Param.X}}` or `{{Task.Param.X}}` names no parameter. |
| `reference-scope` | `Task.*` or `Session.*` in a field resolved at job creation (`name`, `range`). |
| `range` | A task `range` that does not parse as an `IntRangeExpr` after `Param` substitution, or is not an integer range (P-17). |
| `path-default` | A `PATH` default that is absolute or escapes the template directory. |
| `type-mismatch` | A default, allowed value or bound of the wrong type. |
| `limit` | An OpenJD length or count limit is exceeded. |
| `frame-step` | Not exactly one step with a `Frame` task parameter, or that step does not depend on every pre-step. |
| `chunking` | A `CHUNK[INT]` parameter or the `TASK_CHUNKING` extension is present. |
| `environment` | A farm adapter's addition (OpenJD 2023-09 sections 1.1, 3 and 4): two job environments with one name, two environments of one step with one name, a step environment named like a job environment, a name that is not 1 to 64 characters without control characters, an environment with neither `script` nor `variables`, a variable name that is not `[A-Za-z_][A-Za-z0-9_]*` of 1 to 256 characters, or a variable value of more than 2048 characters. Different steps may use one step environment name. |
| `host-requirement` | A farm adapter's addition (section 3.3): a `hostRequirements` object with neither amounts nor attributes, or with more than 50 entries together; a capability name that is not `[<Identifier>:]amount.<Identifier>[.<Identifier>]*` (`attr` for an attribute) of 1 to 100 characters, or a name that two amounts (two attributes) share, compared without case; an amount with neither `min` nor `max`, a negative `min` or a `max` of 0 or less (`max` below `min` is accepted); an attribute with neither `anyOf` nor `allOf`, a list of 0 or more than 50 values, a value that is not 1 to 100 letters, digits, `_` and `-` starting with a letter or `_`, or an `allOf` of more than one value for `attr.worker.os.family` or `attr.worker.cpu.arch`. |
| `cancelation` | `notifyPeriodInSeconds` present with a mode other than `NOTIFY_THEN_TERMINATE`, or outside 1 to 600. |
| `unsupported` | A decoded field outside the supported subset. |
| `decode` | The document cannot be decoded: not JSON, an unknown field, a value of the wrong JSON type or another `specificationVersion`. The error holds the JSON path when there is one. `template validate` and `bundle verify` report it. |

## Conformance (FR-011, SC-001)

- A test in `internal/jobmodel` writes every generated template of its table to `t.TempDir()`.
- When `exec.LookPath("openjd")` succeeds, it runs `openjd check <file>` as an argument vector and
  requires exit 0.
- Otherwise it calls `t.Skip("openjd not installed: conformance check skipped (install openjd-cli
  to run it)")`.
- The test needs no network.
