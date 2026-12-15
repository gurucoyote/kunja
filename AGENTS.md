# Agents Guide for kronach

A small task tracker for a few people: Go, SQLite, one HTTP API, a server
binary `khd` and a CLI binary `kh`. The design is in
`docs/design/tracker-server.md`; read it before changing behaviour.

Code, comments, identifiers, flag names, JSON keys, error messages, CLI/MCP
output, server logs and commit messages are English; documents meant for
Martin are German. **UI labels are the explicit exception:** user-facing web
labels, email notification text and German documents may be German. Internal
names and flags never become German.

The new CLI lives in `cmd/` and talks only to the HTTP API. The old Vikunja
client remains as reference under `api/`, `adapter/`, `internal/core`,
`internal/service` and `pkg/`. New features go into `internal/tracker` and
`internal/httpapi`.

## Project layout

- `internal/tracker/`: storage and rules. State is derived by `DeriveState`
  after every mutation and is never accepted from a client.
- `internal/httpapi/`: routes, auth (session cookie or bearer token), JSON
  encoding, error-to-status mapping, server-rendered web UI and embedded assets.
- `internal/serverconfig/`: YAML server configuration (`title`, `listen`,
  `database`, SMTP, CalDAV), shared per-user file plus `--config` per instance.
- `internal/caldav/`: CalDAV client bridge; credentials stay on the server.
- `internal/notify/`: SMTP email notifications for overdue and reminder
  triggers.
- `cmd/kronachd/`: server binary `khd`.
- `cmd/`: CLI binary `kh` and MCP tools on the HTTP API.
- `api/`, `adapter/`, `internal/core`, `internal/service`, `pkg/`: legacy
  Vikunja client, reference only. Do not add features there.
- `.github/workflows/ci.yml`: Linux + Windows tests, lint job, live battery.
- `scripts/build.sh`: builds `kh` and `khd` into the repo root.
- `scripts/check-all.sh`: the full local gate (gofmt, go fix, tidy, build,
  Windows build, vet, test, race, staticcheck, govulncheck, third-party
  notices, build, live battery).
- `scripts/test-kronachd.sh`: live battery against the built `khd`, including
  two-instance export/import.
- `scripts/third-party-notices.py`: generates/checks THIRD_PARTY_NOTICES.md.
- `CONFIGURATION.md`: server and CLI configuration with the YAML example.

## Build and check

    export GOTOOLCHAIN=auto
    scripts/check-all.sh

`go.mod` pins the full patch version (`go 1.27.5`); the installed toolchain is
older, so `GOTOOLCHAIN=auto` is required. `go test` alone is not done: the
live battery runs the built binary through setup, login, task lifecycle,
export/import and an unauthenticated request, and CI runs the same gate.
`GOOS=windows GOARCH=amd64 go build ./...` must stay green. `go mod tidy` is a
gate: CI runs it and requires no diff in `go.mod`/`go.sum`.

## Rules that must hold

- PATCH never moves state. Transitions go through `start`, `finish`, `reject`,
  `reopen`, `discard`.
- Every assignee of a task must sign off before it is accepted. A task with
  one assignee (own todo list) closes with one approval; a task with several
  assignees needs all of them. Owner is organizational and not an approver
  unless also assigned. No assignee: finish is rejected; a non-assignee
  cannot approve.
- Editing content of a finished or accepted task withdraws all approvals and
  puts it back to work. Changing owner touches no approvals. Changing the
  assignee list keeps approvals of remaining assignees and drops removed ones.
  Parent acceptance waits for all children to be closed.
- Passwords: PBKDF2-HMAC-SHA256 with random salt and parameters in the stored
  hash. Session and API tokens are stored only as SHA-256 hashes.
- Assignees live in `task_assignees` (many per task); old databases with
  `tasks.assignee_id` are migrated on Open.
- Error messages and everything on stdout/stderr are English. User-facing web
  UI labels are German and may stay German; code identifiers and flags are
  English.
- Dates are `YYYY-MM-DD`; timestamps are RFC3339.
- Export/import is a complete JSON dump (`format_version`, all tables, admin
  only) with an atomic validated replace. It contains password and token
  hashes; CLI exports use mode 0600. Never log or paste dump contents.
- Server runtime configuration comes from YAML (`~/.config/kronach/config.yaml`
  or `--config`), with flags overriding it; the instance `title` drives page
  titles, manifest and home-screen name.
- Web UI follows `docs/design/tracker-server.md`: one focusable element per
  project tab and per task row, row-local action menu, explicit Save/Cancel,
  no project name "Kronach" anywhere in the UI. Keep the screenreader rules in
  `internal/httpapi` tests when touching templates or CSS.
- Never hardcode the old Vikunja base URL; configuration comes from flags,
  environment or config file.

## Tests

Tests are claims about behaviour. Every new test needs a red proof: it must
fail against the old source or a minimal sabotage of the production line, with
`-count=1`, and pass after restoring. A test that cannot be made to fail for
the right reason is not accepted. Keep the named examples and add table cases
or properties where a rule has boundaries. Assert values, not counts alone;
pair every absence assertion with a positive control; never weaken, skip or
delete an assertion to get green. Use `writing-meaningful-tests` when adding or
auditing tests. Decide per claim whether it belongs in a unit test or the live
battery; both must exercise the real entry point, not a hand-wired copy.

## Reuse before building

Before implementing a feature, look for the module or function that already
does it or something close: search the repo for the verb and noun, not for a
file name. Extend the existing one instead of adding a second. Check the
standard library and the linked dependencies first; add a dependency only with
a short reason why the standard library is not enough, then run govulncheck
and regenerate THIRD_PARTY_NOTICES.md. DRY and KISS decide the outcome: one
implementation, the smallest one that holds.

## Working process

1. Read `docs/design/tracker-server.md`, `git status` and the relevant tickets.
   Settle intent before code.
2. Write tests first where a test can exist (RED, GREEN, REFACTOR); the red
   proof names what fails and why.
3. Keep one topic per commit and put the ticket ID in the subject when there
   is one.
4. Run `scripts/check-all.sh`; a green unit run alone is not proof.
5. Put the measured result on the ticket, export `.beads/issues.jsonl` and
   commit the tracker with the change.

## Tickets: bd

Tickets live with bd in `.beads/`, prefix `kronach`. Every bd call uses
`--no-daemon` (set in `.beads/config.yaml`). After a ticket change:

    bd export -o .beads/issues.jsonl --no-daemon
    git add .beads/issues.jsonl

and commit it with the change. Close only after build and checks ran, with the
flag: `bd close <id> -r "<reason>"`. Create the ticket first and paste the real
ID; never commit a guessed or placeholder ID. Remaining work is a ticket, not
a sentence in chat. Never put personal data, credentials, mail addresses or
machine-specific paths in tickets or the exported JSONL.

## Git

The Go module path is `github.com/gurucoyote/kronach`, matching the other
projects. The repository is not published yet; the path is reserved for the
later publication and push stays manual.

The remote is `origin` on GitHub, but pushing is a manual step: only when
Martin asks for it in that session, never as part of a session. Pull and fetch
follow the same rule. Commit atomically, one topic per commit, imperative
subject under 72 characters. Keep `.beads/issues.jsonl` in the same commit as
the ticket change it belongs to. Never commit build artifacts, local databases,
config files with secrets or a copy of a foreign project's source. Nothing
personal goes in: no `/root` or `/home` paths, no credentials, no notes meant
for one machine. A local path in a test or a plan breaks for a stranger; take
it from the environment instead.

## Licence

BSD-3-Clause (see LICENSE). NOTICE names the modules that need a notice;
THIRD_PARTY_NOTICES.md is generated from the module cache by
`scripts/third-party-notices.py` and checked in `scripts/check-all.sh` and CI.
A module without a licence file fails the generator. No module is modified.
A binary handed out carries NOTICE, LICENSE and THIRD_PARTY_NOTICES.md.

## Sprache

- Code: identifiers, function names, flags, JSON keys, error messages,
  everything printed to stdout/stderr, and code comments are English.
- User-facing German is allowed in the web UI, email notification text and
  German content documents (README, design documents, notes); it uses real
  umlauts (ä, ö, ü, ß), never ae/oe/ue/ss. Commit subjects stay English and
  imperative, and internal names, flags and error texts stay English.
- progress.txt and learnings.txt count as code documentation: English.

## Session close

Work is complete when:

1. Remaining work is a ticket, not a sentence in the chat.
2. `scripts/check-all.sh` is green, including Windows cross-build and live
   battery.
3. `bd export -o .beads/issues.jsonl --no-daemon` ran and the file is committed
   with the change.
4. `git status` is clean and every commit message names the work.
5. The ticket has the measured outcome or the commit hash in its reason.

The push stays outside this list: it happens on Martin's word (see Git). Work
counts as done by the build and the run on the target, never by a clean
compile.

## User Story Capture Helper

Trigger this workflow only when the user explicitly asks for a "user story",
"story card" or similar artifact; confirm intent if ambiguous. Collect
`As a ...`, `I want ...`, `So that ...`, acceptance criteria and metadata,
present the formatted story for approval, then append it to `user-stories.txt`
at the repo root (create if missing, separate entries with `---`, ISO-8601
timestamp plus agent name, never overwrite). Mention in the final message that
the story was captured.

## Blood Mirror Critic Helper

Activate only when the user explicitly asks for a harsh critique or "blood
mirror". Read the relevant code and design docs first, then report strictly as
1. Findings ordered by severity with file:line references, 2. Gaps/Risks,
3. Next Actions. Blunt and evidence-based; no fixes during the critique.
