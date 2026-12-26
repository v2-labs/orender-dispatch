# Research: Job model (OpenJD), job bundle, path mapping and local runner

**Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Date**: 2026-12-17

This file records what the plan rests on: facts read from openRender's source (read-only, master
`693abcb7`; the spec's own measured `orender` facts date from master `3a332e31`), from the OpenJD
specification and from the AWS Deadline Cloud documentation. Each
section ends in a decision. A decision that the spec or the constitution did not settle names its
P-n. The maintainer decided every P-n on 2026-12-17 (the table at the top of [plan.md](plan.md)).

## R1. How `orender` finds `.orenderrc`, and how the launcher keeps a worker's copy out (P-1, decided: alternative b)

**Facts (openRender source).**

- **Where the file is read.** `RiBegin` (`src/ri/parse/ri.cpp:464-500`) reads `$ORENDERHOME/.orenderrc`
  as plain RIB, and only when `ORENDERHOME` is set. It is the only rc file anywhere in the source
  (`grep -rn orenderrc src`). Unlike Pixie, which also read `$HOME/.pixierc` and `./.pixierc`,
  openRender reads no rc file from `HOME` or the working directory. So pointing `ORENDERHOME` at
  the private directory is enough, and a `.orenderrc` at the bundle root is never read. No option or other variable skips the file, and
  `orender`'s argument parser (`src/orender/orender.cpp:623-760`) has no such flag.
- **What else reads `ORENDERHOME`.** Only the framebuffer display's IPC (`src/display/framebuffer/fbipc.h:102`),
  to find its helper program. That is irrelevant here: a bundle renders to files, and a
  `framebuffer` display fails the bundle check (P-4).
- **The compiled-in default search paths** (`src/ri/state/options.cpp:369-375`).
  - Each is `.:%VAR%:<install dir>`, where `VAR` is one of `RIBS`, `PROCEDURALS`, `TEXTURES`,
    `SHADERS`, `DISPLAYS`, `MODULES`, `GEOMETRIES`.
  - `optionsGetSearchPath` expands `%VAR%` from the environment and splits values at `:`
    (`options.cpp:760-800`).
  - `&` and `@` insert the previous value of the path (`options.cpp:840-855`). A value with neither
    **replaces** the path entirely.
- **What `Option "searchpath"` can set.** It accepts the keys `archive`, `procedural`, `texture`,
  `shader`, `display`, `geometry` and `resource` (shader and texture together)
  (`src/ri/render/rendererContext.cpp:1895-1925`).
  - There is **no `module` key**: the module path keeps its compiled default.
  - That path is copied into `CRenderer::modulePath` (`renderer.cpp:226`) and read by no code at
    master `693abcb7`.
- **The shipped `.orenderrc`** (`src/.orenderrc`).
  - It sets `Option "shaderformat" "default" ["rslo"]`, `Format 640 480 1`, `PixelSamples 2 2`, and
    six search paths `&:.:%ORENDERHOME%/<dir>:%VAR%:/usr/local/<dir>`.
  - The first three equal the compiled defaults (`xres = 640`, `yres = 480`, `pixelXsamples = 2`,
    `OPENRENDER_DEFAULT_FORMAT "rslo"`).
  - So a replacement only has to provide search paths to reproduce the shipped file's effect.
- **Install layouts** (`CMakeLists.txt:630-660`).
  - Self-contained: `ORENDERHOME` is the prefix, holding `bin/`, `shaders/`, `textures/`, `ribs/`,
    `geometry/`, `procedurals/`, `displays/` and `modules/`.
  - FHS: `ORENDERHOME` is `<prefix>/share/openRender` (`shaders`, `ribs`, `textures`, `geometry`).
    `procedurals`, `displays` and `modules` are in `<prefix>/<libdir>/openRender`, where `<libdir>`
    is `lib`, or `lib64` on some distributions. `orender` is in `<prefix>/bin`.

**Decision (maintainer, 2026-12-17: alternative b).**

**The generated `.orenderrc`.**

- For each attempt (render or pre-step), the launcher creates a private directory with
  `os.MkdirTemp("", "orender-dispatch-launch-*")`, which lies under the worker's temporary directory
  (`TMPDIR`).
- It writes `<dir>/.orenderrc` there and starts the child with `ORENDERHOME=<dir>`.
- It removes the directory when the attempt ends, cancellation included, so nothing is written into
  the bundle or shared storage.
- If the launcher itself is killed with SIGKILL, the directory is left behind in the temporary
  directory. It holds a few hundred bytes.

**The file's content: exactly these six lines, in this order** (bundle directories relative to the
bundle root, which is the working directory; install directories absolute; `textures`, `ribs` and
`procedurals` are written even when absent, P-27):

```text
Option "searchpath" "shader"     ["generated/shaders:shaders:<install shaders>"]
Option "searchpath" "texture"    ["generated/textures:textures:<install textures>"]
Option "searchpath" "archive"    ["scene:<install ribs>"]
Option "searchpath" "display"    ["<install displays>"]
Option "searchpath" "procedural" ["<install procedurals>"]
Option "searchpath" "geometry"   ["<install geometry>"]
```

- `.` is deliberately absent.
  - The bundle's own names still resolve, because collect writes them relative to the bundle root
    with a directory (`scene/archives/set.rib`, `textures/wood.tex`). `CRenderer::locateFile` opens
    a name that contains `/` as written, relative to the working directory, without consulting a
    search path (`src/ri/render/rendererFileSearch.cpp:83-90`).
  - A bare name, such as a shader name, resolves through the bundle directories listed.
  - Without `.`, the display, procedural and shadeop paths (shadeop modules are scanned on the
    procedural path, `rendererFiles.cpp:504-513`) reach no bundle directory. Native code a bundle
    carries is still reachable through a name with a directory, which is why FR-053 flags it.
  - The end-to-end test confirms that a shipped `Display` type still loads from the install's
    display directory.
- The lines carry no `&`, `@` or `%VAR%` element. Each one therefore replaces the compiled-in default
  entirely, and no inherited variable can reach those six paths.
- **No line is ever omitted (P-27).** An omitted line would leave its path at the compiled-in
  default, `.:%VAR%:<compiled dir>`, which begins with the bundle root.
- **When the launcher refuses (P-27).** It refuses the task with exit 20, an environment error,
  before any tool starts, when it cannot determine the install directories. That happens in two
  cases:
  - no install home or layout is found (R2);
  - the layout's `shaders`, `displays` or `geometry` directory does not exist. A standard install
    always fills them: the shipped shaders, the `file` driver, and `geometry/*.rib`
    (`CMakeLists.txt:711-720`, `src/display/file/CMakeLists.txt:20`).
- **Directories written even when absent.** `textures`, `ribs` and `procedurals` are written as the
  layout's path whether or not they exist. openRender's install puts nothing in them, and creates
  none of them: no `install()` names `OPENRENDER_TEXTUREDIR`, `OPENRENDER_RIBDIR` or
  `OPENRENDER_PROCEDURALDIR`. Refusing on a missing `procedurals` directory would therefore refuse
  every task on a standard install.
  - `optionsGetSearchPath` stores a directory without checking that it exists
    (`options.cpp:698-866`), so an absent one only makes its lookups fail.
  - The texture and archive lines also hold the bundle directories.
- No other statement is written. The shipped file's other settings equal the compiled defaults.
  A test reads the generated file and fails on any line that is not one of these six
  `Option "searchpath"` statements.
- An install directory containing `:`, `"`, `\` or a control character is refused, because it cannot
  be written as one search-path element of a RIB string (launcher exit 3).

**The inherited variables.**

- The launcher also **removes** `SHADERS`, `TEXTURES`, `RIBS`, `DISPLAYS`, `PROCEDURALS`, `MODULES`
  and `GEOMETRIES` from the child's environment. The generated lines already make these variables
  irrelevant for the six paths. They are removed for two more reasons:
  - A scene's own `Option "searchpath"` may contain `%VAR%`. With the variables gone, it expands to
    nothing instead of to the worker's values.
  - The module path cannot be set through `Option "searchpath"` and keeps `.:%MODULES%:<install
    modules>`. Removing `MODULES` keeps a worker's value out of it, even though nothing reads that
    path today.
- **The pre-steps.** `oshader` reads no `.orenderrc`. It reads `SHADERS_INCLUDE` and `PPINC`
  (`src/oshader/oshader.cpp:311, 514`), so the launcher removes those two as well. `otexmake` reads
  no environment variable. Both still get the generated file and `ORENDERHOME`, so one rule covers
  every tool the launcher starts.
- **FR-014's test is kept.** A test with a worker `.orenderrc` that sets other search paths gives
  the same render as one without it. With the stub `orender`, the stub records the `ORENDERHOME` it
  received and that directory's `.orenderrc`. The test asserts that the file is the generated one,
  that it holds only the six lines with the bundle directories first, and that none of the seven
  variables (nor `SHADERS_INCLUDE` or `PPINC`) is set. The real-`orender` form is part of the end-to-end test.

**Alternative rejected (the previous recommendation, a).** Remove `ORENDERHOME` and set
`SHADERS`/`TEXTURES`/`RIBS`/`DISPLAYS`/... to the bundle's and the install's directories. This
writes no file. But it relies on the compiled-in `.:%VAR%:<install dir>` form, so the compiled-in
install directory (possibly stale for a relocated install) stays on every path. The maintainer chose
the explicit, replacing searchpath file instead.

**Other alternative rejected (c).** Pass an extra first RIB argument with the `Option "searchpath"`
lines. `orender` joins its RIB arguments with `:` (`orender.cpp:748-757`), so the file's path must
not contain `:`. It would also be RIB in the scene stream rather than renderer configuration.

**FR-027.** The generated file is the one exception to "the tool writes no RIB": configuration only,
`Option "searchpath"` lines only, outside the bundle, removed after the attempt. FR-027 was edited
to say so.

**Consequence for SC-003.** The direct `orender -f n` reference render in the end-to-end test runs
with the same generated `.orenderrc` and environment as the launcher's. A customised `.orenderrc` on
the test machine therefore cannot make the two differ.

## R2. Finding `orender` and the install directories (FR-019)

**Facts.** `orender -v` prints `orender - A RenderMan CLI Renderer` on its first line and
`<project> - Open Rendering Tools <version> (Adheres to the RenderMan Standard)` on its second, then
exits 0 (`orender.cpp:113-120`, `:632-636`). The version is `OPENRENDER_VERSION_STRING`
(`src/common/global.h:25-34`, GitHub juvenal/openrender #360). Since openRender's #447 it has three
shapes: a development build prints `1.4.0-dev.0.18`, a nightly is `X.Y.Z-nightly.YYYYMMDD`
(`1.4.0-nightly.20261224`) and a release is plain `X.Y.Z` (`1.0.0`, `1.4.0`). The banner line is
unchanged. This tool treats the version as an opaque word: the `-v` pattern below captures `\S+`,
the manifest takes any version with no space or control character, and the runner compares by
equality, so no shape needs code of its own (T174).

**Decision.**

- **Lookup order.**
  1. The `--openrender-home <dir>` option. The template passes `{{Param.OpenRenderHome}}`, where the
     value `auto` means "not given". A given home with no executable `orender` is an error naming
     it (I-1): the next two are not tried.
  2. The launcher's own `ORENDERHOME`, passed over when it holds no executable `orender`.
  3. `orender` on `PATH`.
- **From the home to the binary.** `orender` is `<home>/bin/orender` in a self-contained layout. In
  FHS, where the home ends in `share/openRender`, it is `<home>/../../bin/orender`.
- **From `PATH` to the home.** `orender` found at `<X>/bin/orender` gives the home `<X>` when
  `<X>/shaders` exists (self-contained), else `<X>/share/openRender` when that exists (FHS).
  Otherwise there is no home. The launcher then refuses the task with exit 20, naming the
  directories it looked for (R1, P-27).
- **Failure.** When none of the three finds an executable, the launcher fails before any render. Its
  message names the places it searched (spec edge case).
- **Version.** Parse it from the `-v` line, anchored on `Open Rendering Tools (\S+) \(`. Compare it
  to the manifest's version as exact strings. A difference is one warning (FR-028).
- **Version probe safety.** Run `orender -v` with stdin from `/dev/null` and a 10 s timeout, because
  an `orender` given no RIB reads stdin (`orender.cpp:763-765`).

## R3. `orender` command line, exit status and output streams

**Facts (`orender.cpp`).**

- `-f <range>` takes `n`, `a:b` or `a:step:b`, and is applied at `FrameBegin` (`ri.cpp:411-426`).
- `-t:N` sets the threads. `-t` alone means statistics, a different option.
- `-P:N` and `-s` are network and multi-process options; the launcher never passes them.
- An unknown option prints `Unknown option` on stderr and continues (`:741-745`).
- Several RIB arguments are joined with `:` and read in order (`:746-757`, `:902-913`). A RIB path
  that contains `:` is therefore split.
- **Exit status:**
  - 1 for malformed arguments.
  - 255 for any reported error, because `main` returns `-1` when `RiLastError` is set (`:919`).
  - 0 otherwise, including when `-f` matches no frame.
- Errors go to stderr and warnings to stdout.
- There is no SIGTERM handler, only `SIGHUP` and `SIGINFO` for statistics (`:882-887`), so SIGTERM
  ends `orender` at once.
- `ReadArchive` copies the name into a `char[256]` (`src/ri/parse/rib.l:161-170`). A name of 256
  bytes or more overflows. The rewritten relative names collect writes are short, but collect
  refuses a name of 256 bytes or more rather than rely on it. **Found during plan, not filed:** this
  looks like an openRender bug for the maintainer to triage.

**Decision.**

- The launcher's argument vector is closed:
  - `orender -t:<T> <scene RIB>` for one RIB per frame;
  - `orender -t:<T> -f <n> <scene RIB>` for one RIB per sequence.
- Nothing else is passed.
- Collect refuses, and `bundle verify` reports, any bundle path that contains `:` or a control
  character.

## R4. RIB the tool must read: gzip, statements and `Display` names (P-4, P-11)

**Facts.**

- The lexer reads RIB through `gzopen`/`gzread` (`rib.l:20`, `:187`), so a RIB may be plain text or
  gzip-compressed.
- The lexer has no binary RIB encoding.
- `Display` names expand `#[width]{f,s,n,h,d,p,P,#}` (`src/ri/render/rendererDisplay.cpp:463-545`):
  - `f`: the frame number of the current `FrameBegin`, zero-padded to `width`;
  - `s` and `n`: the sequence and running sequence numbers of this process;
  - `h`: the host name;
  - `d`: the display type;
  - `p` and `P`: always `0`;
  - `#`: a literal `#`.
- A name beginning with `+` adds a display.
- With no `Display` statement, `orender` writes `ri.tif` in the working directory
  (`src/ri/render/rendererContext.cpp:1128`).
- `RunProgram` and `DynamicLoad` appear as the first string of `Procedural`
  (`src/ri/parse/rib.y:180-181`, `:2890-2901`).
- `MakeTexture`, `MakeShadow`, `MakeLatLongEnvironment`, `MakeCubeFaceEnvironment` and
  `MakeBrickMap` are RIB statements that write files (`rib.l:139-144`).

**Decision.**

- **The Go RIB reader** (`internal/rib`) tokenises ASCII RIB, read through `compress/gzip` when the
  file starts with the gzip magic bytes. It rejects binary RIB with a reason. It understands only
  the statements the tool acts on: `FrameBegin`, `FrameEnd`, `Display`, `ReadArchive`,
  `Option "searchpath"`, `Procedural`, the `Make*` family, and string parameters of any statement.
- **Expected outputs (P-4, approved).**
  - Collect expands each `Display` name for its frame (`#f`, `#Nf`, `#d`, `#p`, `#P`, `##`). It
    strips a leading `+` and stores the concrete paths, relative to the bundle root, per frame in
    the manifest.
  - The launcher reads that list. It never expands a pattern.
  - `#s`, `#n` and `#h` fail the bundle check, because they differ between a per-task run and a
    direct run, and between workers.
  - A `framebuffer` display fails the check.
  - A frame with no `Display` fails the check, because `ri.tif` would land outside `output/`
    (FR-023).
- **One RIB per frame.** The frame number used for `#f` is the file's own `FrameBegin` number. A
  per-frame RIB without `FrameBegin` takes the frame from its file name, which must match the
  manifest's pattern, and its `Display` names must not use `#f`, because the renderer's frame there
  is not the task's.
- **`Make*` statements** in a bundle fail the check (P-11, approved). Texture baking
  belongs in the `otexmake` pre-step, and concurrent frame tasks would race on the same output
  file.

## R5. OpenJD `jobtemplate-2023-09`: the subset the tool emits

**Facts (openjd-specifications wiki, "2023-09 Template Schemas" and "How Jobs Are Run").**

- **Top level.** `specificationVersion` must be `jobtemplate-2023-09`, and `name` and `steps` are
  required. `parameterDefinitions` holds 1 to 50 entries when present. `extensions` must be
  non-empty when present.
- **Parameters.** Types are `STRING`, `INT`, `FLOAT` and `PATH`.
  - `PATH` has `objectType` (`FILE` or `DIRECTORY`, default `DIRECTORY`) and `dataFlow` (`NONE`,
    `IN`, `OUT` or `INOUT`, default `NONE`).
  - A `PATH` default **must be relative**. It is joined with the template's directory and must not
    escape it.
  - String values are at most 1024 code points.
- **Identifiers.** Latin letters, digits and `_`, not starting with a digit, 1 to 64 characters.
  Step names are 1 to 64 characters, with no control characters, and unique.
- **Steps.** `dependencies` is a list of `{dependsOn: <step name>}`. `parameterSpace` holds
  `taskParameterDefinitions` (1 to 16 entries).
- **INT task ranges.** An INT task parameter's `range` is a list (1 to 1024 items) or an
  `IntRangeExpr` format string:
  - comma-separated elements of `n`, `a-b` or `a-b:s`;
  - `s` non-zero, and negative counts down;
  - spaces allowed around elements;
  - elements must not overlap;
  - no limit on the expanded count.
- **Actions.** `script.actions.onRun` holds `command` (a format string), `args`, `timeout` (a
  positive integer in seconds, with no default) and `cancelation`.
  - `cancelation` is `TERMINATE` (SIGKILL) or `NOTIFY_THEN_TERMINATE` (SIGTERM, then SIGKILL after
    `notifyPeriodInSeconds`).
  - `notifyPeriodInSeconds` is a positive integer, at most 600, default 120 for `onRun`.
- **Format strings.** `{{Param.X}}` gives the path-mapped value for `PATH` parameters and
  `{{RawParam.X}}` the unmapped one. `{{Task.Param.X}}` is valid in step actions only. `command`,
  `args` and environment `variables` are resolved on the host. Fields resolved at job creation
  (`name`, `parameterSpace` ranges) cannot use `Task.*` or `Session.*`.
- **Environments.** An environment has `name`, an optional `description`, and at least one of
  `script` (`onEnter`/`onExit`) and `variables`.

**Decision.**

- **Supported subset.** The model covers:
  - the job's `name`, `description`, `parameterDefinitions`, `jobEnvironments` and `steps`;
  - all four parameter types with their constraint fields (no `userInterface`);
  - INT task parameters with a `range` string;
  - `onRun` with `command`, `args`, `timeout` and `cancelation`;
  - step environments, and `hostRequirements` with `amounts` and `attributes`, so that farm
    adapters can add farm-only content (FR-010).
- **Decoding.** A template is decoded strictly: an unknown field is a "not in the supported subset"
  error that names its JSON path.
- **No extensions.** `extensions` is never emitted (FR-006 forbids `TASK_CHUNKING`).
- **Generated template.** See [contracts/template-subset.md](contracts/template-subset.md).
- **The frame range** is a `STRING` job parameter `Frames`. The render step's task parameter is
  `Frame` (`INT`), with `range: "{{Param.Frames}}"`, the form the Deadline samples use.
- **Cancellation.** The template writes `NOTIFY_THEN_TERMINATE` with one grace period,
  30 s (P-2, approved). The local runner reads the grace period from the template, so local and farm
  behave alike.
- **The validator** checks the spec's rules: names and identifiers, unique step names, dependencies
  that exist and form no cycle, every `{{Param.X}}`/`{{Task.Param.X}}` reference defined and in an
  allowed field, the `PATH` default rules, INT ranges that parse, `onRun.command` non-empty, and the
  limits above. Each error names the element by its JSON path.

**Alternative rejected.** A third-party OpenJD library: D1 settles this.

## R6. Path mapping (P-10)

**Facts ("How Jobs Are Run", Path Mapping).**

- The rules file is `{"version": "pathmapping-1.0", "path_mapping_rules": [{"source_path_format":
  "POSIX"|"WINDOWS", "source_path", "destination_path"}]}`. `URI` is allowed only with the `EXPR`
  extension.
- A rule applies when the path equals its source or lies under it, **comparing whole path
  components**.
- The rule whose source has the most components wins. Between rules naming the same location, the
  last in the list wins.
- Empty components, from repeated or trailing separators, are ignored.
- A source path must be absolute.
- Rules apply to `PATH` parameters when they are resolved in format strings.

**Decision.**

- `internal/pathmap` implements POSIX rules with component-wise matching. `/Volumes/render2` does
  **not** match the source `/Volumes/render`; FR-030's "longest prefix" is read as the
  most-components rule.
- Ties go to the last rule, a relative source path is a parse error, and the result keeps the
  destination's form with the remaining components appended.
- Decision (P-10, approved): a `WINDOWS` rule is accepted in a rules file and never matches, since
  Windows is out of scope and every value this tool maps is a POSIX path. The run log records it
  once. A `URI` rule is a parse error.
- Mapping applies only to `PATH` job parameters: `BundleRoot`, `OutputDir` and `GeneratedDir`
  (FR-029). `OpenRenderHome` is a `STRING` (P-13, approved), so it is never mapped.

## R7. AWS Deadline Cloud job bundle files (P-3)

**Facts (Deadline Cloud developer guide).**

- A bundle needs only `template.json` or `template.yaml`. It may also hold `parameter_values.json`
  or `.yaml` and `asset_references.json` or `.yaml`.
- `parameter_values.json` is `{"parameterValues": [{"name": ..., "value": <int|float|string>}]}`.
  It may also name queue-environment parameters and `deadline:*` job settings (`priority`,
  `maxRetriesPerTask`, ...).
- `asset_references.json` is `{"assetReferences": {"inputs": {"filenames": [], "directories": []},
  "outputs": {"directories": []}, "referencedPaths": []}}`. It holds paths on the submitting
  workstation, absolute in every example, and "has no effect if you are not using job
  attachments".

**Decision.**

- `parameter_values.json` is written with the template's job parameters only. The `deadline:*`
  settings belong to spec 002.
- Decision (P-3, approved): `bundle collect` **does not write** `asset_references.json` in this
  spec. Its paths are workstation-absolute, which FR-025 forbids inside a bundle, and only job
  attachments read it.
- `bundle verify` accepts the file when present, skips its absolute paths from the FR-026 report,
  and lists it in the manifest like any other file. Spec 002 writes it at submit time.

## R8. Process supervision, signals and the stub `orender` (P-2, P-9, P-12)

**Facts.** The Go standard library starts a process in its own group with
`syscall.SysProcAttr{Setpgid: true}`. `syscall.Kill(-pgid, sig)` signals the whole group.
`exec.Cmd.Wait` reports a `syscall.WaitStatus` (`Signaled()`, `Signal()`, `ExitStatus()`). Since
Go 1.20, `exec.Cmd.Cancel` and `WaitDelay` exist, but they signal only the direct child, not the
group.

**Decision.**

- **Process groups.** The runner starts each attempt (`orender-dispatch launch ...`) in a new
  process group. On timeout or cancel it sends SIGTERM to the group, waits the grace period, then
  sends SIGKILL to the group. `orender` inherits the launcher's group, so both receive the signals.
- **The launcher's own signals.** The launcher also traps SIGTERM and SIGINT and forwards them to
  `orender`'s pid. This covers a farm agent that signals only the launcher. A duplicate SIGTERM is
  harmless.
- **Exit codes.** The launcher maps each outcome to a documented exit code
  ([contracts/launcher.md](contracts/launcher.md)). The runner adds the outcomes only it knows:
  timeout, cancelled, launcher not found.
- **Back-off (P-2, approved).** Exponential: 2 s before attempt 2, 4 s before attempt 3,
  doubling, capped at 60 s, with no jitter (one machine, deterministic tests). The clock is injected
  so tests do not sleep.
- **Stub `orender` and launcher in tests (P-9, approved).**
  - `TestMain` in the runner's and the launcher's test packages dispatches on
    `filepath.Base(os.Args[0])`.
  - When the test binary is started as `orender`, it acts as the stub. Its behaviour comes from a
    small JSON script file named by an environment variable: exit codes per attempt and frame,
    outputs written, hang, signal, and the recording of argv, environment and working directory.
  - When started as `orender-dispatch`, it runs the real `cli.Main`.
  - A test makes a temp directory holding symlinks named `orender` and `orender-dispatch` that point
    at `os.Args[0]`, and puts it first on `PATH`.
  - No build step, no `go run` and no shell are involved. The stub's per-attempt state is a counter
    file in `t.TempDir()`.

## R9. Progress events and their published schema (P-8)

**Facts.**

- The standard library has no JSON Schema validator.
- The consumer, the Blender add-on, is Python and can use any JSON Schema validator.
- SC-007 requires every event to "validate against the published schema".

**Decision (P-8, approved).**

- **The published schema** is a JSON Schema (2020-12) file,
  `contracts/progress-events.schema.json`. The implementation embeds it with `embed` and prints it
  with `orender-dispatch schema progress-events`. It is documented in prose in
  [contracts/progress-events.md](contracts/progress-events.md).
- **The tests** validate every emitted line with a small, hand-written validator for the keyword
  subset that schema uses: `type` (including type arrays such as `["integer", "null"]`), `required`,
  `properties`, `additionalProperties` (`false` or a schema), `enum`, `const`, `minimum`, `maximum`,
  `pattern` (through `regexp`), `items`, `$ref` to `$defs`, and `oneOf`. The
  validator lives in `internal/schemacheck` and is used only by tests.
- **The validator's own tests** are mutation cases: a missing required field, a wrong type, an
  unknown field, a wrong enum value, and an empty input. Each must fail, so the check cannot pass on
  empty input (Principle II).
- **Versioning.** The schema has its own SemVer: MAJOR for a breaking change, MINOR for an addition.
  Every event carries `"version"`.

**Alternatives.**

- (b) Go types with doc comments as the only published form. The add-on would have nothing
  machine-readable to validate against.
- (c) A third-party JSON Schema module for tests. That is a Principle I exception, with its own row
  in Complexity Tracking.

## R10. openRender Spec 067 progress (FR-042, P-14)

**Facts.** juvenal/openrender #349 (Spec 067) is open. It plans `orender --capabilities [--json]`
and an opt-in JSON event stream, whose option spelling is still marked "clarify" (`--events <dest>`
is only an example). Without 067, `orender --capabilities` is an unknown option (a warning, exit 0),
and with no RIB argument `orender` then reads stdin.

**Decision (P-14, approved; FR-042 edited).**

- The event schema 1.0 reserves a task state `progress` (with `attempt` and `fraction`; the frame
  is in the common `frames` field), so adding forwarding later does not change the schema.
- Spec 001 ships the state-transitions-only behaviour, the only behaviour any installed `orender`
  allows today.
- Detection and forwarding are written once 067's contract is merged. They are tracked in the
  follow-up issue v2-labs/orender-dispatch#7 (not a task of this spec), which this spec does not
  depend on.

**Alternative rejected.** (b) Implement the probe and the forwarding now against the draft spelling. This
risks building against a contract that changes at 067's clarify stage.

## R11. Static binary (P-15)

**Facts.** With `CGO_ENABLED=0` Go produces a fully static ELF binary on Linux (no `PT_INTERP`, no
`DT_NEEDED`). On macOS, Go always links `/usr/lib/libSystem.B.dylib` (and `/usr/lib/libresolv.9.dylib`) dynamically, even with
`CGO_ENABLED=0`, because Apple supports no static system-call interface. FR-046's former wording ("one statically
linked binary ... for macOS arm64") could not hold literally; FR-046 and SC-011 were edited.

**Decision (P-15, approved).**

- "Statically linked" means:
  - **Linux:** no `PT_INTERP` and no `DT_NEEDED` entry;
  - **macOS:** no imported library other than `libSystem.B.dylib` and `libresolv.9.dylib`, both shipped with macOS (Go's `os` package binds `libresolv` with or without cgo).
- Both are built with `CGO_ENABLED=0`.
- A test reads the built binary with `debug/elf` and `debug/macho` (standard library). It builds
  through `go build -buildvcs=false` into `t.TempDir()`, for the host target only. Cross-target
  builds are a quickstart step.
- `go build`'s default `-buildvcs=auto` stamps version-control information into a binary built
  inside a checkout, and does so by running `git` (`go help build`). Every build therefore passes
  `-buildvcs=false` (P-26).

## R12. Command-line parsing (P-7, P-16)

**Facts.** The standard `flag` package accepts `-name` and `--name`, `--name=value` and
`--name value`. It stops at the first operand, so options must precede operands. That matches POSIX
Utility Syntax Guideline 9. It does not support grouped short options (`-abc`).

**Decision (P-16, approved).**

- One `flag.FlagSet` per subcommand, long options only, documented as `--name`, options before
  operands.
- An option after an operand is a usage error with a message that says so.

**Alternative rejected.** A hand-written GNU-style parser that allows options after operands: more code, and
not POSIX.

## R13. Pre-steps (P-6)

**Facts.**

- `oshader` takes `-I <path>`, `-D`, `-o <file>` and `--jit` (emit `.slo`), and exits 0, 1, 2, 3 or
  255 (CLAUDE.md gotcha 51).
- `otexmake` takes `[-shadow|-envlatl|-envcube] [options] <in> <out>` or `-texture3d ...`.

**Decision (P-6, approved).** Each pre-step is one OpenJD step with **one task** that
runs the launcher in a pre-step mode:

- `orender-dispatch launch shaders ...`
- `orender-dispatch launch textures ...`

The launcher reads the manifest's list of shader sources or bake jobs. It runs `oshader` or
`otexmake` once per entry as an argument vector, using the same install lookup as `orender`, and
writes into `generated/shaders` or `generated/textures` (P-5, approved; FR-003 names `GeneratedDir`).

**Alternatives.**

- (b) Template steps that run `oshader`/`otexmake` directly, one task per file: more parallelism,
  but the template would need the tools' absolute paths, and the lookup and `.orenderrc` rules would
  live in two places.
- (c) A separate `orender-dispatch prestep` subcommand: the same behaviour under another name.

## R14. Defaults confirmed by the spec (no decision needed)

- T = 2 threads per process.
- P = max(1, floor(C / T)), where C is `runtime.NumCPU()`, which respects CPU affinity on Linux.
- P × T is capped at C unless `--oversubscribe` is given.
- 2 retries (3 attempts).
- No timeout unless `--timeout` is given.
- One frame per task.
- JSON events on stdout, human-readable text on stderr.
- No listening port.
- `RunProgram` and `DynamicLoad` are refused unless allowed for the run.
