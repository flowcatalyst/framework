# Contract: the Rust build

Status: R0 (2026-10-12); sections 3 and 7 amended 2026-12-07 (owner rulings of that day: the names
are settled, releases are git tags). The Rust counterpart of [`build.md`](build.md). Design:
[`../rust/design.md`](../rust/design.md) section 2.

## 1. Where it lives

The `rust/` directory of this repository is one Cargo workspace. It is not a Maven module; the Java
build ignores it. It shares with the Java build the contracts, `ui-kit/` and the conformance
vectors in `conformance/` at the repository root.

## 2. Toolchain and editions

- Edition 2024 for every crate.
- `rust-toolchain.toml` pins `1.98.1` (the FlowCatalyst platform's pin) with `clippy` and
  `rustfmt`; `rust-version = "1.98"` in `[workspace.package]`. Both change together, in one
  commit, deliberately.
- The MSRV is the pinned toolchain at the time of a minor release and is raised only in a minor
  release.

## 3. Crates and features

- The crate names are `fw-*` (`fw-core`, `fw-db`, ...): settled (owner, 2026-12-07; design decision
  19). They match the Go package `fw`, the command `fw`, the tables' prefix `fw_` and the asset path
  `/fw-ui/`. `fc-*` is the platform's prefix and is not used here.
- `publish = false` stays on every crate: the crates are released by git tag (section 7), not to
  crates.io, and the setting refuses a `cargo publish` made by mistake. Nothing is reserved on
  crates.io.
- Drivers are **Cargo features** of their capability crate (`postgres`, `redis`), with the same
  names in every crate. Default features are the minimum that works with no infrastructure (memory
  drivers). Features add drivers and integrations; they never change behaviour, so feature
  unification is always safe.
- Feature `testing` on a capability crate exposes its fakes and its contract test suite (the Java
  test-jars).
- A driver named in configuration whose feature is not compiled in fails start-up with a problem
  that names the feature to enable.
- Files a crate embeds (migrations, SQL statements, Lua scripts) are copies **inside the crate**,
  so the crate can be packaged; a conformance test compares each copy with the shared file or the
  Java resource byte for byte.

## 4. Lints and formatting

- `[workspace.lints]`: the platform's table (`unsafe_code` denied; `absolute_paths` with two
  segments, `wildcard_enum_match_arm`, `unwrap_used`, `expect_used`, `panic`,
  `let_underscore_must_use`, `await_holding_lock`, `await_holding_refcell_ref`, `dbg_macro`, `todo`,
  `unimplemented`), plus `missing_docs`, `unreachable_pub` and `rust_2018_idioms`. Every crate has
  `[lints] workspace = true`.
- `clippy.toml`: tests may unwrap, expect and panic. Wall time comes from the injected `Clock`:
  `disallowed-methods` refuses jiff's and the standard library's readers of the system clock and of
  the host's time zone (`SystemClock` is the one reader, with an `#[expect]`).
- CI runs `cargo fmt --all --check` and `cargo clippy --workspace --all-targets --all-features --
  -D warnings`.

## 5. Supply chain

`cargo deny check` (`rust/deny.toml`): crates.io only; permissive licences only (Apache-2.0, MIT,
BSD, ISC, Zlib, Unicode and similar), no copyleft (no AGPL, GPL, LGPL or MPL); RustSec advisories,
unmaintained and unsound crates refused. Dependencies are declared once in
`[workspace.dependencies]`. `cargo vet` is not required (decision 3).

An advisory is cleared by updating the crate (the lock file first, then the dependency that pulls it
in) or by replacing an unmaintained crate. Only an advisory with no fixed version anywhere may be
accepted instead, as an entry in `deny.toml`'s `ignore` list with its id, why it does not apply or
cannot be fixed yet, and a date to look again; the checks themselves are never loosened. Accepted
since 2026-11-18: `RUSTSEC-2026-0440` (`astral-tokio-tar` unmaintained, through `testcontainers` in
`fw-test` only). `chrono` is refused (a `bans` entry): time is `jiff`.

## 6. CI

`.github/workflows/rust.yml`, run when `rust/`, `conformance/` or the workflow change: format,
clippy, tests (PostgreSQL 18 and Redis as service containers, passed to `fw-test` through
`FW_TEST_DATABASE_URL` and `FW_TEST_REDIS_URL`), and `cargo deny`.

## 7. Release

The Rust framework is released by a git tag of this repository (owner ruling 2026-12-07). There is
no registry: Cargo cannot publish to GitHub Packages, and crates.io is not used (section 7.5).

### 7.1 What a release is

- One version for the whole workspace: `version` in `[workspace.package]` of `rust/Cargo.toml`, which
  every crate inherits. A release is the tag `rust-vX.Y.Z` on a commit of `main` whose manifest says
  `X.Y.Z`. The repository's `vX.Y.Z` tags are the Java release and its `go/...` tags the Go modules';
  they do not count here.
- What a consumer may depend on: the crates in `rust/crates/` and the tool `cargo-fw`
  (`rust/tools/cargo-fw`). `rust/conformance` and `rust/examples/*` are in the tag because they are
  in the repository; they are not for consumers.
- Semantic versioning. While the version is `0.y.z` a minor release may break and a patch release
  may not. The MSRV rule is section 2's.

### 7.2 How a service depends on it

```toml
fw-core = { git = "https://github.com/flowcatalyst/framework", tag = "rust-v0.1.0" }
```

- Every `fw-*` dependency of one service names the same tag. Two tags in one build are two copies
  of `fw-core`, whose types do not agree. A service with a workspace states the dependencies once,
  in its `[workspace.dependencies]`.
- A tag is an exact pin: there are no version ranges, and an upgrade is the tag changed on every
  line. A branch (`branch = "main"`, or no `tag`, `rev` or `branch` at all) is for trying an
  unreleased change, never for a deployed service.
- The framework's own `Cargo.lock` is not used by a consumer: the service resolves the framework's
  dependencies itself and commits its own lock file.
- `cargo-fw` is installed from the same tag:
  `cargo install --locked --git https://github.com/flowcatalyst/framework --tag rust-v0.1.0 cargo-fw`.
- To build against a checkout of the framework, a service adds a
  `[patch."https://github.com/flowcatalyst/framework"]` table that maps each crate to its path. It
  is never committed.

### 7.3 Cutting a release

`scripts/release-rust.sh <patch|minor|major|X.Y.Z>`, from a clean `main` that is not behind
`origin/main`. The bump base is the highest `rust-vX.Y.Z` tag; with none it is `0.0.0`, and the
first release is cut with an explicit version.

1. When the manifest does not say the new version yet, the script writes it (`rust/Cargo.toml` and
   the workspace's entries in `rust/Cargo.lock`) and stops. The change is committed and pushed like
   any other, and the script is run again when CI has passed.
2. It refuses unless `HEAD` is `origin/main`, the tag is new, `rust/` changed since the last release,
   and the workflow `rust` succeeded on a pushed commit that holds the last change to `rust/`,
   `conformance/` and the workflow. A release is never tagged on a red or a missing CI run.
3. It runs the release check (section 7.4) against `HEAD`.
4. It asks, then makes the annotated tag and pushes the tag alone. `RELEASE_DRY_RUN=1` runs every
   check and tags nothing.

After a release the application template is moved to the new tag (`go/fwcli/_template/rust-service`,
the `tag` of every `fw-*` line in `Cargo.toml.tmpl`), checked with
`make -C go rust-template-release-check`, and released with `fwcli`
([application template contract](application-template.md) section 11, "Releases in order").

### 7.4 The release check

A release is proved by building a service against it as a consumer does, not by the workspace's own
build: a path dependency hides a crate that reads a file outside itself, a setting only the
workspace has, and a dependency only the workspace's lock file pins.

- The service is the one `fw new --lang rust` writes. It is the check's subject because it is what a
  new service starts as, and it uses what a service uses: settings and secret settings read from
  configuration, a database with migrations, use cases whose events and audit rows are written to
  the outbox in the use case's transaction, a durable timer written to the outbox with the record
  that needs it, event types and roles declared in code and sent by `sync`, a receiver on a named
  dispatch endpoint that the timer is delivered to, signed, in a test, sign-in, the admin area,
  server-rendered pages, and an OpenAPI document generated from the declared operations and
  compared with the committed one ([application template contract](application-template.md)
  section 10a). A capability the template stops using is a capability the
  release check stops proving, so the template does not drop one without this list changing.
- `make -C go rust-template-git-check REV=<commit>` (the release script runs it with `HEAD`):
  generates the service with each answer set, rewrites every `fw-*` dependency to this repository
  as a git dependency at that commit (`git = "file://..."`, `rev = "..."`), and runs the service's
  own checks: format, clippy with warnings refused, and its tests, the ones that need PostgreSQL
  included (Docker, or `FW_TEST_DATABASE_URL`). The dependencies are resolved fresh, with no lock
  file, as a new service resolves them.
- `make -C go rust-template-check` is the same with path dependencies on the checkout (what CI runs
  on every change to `rust/` or the template); `make -C go rust-template-release-check` builds the
  template as it is written, against the tag it names.

### 7.5 Not built, and why

- **crates.io.** A name and a version there are permanent, each of the crates is published in
  dependency order at every release, and each must build from its own directory. It buys version
  ranges, `cargo add` and docs.rs, which matter when developers outside the organisation adopt the
  framework or a published crate depends on it. Moving later changes one line per dependency in a
  service: Cargo lets a package be renamed while its library keeps the name `fw_core`.
- **`cargo semver-checks`.** It is added to the release script when the version reaches `1.0.0` or
  the crates go to crates.io, whichever is first; until then a minor release may break.
- **A release workflow.** The tag is cut by the script from a person's machine, as the Go modules'
  tags are.
