# flok

A thin wrapper around [Mutagen](https://mutagen.io/) for keeping named
**bundles of arbitrary paths** in sync across machines via a single canonical
**hub** host.

## Model

- **Hub** — one always-on machine. Holds the canonical copy of every bundle
  under `~/.flok/bundles/<name>/`. Configured once with `flok hub set`.
- **Bundle** — a named set of paths. Paths can be anywhere: a project root,
  Claude/Codex per-project dirs, dotfiles, random configs. Each path syncs
  bidirectionally between every subscribed machine and the hub.
- **Path** — stored in tilde-form (`~/dev/foo`) when under `$HOME`, absolute
  otherwise. Replayed per-machine at retrieval time.

flok itself stores no client-side registry beyond `~/.config/flok/config.toml`
(just the hub address). The hub's `~/.flok/bundles/` directory tree *is* the
registry: nothing to parse, nothing to corrupt.

## Install

```
go install github.com/DigiBugCat/flok@latest
# requires `mutagen` in PATH on every machine, hub included
```

## Quickstart

```
# One-time: point this machine at your hub
flok hub set you@homemac

# On the machine that has the canonical copy of a project:
flok new foo
flok add foo ~/dev/foo
flok add foo ~/.claude/projects/-Users-you-dev-foo

# On a second machine:
flok hub set you@homemac
flok get foo                  # creates ~/dev/foo and the Claude dir, starts mutagen

# Anywhere:
flok ls                       # bundles on the hub
flok show foo                 # paths in 'foo' + sync state here
flok status                   # this machine's flok mutagen sessions
flok drop foo                 # stop syncing 'foo' on this machine (files stay)
flok rm foo ~/old-path        # remove path from bundle (stops sync everywhere)
```

## Commands

| Command | Purpose |
|---|---|
| `flok hub set <user@host>` | Configure the hub. Verifies SSH connectivity. |
| `flok hub show` | Print the configured hub. |
| `flok new <name>` | Create an empty bundle on the hub. |
| `flok add <name> <path>` | Add a local path to the bundle and start syncing. |
| `flok rm <name> <path>` | Remove a path from the bundle (stops sync everywhere). |
| `flok get <name>` | Bring a bundle to this machine; refuses non-empty targets unless `--force`. |
| `flok drop <name>` | Stop syncing a bundle on this machine. Files stay; hub untouched. |
| `flok ls` | List bundles on the hub. |
| `flok show <name>` | List paths in a bundle with per-path sync state here. |
| `flok status` | This machine's flok-managed Mutagen sessions. |

## Architecture

```
laptop A ─────┐                       ┌───── laptop B
  mutagen     │                       │     mutagen
   session    │                       │      session
              ▼                       ▼
        ┌─────────────────────────────────┐
        │   hub (always-on Mac)           │
        │   ~/.flok/bundles/<name>/       │
        │     paths/<id>      (1-line file: tilde-form path)
        │     data/<id>/      (canonical content, synced by mutagen)
        └─────────────────────────────────┘
```

- Transport: SSH only. No daemon on the hub, no HTTP API.
- File sync: one Mutagen session per (bundle, path, machine), named
  `flok-<bundle>-<id>` where `<id>` is the sha256-prefix of the path.
- Path ID: deterministic; the same path generates the same ID on every machine,
  so sessions are addressable without extra bookkeeping.

## Caveats

- **Same username helps.** Tilde paths are expanded per-machine. If usernames
  differ (`andrew` vs `andrew.sulistio`), absolute paths under `$HOME` differ —
  Claude/Codex per-project encoded directories (which bake the absolute path
  into their name) won't line up. Outside the home directory this is a non-issue.
- **First-add wins.** When you `flok add` a path to a fresh bundle, the local
  contents seed the hub. If you `flok add` the same path on a second machine
  before that machine has done `flok get`, you'll race the hub. Order: one
  machine seeds, others `flok get`.
- **Conflict resolution.** Mutagen runs in `two-way-resolved` mode — last-write
  wins on file-level conflicts. If you care about a file, commit it to git;
  flok is for movement, not history.
- **Secrets don't ride along.** Don't add `~/.ssh/`, `~/.config/<thing>/auth.json`,
  or anything else that's per-machine credentialed.

## Development

```
go build -o flok .
go vet ./...
```

Layout:

```
main.go
cmd/                 # one file per cobra subcommand
internal/config/     # client config at ~/.config/flok/config.toml
internal/hub/        # SSH operations against the hub
internal/mutagen/    # mutagen CLI wrapper
internal/paths/      # tilde-form contraction/expansion, path IDs
```
