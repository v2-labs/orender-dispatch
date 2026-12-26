# Contract: path-mapping rules

**Covers**: FR-029 to FR-032. Source: OpenJD "How Jobs Are Run", Path Mapping (research R6). The one
open choice was decided by the maintainer (plan.md P-10).

## Input format

The OpenJD `pathmapping-1.0` document, read by `run --path-mapping <file>`:

```json
{
  "version": "pathmapping-1.0",
  "path_mapping_rules": [
    { "source_path_format": "POSIX", "source_path": "/Volumes/render", "destination_path": "/mnt/render" },
    { "source_path_format": "POSIX", "source_path": "/Volumes/render/shows/a", "destination_path": "/srv/a" }
  ]
}
```

The file is refused (exit 2, naming the rule index) when:

- the version is not `pathmapping-1.0`;
- a `source_path` is not absolute;
- a `destination_path` is empty;
- `source_path_format` is anything but `POSIX` or `WINDOWS`. `URI` needs the `EXPR` extension, which
  this tool does not support.

A `WINDOWS` rule is accepted and never matches. The run log notes it once (P-10).

## Matching

`Map(value)` for a POSIX value:

1. **Split into components.** Split the value and every POSIX source at `/`, dropping empty
   components, so repeated and trailing separators do not matter.
2. **Find the candidate rules.** A rule applies when its source's components are a prefix of the
   value's components, compared **component by component** and case-sensitively. `/Volumes/render2`
   does not match `/Volumes/render`.
3. **Pick a rule.** Of the applying rules, pick the one whose source has the most components. Among
   equal ones, pick the last in the list.
4. **Build the result.** The result is the destination path joined with the value's remaining
   components. A value equal to the source maps to the destination exactly as written. A trailing
   separator on the value is kept.
5. **No rule applies.** The value is returned unchanged.

## Where it applies

- **Only to `PATH` job parameters** (`BundleRoot`, `OutputDir`, `GeneratedDir`), when the local
  runner resolves `{{Param.X}}` in an `onRun` argument (FR-029). `{{RawParam.X}}` is never mapped.
- **Before mapping,** a relative `PATH` value (a default or a `parameter_values.json` value) is
  joined with the template's directory, the bundle root as given on the command line. It is then
  cleaned and mapped.
- **Never to `STRING` parameters** (`OpenRenderHome`, `Frames`).
- **Never to RIB contents** at run time (FR-031). An absolute path inside a RIB reaches `orender`
  exactly as written.
- **Never inside the launcher.** The launcher receives already-mapped values, as on a farm.

## Test table (FR-049)

| Rules | Value | Result |
|---|---|---|
| `/Volumes/render` → `/mnt/render` | `/Volumes/render/job/scene` | `/mnt/render/job/scene` |
| same | `/Volumes/render` | `/mnt/render` |
| same | `/Volumes/render/` | `/mnt/render/` |
| same | `/Volumes//render///job` | `/mnt/render/job` |
| same | `/Volumes/render2/job` | unchanged |
| same | `/other/job` | unchanged |
| `/Volumes/render` → `/mnt/render`, `/Volumes/render/shows/a` → `/srv/a` | `/Volumes/render/shows/a/x` | `/srv/a/x` (most components) |
| `/a` → `/x`, `/a` → `/y` | `/a/b` | `/y/b` (last of equals) |
| WINDOWS `C:\render` → `/mnt/render` | `/Volumes/render/x` | unchanged |
| a rule with source `render/x` | n/a | parse error: relative source |
