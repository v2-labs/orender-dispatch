# Contract: task launcher (`orender-dispatch launch`)

**Covers**: FR-012 to FR-019, FR-031, and the pre-steps (FR-004, FR-005). It follows the approved
decisions plan.md P-1 (alternative b), P-5, P-6, P-13, P-20 and P-21.

The launcher is the only code that turns a task into an `orender`, `oshader` or `otexmake` run, and
judges the result. The local runner and every farm adapter call it the same way: through the
template's `onRun`, by name, found on the worker's `PATH` (FR-012).

## Invocation

```text
orender-dispatch launch render   --bundle <dir> --output <dir> --generated <dir> --frame <n> --threads <T> --openrender-home <dir|auto>
orender-dispatch launch shaders  --bundle <dir> --generated <dir> --openrender-home <dir|auto>
orender-dispatch launch textures --bundle <dir> --generated <dir> --openrender-home <dir|auto>
```

- The template fills the values from `{{Param.BundleRoot}}`, `{{Param.OutputDir}}`,
  `{{Param.GeneratedDir}}`, `{{Task.Param.Frame}}`, `{{Param.ThreadsPerTask}}` and
  `{{Param.OpenRenderHome}}`. The farm, or the local runner, has already path-mapped the `PATH`
  values.
- `--openrender-home auto` means "not given": use `ORENDERHOME`, then `PATH` (P-13).
- All options are required, so that a template mistake fails loudly instead of falling back to a
  default.

## Steps (mode `render`)

1. **Read the bundle.** Read `<bundle>/manifest.json`. A missing manifest is a configuration error
   (exit 3). The launcher does not re-verify checksums (that is `bundle verify`'s job and too slow
   per task); it reads only what it needs.
2. **Check the output parameters.** `--output` must name the same directory as `<bundle>/output`,
   and `--generated` the same as `<bundle>/generated`: `os.SameFile` after both are created if
   missing. Otherwise exit 3, naming both paths (FR-023).
3. **Check the frame.** `--frame` must be one of the manifest's frames. Otherwise exit 3.
4. **Locate openRender** (research R2): `--openrender-home`, then `ORENDERHOME`, then `orender` on
   `PATH`. If nothing is found, exit 20 with a message naming the three places searched.
5. **Build the plan** (a pure function; the unit-test surface).
   - **Working directory:** the bundle root (FR-013).
   - **argv:**
     - `per-frame` layout: `[<orender>, "-t:<T>", <frame RIB relative path>]`.
     - `sequence` layout: `[<orender>, "-t:<T>", "-f", framerange.ToOrender("<n>"), <scene/file>]`.
     - Never `-P`, `-s` or any other option (FR-015, FR-016).
   - **Generated `.orenderrc` (P-1, alternative b; FR-014, FR-027).** The plan holds the file's
     text; step 7 writes it. Exactly these six lines, in this order. Bundle directories are
     relative to the bundle root. Install directories are absolute, found by the install's layout
     (research R2).

     ```text
     Option "searchpath" "shader"     ["generated/shaders:shaders:<install shaders>"]
     Option "searchpath" "texture"    ["generated/textures:textures:<install textures>"]
     Option "searchpath" "archive"    ["scene:<install ribs>"]
     Option "searchpath" "display"    ["<install displays>"]
     Option "searchpath" "procedural" ["<install procedurals>"]
     Option "searchpath" "geometry"   ["<install geometry>"]
     ```

     - No `&`, `@`, `.` or `%VAR%` element, and no other statement.
     - No line is ever omitted (P-27).
     - The launcher refuses the task with **exit 20** before any tool starts when:
       - no install home or layout is found; or
       - the layout's `shaders`, `displays` or `geometry` directory does not exist.

       Its stderr line names each missing directory.
     - `textures`, `ribs` and `procedurals` are written as the layout's path even when absent,
       because openRender's install creates none of them (research R1).
     - An install directory containing `:`, `"`, `\` or a control character is a configuration
       error (exit 3).
   - **Environment:** the launcher's own environment, with these changes.
     - **Set:** `ORENDERHOME` to the attempt's private directory (step 7), replacing any inherited
       value, so no worker `.orenderrc` is read (FR-014).
     - **Removed:** `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES` and
       `GEOMETRIES`. A scene's own `%VAR%` search-path elements then expand to nothing, and the
       module path, which `Option "searchpath"` cannot set, keeps only `.` and the compiled-in
       directory (research R1).
     - Nothing else is changed. `ORENDERHOME` is otherwise read only by the framebuffer display's
       IPC helper lookup, which a bundle cannot use (`display-framebuffer`, bundle-format).
   - **Expected outputs:** the manifest's `outputs[<frame>]`.
6. **Delete stale outputs** (P-20). Delete every expected output that exists, so that only this
   attempt's files count (spec edge case "stale file").
7. **Run `orender`** as an argument vector, never through a shell (FR-018).
   - **The private directory.** First create a private directory with
     `os.MkdirTemp("", "orender-dispatch-launch-*")`, under the worker's temporary directory, never
     in the bundle or shared storage. Write the plan's `.orenderrc` into it (mode 0600). A failure
     to create the directory or to write the file (a full disk included) is a permanent
     configuration failure: exit 3, class `config`, and the runner does not retry it. A failed
     write by `orender` itself (exit 255) is not this case and is retried.
   - **The log record.** Before starting `orender`, the launcher prints on stderr, one line each:
     its received arguments, the working directory, the argv, the environment changes, and the
     generated file's lines. This is the attempt log's record.
   - **The process.** `orender` inherits the launcher's stdout, stderr and process group, with
     stdin set to `/dev/null`. The launcher forwards SIGTERM and SIGINT it receives to `orender`'s
     pid.
   - **Clean-up.** The directory is removed when `orender` has ended, on every outcome, cancellation
     included. Only a SIGKILL of the launcher itself leaves it behind.
8. **Judge the result** (FR-017), in this order:
   1. Cancelled: the launcher received SIGTERM or SIGINT.
   2. `orender` died by a signal.
   3. Its exit status is 1, 255, or another non-zero value.
   4. An expected output is missing.
   5. An expected output is empty.
   6. Otherwise success.

   It prints one line on stderr, `orender-dispatch launch: <result> <details>`, and exits with the
   code below.

## Modes `shaders` and `textures` (P-6)

Steps 1, 2 and 4 as above, with these differences:

- These modes take no `--output` (see the invocation), so step 2 checks only that `--generated`
  names the same directory as `<bundle>/generated`.
- Step 3 does not apply (there is no frame).
- The expected outputs (A-6) are:
  - `generated/shaders/<ShaderJob.output>` for each `presteps.shaders` entry;
  - `generated/textures/<TextureJob.output>` for each `presteps.textures` entry.

  They are the manifest's own `output` values, with their extension: no `<name>.<ext>` is derived.
  The runner checksums them like frame outputs, so a pre-step whose outputs still match is skipped on
  resume.

- **`shaders`:** for each `presteps.shaders` entry, run
  `[<oshader>, "-I", "shaders", ("--jit"), "-o", "generated/shaders/<ShaderJob.output>", "shaders/<source>"]`.
  The headers the shader includes were copied into `shaders/` by collect (FR-054, `includes`), so
  `-I shaders` reaches them; the launcher passes no other `-I`.
- **`textures`:** for each `presteps.textures` entry, run
  `[<otexmake>, (mode flag), ...options, "textures/<input>", "generated/textures/<TextureJob.output>"]`.
  `options` are the entry's `options`, each one argv element.

The generated `.orenderrc`, the private directory and the environment rules are as for `render`.
`oshader` also reads `SHADERS_INCLUDE` and `PPINC`. The launcher removes both from its environment
too, so a worker's include directories cannot reach a compile. `oshader` scans its `-I` directories
and `.` for shadeop modules. A bundle that carries such a module is flagged as native code and
refused unless `--allow-native-code` is given (FR-053). The entries run one after another, in manifest order. The
first failure stops the mode. Before each entry runs, the launcher deletes that entry's expected
output if it exists (P-20). The outputs must exist and be non-empty, and are judged as for
`render`.

## Exit codes

| Code | Outcome | `orender` facts |
|---|---|---|
| 0 | Success: exit 0 and every expected output exists and is non-empty | |
| 2 | Usage error in the launcher's own options | |
| 3 | Configuration error: manifest unreadable, frame not in the manifest, output parameter mismatch, an install path that cannot be written as a search-path element, the private directory cannot be created or written | |
| 20 | Environment error: openRender not found (option, `ORENDERHOME`, `PATH`), or its install directories cannot be determined (no home or layout, or no `shaders`, `displays` or `geometry` directory; P-27) | |
| 21 | The tool exited 1 | malformed arguments |
| 22 | The tool exited 255 | a reported or severe error, or a missing RIB |
| 23 | The tool exited with another non-zero status | |
| 24 | The tool was killed by a signal (the signal name is in the stderr line) | |
| 25 | Missing output (the first missing file and the frame are in the stderr line) | |
| 26 | Empty output | |
| 27 | Cancelled: the launcher received SIGTERM or SIGINT and stopped the tool | |

Codes 20 to 27 lie outside 1, 2, 126, 127 and 128 + n. A farm therefore never confuses them with a
shell's or a signal's code. Any non-zero code is a failed task for OpenJD.

## What the local runner adds

These outcomes are the runner's, not the launcher's (FR-037):

- **Timeout:** the runner's deadline passed. It sent SIGTERM, then SIGKILL after the grace period,
  to the attempt's process group.
- **Cancelled by the user:** the same signals.
- **Launcher not found:** starting `orender-dispatch` failed with `ENOENT`. The reason is
  `launcher_not_found` ("command not found"). The runner does not search elsewhere (spec edge
  case). Under P-21 the local runner starts its own executable (FR-012), so locally this happens
  only if that file disappears during the run. On a farm worker, where the template's bare name is
  looked up on `PATH`, it is the ordinary outcome of a missing install.

## Invariants tested (FR-049, FR-050)

- The plan's working directory is the bundle root.
- The child's `ORENDERHOME` is the attempt's private directory, which lies outside the bundle and
  is gone after the attempt, on success, failure and cancellation alike.
- An install without a home, or without its `shaders`, `displays` or `geometry` directory, gives
  exit 20, writes no file and starts no process (P-27).
- The generated `.orenderrc` holds exactly the six `Option "searchpath"` lines above, with the bundle
  directories first and no `&`, `@`, `.` or `%VAR%`. The test fails on any other line.
- None of `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES`, `GEOMETRIES`,
  `SHADERS_INCLUDE` or `PPINC` is in the child's environment, even when the worker's environment
  sets them.
- A worker `.orenderrc` under the worker's `ORENDERHOME` is never read. The stub records the
  `ORENDERHOME` it received and that directory's `.orenderrc` (FR-014).
- Both layouts give the documented argv.
- `-P`, `-s` and unknown options never appear.
- Each outcome row maps to its exit code.
- A stale output present before the attempt does not make a failed attempt succeed.
- No `/bin/sh` is ever started. The tests record every argv the stub sees.
