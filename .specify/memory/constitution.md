# orender-dispatch Constitution

## Core Principles

### I. Standard Library Only

- All functionality and all tooling MUST use only the Go standard library and the Go toolchain.
- An external module or tool is an exception. Before it enters `go.mod` or a documented workflow,
  the plan MUST justify it in its Complexity Tracking table: what it provides, why the standard
  library cannot reasonably provide it, its licence (it MUST be compatible with AGPL-3.0-or-later),
  and who maintains it. The maintainer MUST approve it.
- An approved exception is recorded, with its justification, in the pull request that adds it.

Rationale: a tool that submits work to render farms should be small, auditable and cheap to
build everywhere. Every dependency is a supply-chain and licence liability, so each one has to
earn its place.

### II. Test-First (TDD) (NON-NEGOTIABLE)

- Every change in behaviour starts with a test that fails for the predicted reason (red). Then
  comes the smallest code that passes it (green), and then a refactor with the tests still green.
- Tests use the standard `testing` package. Table-driven tests are the default form. Fakes are
  hand-written types that satisfy the consumer's interface; no mocking framework is used.
- A bug fix MUST first add a test that reproduces the bug.
- A test MUST read the thing it checks. A check that could pass on empty input is a defect.
- A test tolerance, a golden file or an existing test MUST NOT be widened, re-captured or edited
  without the maintainer's approval, given one change at a time with the diff shown.
- Tests and the build MUST NOT call `git`.

Rationale: tests written first define the behaviour before the code exists, which keeps the
design testable and the suite honest.

### III. SOLID Design

The principles apply in their Go form:

- **Single responsibility:** a package has one purpose, stated in its package comment. A type
  or function changes for one reason.
- **Open/closed:** new behaviour, such as a new farm adapter, is added by implementing an
  interface, not by editing a switch on kinds in the core.
- **Liskov substitution:** every implementation of an interface honours the documented contract
  of each method (errors, blocking and concurrency included). Each contract has a shared test suite
  that every implementation runs.
- **Interface segregation:** interfaces are small and are declared in the package that consumes
  them, not the package that implements them.
- **Dependency inversion:** high-level packages depend on interfaces. Concrete dependencies
  (clock, filesystem, process runner, network) are passed in through constructors. There is no
  mutable package-level state and no `init()` side effect beyond registering constants.

Rationale: farm targets, protocols and runners will multiply. Code that depends on small
interfaces can grow by addition, and every part can be tested with fakes.

### IV. Clean Code

- Names say what a thing is or does, with no abbreviations except Go's idiomatic ones (`ctx`,
  `err`, `i`). Exported identifiers have doc comments.
- Functions are short and do one thing. Nesting is kept shallow with early returns.
- Errors are values. They are wrapped with context (`fmt.Errorf("...: %w", err)`), checked with
  `errors.Is`/`errors.As`, and never ignored silently. `panic` is reserved for programmer errors
  that cannot occur.
- Every goroutine has an owner, a cancellation path (`context.Context`) and a defined exit.
- No dead code, no commented-out code, and no TODO without an issue number.

Rationale: whoever reads the code next, human or agent, has to be able to change it safely.

### V. Toolchain and Quality Gates

- The minimum supported Go version is 1.25. `go.mod` declares `go 1.25.0` and no `toolchain`
  line. Versions are managed with GVM. `.go-version` names the development version, which GVM
  selects on `cd`.
- A change merges only when all of these pass:
  - `gofmt -l .` prints nothing;
  - `go vet ./...` is clean;
  - `go test -race -cover ./...` passes.
- No external linter or analysis tool is part of the gates. Adding one is a Principle I exception.
- Builds and test runs go through the machine's shared job lock (`cpujob`), at `-p 4` at most and
  `-p 2` for long runs.

Rationale: one reproducible set of gates, available wherever Go is installed.

## Technical Constraints

- **Platforms:** macOS on arm64, and Linux on x64 and arm64, as the README states.
- **Renderer:** the tool runs an openRender the user has installed. It never ships, downloads or
  installs the renderer.
- **Licence:** AGPL-3.0-or-later. Adapters for third-party or in-house farm managers run as
  separate processes and do not import the tool's code.

## Development Workflow

- **Spec-kit stages:** specify → clarify → plan → tasks → analyze → implement → converge.
  The checklist stage is not run unless the maintainer asks for it on a particular spec.
- **Decisions:** always ask, never guess. Every unknown decision goes to the maintainer as a
  question with the recommended option first and the consequence of each option. The maintainer
  is informed and asked at every stage, especially at specify, clarify, plan, tasks and analyze.
- **Worktrees and branches:** each spec is worked in `../orender-dispatch-worktrees/0NN-<name>`
  on branch `0NN-<name>`, created from the current `main`. Bug fixes are worked in
  `../orender-dispatch-worktrees/fix-<issue>-<slug>` on branch `fix/<issue>-<slug>`. The main
  checkout is never edited. The spec's number is passed explicitly, after a search of the
  repository's issues.
- **Commits:** made in the maintainer's name, on the working branch only, never on `main` or a
  release branch. There is one commit at the end of each stage and one at the end of each phase
  of `tasks.md` during implement. Messages are clean, concise and in the repository's style
  (`type: summary`, plain sentences, lines of at most 72 columns). They carry no authoring or
  co-authoring footer. The only footer allowed is `Closes #N`. Stage and phase commits carry
  none. The final commit after converge carries one `Closes #N` line for the spec's own issue
  and one for every other issue the spec resolves.
- **Pull requests:** after converge, the final commit is made and a pull request is opened
  against `main` (or a release branch) in the maintainer's name. Its body has a `Closes #N` line
  for every issue it resolves, the spec's own issue included. The maintainer reviews it and
  merges it. No agent merges.
- **No task depends on the merge:** there are no post-merge steps and no merge-commit hashes
  in any document.

## Governance

- This constitution supersedes every other practice in the repository. `CLAUDE.md` holds the
  operational detail and MUST agree with it.
- Every plan has a Constitution Check against Principles I to V. A violation is justified in
  Complexity Tracking or the plan is changed.
- An amendment is made by pull request, approved by the maintainer. Its version changes by
  semantic versioning: MAJOR for removing or redefining a principle, MINOR for a new principle or
  section or a material expansion, PATCH for wording.

**Version**: 1.0.0 | **Ratified**: 2026-12-15 | **Last Amended**: 2026-12-15
