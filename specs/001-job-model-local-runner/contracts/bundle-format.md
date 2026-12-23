# Contract: job bundle and manifest

**Covers**: FR-020 to FR-028, FR-047, FR-053. It follows the approved decisions plan.md P-3, P-4,
P-5, P-11, P-12, P-18 and P-25.

## Layout

```text
<bundle root>/
├── template.json            # OpenJD jobtemplate-2023-09, JSON (D4); see template-subset.md
├── parameter_values.json    # {"parameterValues": [{"name": ..., "value": ...}]}
├── asset_references.json    # optional; not written by collect in this spec (P-3)
├── manifest.json            # this contract
├── scene/                   # the RIB and the archives it reads
├── textures/                # textures and their sources
├── shaders/                 # shader sources and, optionally, compiled objects
├── output/                  # written by the frames' Display statements; recorded as a directory only
├── generated/               # written by the pre-steps (shaders/, textures/); a directory only (P-5)
└── run/                     # the default run directory of the local runner; a directory only (P-12)
```

- This is an AWS Deadline Cloud job bundle. Deadline reads `template.json`, `parameter_values.json`
  and `asset_references.json`, and ignores every other file, so spec 002 can submit the directory as
  it is (FR-020).
- **Relative paths.** Every path in every file of the bundle is relative to the bundle root
  (FR-025). The only exceptions are paths under a declared shared root, and they are reported unless
  declared.
- **Working directory.** `orender` runs with the bundle root as its working directory, so a RIB
  names files relative to the bundle root (`scene/archives/set.rib`, `textures/wood.tex`), not
  relative to the RIB file itself.
- **Allowed path characters.** A path in the bundle is valid UTF-8. It contains no `..` component,
  no `:` (`orender` and its search paths split at `:`) and no control character. A RIB name given to
  `ReadArchive` is shorter than 256 bytes (research R3).
- **Comparison is byte for byte (A-1).** The tool does not normalise Unicode: the standard library
  has no normalisation table, and Principle I forbids a module that has one. A file system may store
  a name in another normalisation form than the one the producer wrote (macOS file systems decompose
  names; Linux ones keep the bytes). A bundle collected on one host can then verify as `missing` and
  `unreferenced` on the other for a name with accents. That is reported, not repaired: collect the
  bundle on the host that renders it, or keep names to ASCII.

## `parameter_values.json`

Holds a value for each of the template's job parameters that collect knows:

- `Frames`: the canonical range;
- `ThreadsPerTask`;
- `OpenRenderHome`: `auto`.

`BundleRoot`, `OutputDir` and `GeneratedDir` are **not** listed. Their template defaults (`.`,
`output`, `generated`) are relative to the template's directory, which is the bundle root, so a
moved bundle needs no edit (SC-009). The local runner reads this file, then applies `--param`
overrides.

## `manifest.json`

A JSON object. Unknown fields are an error on read. Example (`per-frame` layout, two frames):

```json
{
  "format": "orender-dispatch.manifest",
  "version": "1.0.0",
  "openrender_version": "1.0.0-dev",
  "scene": { "layout": "per-frame", "pattern": "scene/shot.####.rib", "padding": 4 },
  "frames": "1-2",
  "outputs": {
    "1": ["output/shot.0001.tif"],
    "2": ["output/shot.0002.tif"]
  },
  "directories": [
    { "path": "output", "contents": "ignored" },
    { "path": "generated", "contents": "ignored" },
    { "path": "run", "contents": "ignored" }
  ],
  "files": [
    { "path": "parameter_values.json", "size": 141, "sha256": "…" },
    { "path": "scene/set.rib", "size": 20480, "sha256": "…" },
    { "path": "scene/shot.0001.rib", "size": 812, "sha256": "…" },
    { "path": "scene/shot.0002.rib", "size": 812, "sha256": "…" },
    { "path": "shaders/common.slh", "size": 512, "sha256": "…" },
    { "path": "shaders/wood.sl", "size": 3010, "sha256": "…" },
    { "path": "template.json", "size": 2650, "sha256": "…" },
    { "path": "textures/wood.tex", "size": 1048576, "sha256": "…" }
  ],
  "procedurals": [],
  "native": [],
  "shared_roots": [],
  "presteps": {
    "shaders": [ { "source": "wood.sl", "output": "wood.rslo", "format": "rslo", "includes": ["shaders/common.slh"] } ],
    "textures": []
  }
}
```

- `sequence` layout: `"scene": {"layout": "sequence", "file": "scene/shot.rib"}`, with no pattern.
- `procedurals` entry: `{"kind": "RunProgram", "file": "scene/set.rib", "line": 42, "statement":
  "Procedural \"RunProgram\" [\"gen\" \"\"] [...]"}`.
- `files` is sorted by path. `size` is in bytes and `sha256` is lowercase hexadecimal.
- `manifest.json` does not list itself. Everything else outside the ignored directories is listed,
  `template.json` and `parameter_values.json` included.
- **Expected outputs (P-4).** `outputs` maps every frame of `frames` to the concrete output paths,
  relative to the bundle root, after collect has expanded the `Display` name stubs. The launcher
  reads this list.

## Collect (FR-027)

`bundle collect` scans the producer's RIB, and every `ReadArchive` it reaches, with the RIB reader
of research R4.

- **What it copies.** A file a statement names (an archive, a texture, a shader source given with
  `--shader`, a file named by a string parameter) is copied into `scene/`, `textures/` or
  `shaders/`.
- **Shader includes (A-7, FR-054).** For each `--shader`, collect reads the `#include "..."` and
  `#include <...>` lines, recursively, and resolves each as `oshader -I` does: the including file's
  own directory first, then each `--shader-include <dir>` in the order given. It copies every header
  into `shaders/`, keeping the header's path under the directory it was found in (a header found as
  `<dir>/sub/x.slh` becomes `shaders/sub/x.slh`, so `#include "sub/x.slh"` still resolves through the
  launcher's `-I shaders`), and records the copies, sorted, in the entry's `includes`. A header no
  directory resolves, or two headers that land on one bundle path, fail the collection with an error
  that names the shader, the line and the directories searched. The environment's `SHADERS_INCLUDE`
  is not read.
- **Texture options (A-7, FR-054).** Each repeatable `--texture-option <opt>` is appended, in the
  order given, to the `options` of every `presteps.textures` entry of that collect. They are
  `otexmake` arguments (the launcher passes them as separate argv elements, never through a shell).
- **Name collisions.** Two referenced files that would land on the same bundle path (the same base
  name in the same target directory) make collect fail with an error that names both sources.
- **What it rewrites.** It rewrites the reference to the copy's relative path in exactly these
  places:
  - the name of a `ReadArchive`, and the name of a `Procedural "DelayedReadArchive" ["name"] [bound]`
    (D3);
  - each absolute element of an `Option "searchpath"` value, leaving `&`, `@`, `.` and `%VAR%`
    elements as written;
  - a string parameter, of any statement, whose value is an absolute path to an existing file.
- **Relative names (D1).** A relative name that contains a directory (`archives/set.rib`,
  `wood/a.tex`) is rewritten to the bundle path of its copy (`scene/archives/set.rib`,
  `textures/wood/a.tex`). A bare name (no `/`) is copied to the same place and stays as written,
  because the launcher's search path finds it. This holds for the names of `ReadArchive` and
  `DelayedReadArchive` and for the string parameter values collect copies. A relative name that
  escapes with `..` fails the collection. `bundle verify` accepts the rewritten form: it reads
  bundle paths.
- **Lookup order (D2).** A relative name is looked for in this order, and the first file found
  wins:
  1. the directory of the main scene file (the first scene RIB of the collect, where `orender`
     would run);
  2. the directory of the file that holds the reference;
  3. for a bare name only, each absolute element of the scene's own `Option "searchpath"` of the
     matching kind, in the order the scene sets them: `archive` for `ReadArchive` and
     `DelayedReadArchive`, `texture` for string parameters.

  The lookup stops at the first match. A match inside a search path element under a `shared_roots`
  entry ends it with "leave alone": the name stays as written, nothing is copied and the archive
  is not followed, as for an absolute path under a shared root. The element stays as written, so
  the render host reaches it. `bundle verify` reports nothing for such a name.

  The scene's own `Option "searchpath"` means the statements of the scene RIB the reference is
  reached from, not options set inside archives. A file found through step 3 is copied like any
  other. One function per side holds the lookup: collect's (copy and outputs share it) and
  verify's (bundle paths).
- **`DelayedReadArchive` (D3).** It is copied and followed for copying and rewriting, and
  `bundle verify` applies `archive-name-length`, `path-character` and `absolute-path` to its name.
  It is not expanded in place for the `Display` and `FrameBegin` of a frame, because `orender` reads
  it lazily at render time inside the world block. It is not a flagged procedural: only `RunProgram`
  and `DynamicLoad` are.
- **Archive expansion.** `ReadArchive` is executed inline by `orender`, so collect and verify expand
  it in place to learn the `Display` and `FrameBegin` statements of a frame. The expansion fails
  past 10 million expanded statements in one scene (a named constant). The error names the file,
  the line and the limit. Verify reports it as the rule `archive-expansion`. Collect stops with
  exit 3 and the same rule id, before it writes a manifest, like the two rules of the early stop
  below.
- **Early stop (D4).** Collect stops, before it writes a manifest or anything else into `--out`,
  with exit 3 when the scene breaks one of two rules (and when the archive expansion passes its
  limit, above): `output-collision` (two frames name the same
  output file) and `sequence-without-framebegin` (the layout is `sequence` and the RIB has no
  `FrameBegin`, with or without `--frames`). The message names the rule id and the files. It does
  not suggest `--frames`. The `ri.tif` placeholder of a frame with no `Display` is not a collision;
  verify reports `no-display`.
- **What it leaves.** Any other absolute path is left as written, and verification reports it.
- **Compression.** A gzip-compressed RIB is rewritten and written back compressed.
- **The producer's RIB itself** is otherwise copied byte for byte. The tool writes no scene RIB of its own
  (FR-027). The launcher's generated per-attempt `.orenderrc` is the one exception. It lives
  outside the bundle ([launcher.md](launcher.md) step 5).

## Verification rules (FR-022, FR-023, FR-026; `bundle verify`, and at the end of collect)

All rules run in one pass. Every violation is reported. A rule failure makes the exit code 3.

| Rule | Fails when |
|---|---|
| `missing` | A manifest file does not exist. |
| `changed` | A manifest file's size or SHA-256 differs. |
| `unreferenced` | A file outside the ignored directories is not in the manifest (`manifest.json` excepted). |
| `absolute-path` | A RIB statement, the template or `parameter_values.json` holds an absolute path not under a `shared_roots` entry. The report gives file, line, statement and path. |
| `display-outside-output` | A `Display` name, after stub expansion and without its `+`, does not lie under `output/`. |
| `display-stub` (P-4) | A `Display` name uses `#s`, `#n` or `#h`, or uses `#f` in a per-frame RIB without `FrameBegin`. |
| `display-framebuffer` (P-4) | A `Display` has type `framebuffer`. |
| `no-display` (P-4) | A frame has no `Display` (`orender` would write `ri.tif` at the bundle root). |
| `sequence-without-framebegin` | The layout is `sequence` and the RIB has no `FrameBegin`: it cannot be split into per-frame tasks (FR-022). |
| `output-collision` | Two frames name the same output file. |
| `make-statement` (P-11) | A `MakeTexture`, `MakeShadow`, `MakeLatLongEnvironment`, `MakeCubeFaceEnvironment` or `MakeBrickMap` appears. |
| `path-character` | A bundle path is not valid UTF-8, or contains `:`, a `..` component or a control character. |
| `archive-name-length` | A `ReadArchive` name is 256 bytes or longer. |
| `binary-rib` | A RIB uses the binary encoding, which openRender does not read. |
| `template` | `template.json` fails the job-model validator (each error with its JSON path). |
| `frames-mismatch` | A frame of `frames` has no RIB (`per-frame`) or no `FrameBegin` block (`sequence`). |
| `archive-expansion` | The archives of a scene RIB expand to more than 10 million statements (or read each other without end). |

**Notes (do not fail the check, A-2).** A note is reported with the rule id below and never changes
the exit code.

| Rule | Reported when |
|---|---|
| `flags-divergence` | The flags `bundle verify` recomputes from the RIB scan and the files (procedurals and native code) differ from the manifest's `procedurals` or `native` lists: an entry the manifest lacks, or one the files no longer justify. `run` refuses on the union of both lists. |

**Flagged native code (FR-053, P-25).**

- The manifest has a `native` list of `{path, kind: mach-o|elf|library-name|display-type,
  statement?}`.
- It holds:
  - every Mach-O or ELF file in the bundle, found by its magic number;
  - every file named `*.so`, `*.dylib` or `*.dsply`, or `.so` followed by one or more numeric
    version parts (`libfoo.so.1`, `libfoo.so.1.2`), compared without regard to case
    (`library-name`; `libfoo.so.x`, `libfoo.so1` and `libfoo.so.1x` are not matched by name);
  - every `Display` whose type is not a standard type (`display-type`, with the RIB file and line
    and the `Display` statement in `statement`, as `file:line: <statement>`). The standard types
    are defined below (P-28).
- The search paths the launcher generates hold no bundle directory for displays, procedurals or
  shadeop modules (research R1). A bundle's native code is still reachable through a name that
  contains a directory: `orender` opens such a name as written.
- `bundle verify` reports the list, recomputed from the files and the RIB, without failing on it.
  It reports a difference from the manifest's list as the note `flags-divergence` (A-2).
- `run` refuses a bundle whose `native` list (the manifest's, united with the recomputed one) is
  non-empty, before any process starts, unless `--allow-native-code` is given. This mirrors how
  procedurals are refused (FR-047). The manifest is not trusted: a hand-edited manifest with empty
  lists is refused all the same.

**Standard display types (P-28).** The comparison is exact and case-sensitive, as `orender`'s own
`strcmp` is. A type that contains `/` is never standard.

- **With an install found** (collect's lookup, research R2), the standard types are:
  - the built-in names below that need no driver file: `file`, `tiff`, `png`, `shadow`, `zfile`
    and `tsm`;
  - the base name of every `*.dsply` file in the install's display directory.
- **With no install found** (for example, only `--openrender-version` was given), the standard types
  are the built-in list below. Collect still succeeds; any other type is flagged.

The built-in list, from openRender master `693abcb7` (read-only source):

| Type | Where it comes from |
|---|---|
| `file` | The `file` driver, `file.dsply` (`src/display/file/CMakeLists.txt:7,19`). |
| `tiff`, `png`, `shadow`, `zfile` | Aliases that `orender` maps to `file` before loading a driver (`src/ri/render/rendererDisplay.cpp:742-743`). |
| `tsm` | The deep shadow output, built into `orender`, with no driver (`rendererDisplay.cpp:745-748`). |
| `openexr` | The OpenEXR driver, `openexr.dsply`, built when OpenEXR is found (`src/display/openexr/CMakeLists.txt:1-5`). |
| `rgbe` | The RGBE driver, `rgbe.dsply` (`src/display/rgbe/CMakeLists.txt:4-5`). |
| `oiio` | The OpenImageIO driver, `oiio.dsply`, built only with `OPENRENDER_ENABLE_OIIO` (`src/display/oiio/CMakeLists.txt:6-7`). |
| `framebuffer` | The framebuffer driver, `framebuffer.dsply` (`src/display/framebuffer/CMakeLists.txt:6,12,29`). A bundle's `Display` of this type fails `display-framebuffer` regardless. |

- `custom` is not in the list. It names `RiCustomDisplay`'s callbacks, which RIB cannot supply.
- A `Display` naming a type not in the list (say, `it` or a producer's driver) is flagged
  `display-type`. `run` then refuses the bundle unless `--allow-native-code` is given.
- The `bundle verify` subcommand uses the same rule, with the install it finds when it runs, else
  the built-in list.
- The bundle check inside `run` (cli.md, preflight step 2) has no install yet and uses the built-in
  list, so its `display-type` flags are provisional and step 3 does not refuse on them. `run`
  decides display types against the install's own list at step 4, once it has located the install,
  and refuses on any type that list does not hold (exit 6), still before any process starts
  (A-2).

**Flagged procedurals.** `procedurals` entries are not failures of `bundle verify`. They are shown
in its report and in `bundle show`, recomputed from the RIB scan. They are refused at `run` time
unless permitted, on the union of the manifest's entries and the recomputed ones (FR-047, A-2).

**The ignored directories** `output/`, `generated/` and `run/` are never opened by `bundle verify`
(FR-024).
