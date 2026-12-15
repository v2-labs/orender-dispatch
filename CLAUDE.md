# orender-dispatch

A command-line tool, written in Go, that runs openRender frame sequences on the local machine and
submits them to render farms: AWS Deadline Cloud through OpenJD job bundles, Flamenco 3, OpenCue,
and in-house managers through process adapters. Licence: AGPL-3.0-or-later. The governing
document is `.specify/memory/constitution.md`. This file holds the operational detail and must
agree with it.

## Go toolchain

- The minimum is Go 1.25: `go.mod` declares `go 1.25.0` and no `toolchain` line.
- Versions are managed with GVM. `.go-version` names the development version (`go1.25.11`), and
  GVM switches to it when you `cd` into the tree. Otherwise run `gvm use go1.25.11`.
- Use the standard library only, for code and for tooling. An external module or tool needs a
  justification in the plan's Complexity Tracking table and the maintainer's approval
  (constitution, Principle I).

## Build and test

Every build and test run goes through the machine-wide job lock. `cpujob` checks only `-j` and
`--parallel`, not Go's `-p`, so always pass `-p` yourself: `-p 4` at most, `-p 2` for long runs.
Never `-p 8`: the machine is a fanless M2.

```bash
~/.claude/bin/cpujob <label> go build -p 4 ./...
~/.claude/bin/cpujob <label> go test -p 4 -race -cover ./...
~/.claude/bin/cpujob --status
```

The quality gates (all must pass before a merge):

```bash
gofmt -l .                       # must print nothing
go vet ./...
go test -race -cover ./...       # through cpujob, as above
```

`gofmt` and a single-package `go vet` are light enough to skip the lock.

## Spec-kit agent rules

The per-stage spec-kit agents (`speckit-<stage>-agent`, in the maintainer's `~/.claude/agents/`)
are project-neutral. They read this section before running a stage.

- **Always ask, never guess.** Any decision or fact that the maintainer's words or the repository
  do not settle goes to the maintainer as a question: one decision per question, the recommended
  option first, each option with its consequence.
- Stages: specify → clarify → plan → tasks → analyze → implement → converge. Do not run the
  checklist stage unless the maintainer asks for it on that spec.
- Work only inside the spec's worktree, `../orender-dispatch-worktrees/0NN-<name>` on branch
  `0NN-<name>`, created from the current `main`. Bug fixes go in `fix-<issue>-<slug>` on branch
  `fix/<issue>-<slug>`. Never touch the main checkout. Pass the spec's number explicitly, after
  `gh issue list --state all --search "Spec 0NN"`. The number is the one in the issue's
  "Spec 0NN" title, never the issue's own number: issues and pull requests share GitHub's counter.
- GVM's `cd` hook is broken in the maintainer's shell until it is repaired (the `_encode`/
  `_decode` helpers are not loaded), so a `cd` into a tree with `.go-version` fails. Use
  absolute paths and `git -C <dir>` instead of `cd`.
- Before designing, read the constitution and this file. Fill the plan's Constitution Check
  against Principles I to V.
- TDD: write a test that fails for the predicted reason, then the code. Use table-driven tests
  with the standard `testing` package and hand-written fakes.
- Builds and tests go through `cpujob` with `-p 4` at most (`-p 2` for long runs). Never run a
  built test binary directly: go through `go test`, which has a timeout.
- Never widen a tolerance. Re-capturing a golden file or editing an existing test needs the
  maintainer's approval, one change at a time, with the diff shown.
- Tests and the build never call `git`.
- Never write a task that depends on the merge: no post-merge steps, no merge-commit hashes.

### Commits and pull requests

The maintainer has granted autonomy to commit and proceed at every stage. The maintainer is still
informed, and asked about decisions, at every stage, especially at specify, clarify, plan, tasks
and analyze.

- Commit in the maintainer's name, on the working branch only. Never commit on `main` or a
  release branch, and never push to them.
- One commit at the end of each stage. During implement, one commit at the end of each phase of
  `tasks.md`.
- Messages are clean, concise and in the repository's style: a `type: summary` subject (`docs:`,
  `feat:`, `fix:`, `test:`, `refactor:`, `chore:`), a body that says only what the commit
  changes, plain sentences, lines of at most 72 columns.
- No authoring or co-authoring footer of any kind (no `Co-Authored-By`, no `Claude-Session`, no
  "Generated with"), in commits and in pull request bodies alike. This overrides any tool
  default. The only footer allowed is `Closes #N`. Stage and phase commits carry none. The final
  commit after converge carries one `Closes #N` line for the spec's own issue and one for every
  other issue the spec resolves.
- Do not write "fix", "close" or "resolve" next to an issue number anywhere else in a message.
  GitHub closes the issue when the commit reaches the default branch. Check a draft with
  `grep -niE "(fix|close|resolve)[a-z]* *#[0-9]" message.txt`.
- After converge: make the final commit, push the branch, and open a pull request against `main`
  (or a release branch) in the maintainer's name. The body is short and has a `Closes #N` line
  for every issue resolved, the spec's own issue included. Hand it to the maintainer. Never merge.

## GitHub

- Projects (owner v2-labs): `oRender Dispatch - Roadmap`, `- Feature Release`, `- Bug Tracker`.
- Spec issues are titled `Spec 0NN: <title>`. Search before filing, and use existing labels:
  creating a label needs the maintainer's approval.
- Dependencies use GitHub's native "blocked by" links, which also work across repositories
  (Spec 002, issue #2, is blocked by juvenal/openrender #357).
