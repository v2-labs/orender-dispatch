# orender-dispatch

`orender-dispatch` is a command-line tool that runs [openRender](https://github.com/juvenal/openrender) frame sequences on the local machine and submits them to render farms.

## Status

Early development. There is no code yet, and nothing here can be installed or run. The planned features are written as specifications, tracked as issues on the repository's Roadmap project.

## Planned targets

- **Local:** a runner for one machine, with a frame queue, bounded concurrency, retries, resume and machine-readable progress.
- **AWS Deadline Cloud**, through Open Job Description (OpenJD) job bundles.
- **Flamenco 3.**
- **OpenCue.**
- **In-house farm managers**, through adapters that run as separate processes.

Jobs are described once, as OpenJD templates in a self-contained job bundle, and each farm adapter submits that bundle.

## Requirements

- An installed openRender (https://github.com/juvenal/openrender). The tool does not ship or install the renderer.
- macOS on arm64, or Linux on x64 or arm64.

## Development

Development follows [spec-kit](https://github.com/github/spec-kit). Each feature is a spec, tracked on the repository's Roadmap project.

## Licence

Copyright (C) 2026 Juvenal A. Silva Jr. and v2-labs.

`orender-dispatch` is licensed under the GNU Affero General Public License, version 3 or (at your option) any later version (AGPL-3.0-or-later). See [LICENSE](LICENSE).

Adapters for in-house and third-party farm managers are planned to run as separate processes that talk to the tool through a documented JSON protocol over standard input and output, without importing its code.
