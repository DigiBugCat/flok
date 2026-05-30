# flok

A thin wrapper around [Mutagen](https://mutagen.io/) for keeping named
**bundles of arbitrary paths** in sync across machines via a single always-on
**hub** host. Each path lives at the **same natural location on every machine,
the hub included** — flok mirrors it, it does not stash a private copy.

Run `flok` with no arguments to browse and manage everything interactively;
every action also has a plain subcommand for scripting.

## Model

- **Hub** — one always-on machine, configured once with `flok hub set`. It holds
  each synced path at its own natural location (e.g. `~/Obsidian/vault/.codex`),
  just like every other machine; `~/.flok/bundles/<name>/` holds only flok's
  bookkeeping (which paths belong to which bundle).
- **Bundle** — a named set of paths. Paths can be anywhere: a project root,
  Claude/Codex per-project dirs, dotfiles, random configs. Each path syncs
  bidirectionally between every subscribed machine and the hub.
- **Path** — stored in tilde-form (`~/dev/foo`) when under `$HOME`, absolute
  otherwise. Resolved against each machine's own home, so the same tilde path
  maps to the right place everywhere.

flok itself stores no client-side registry beyond `~/.config/flok/config.toml`
(just the hub address). The hub's `~/.flok/bundles/` directory tree *is* the
registry: one tiny file per path, nothing to parse, nothing to corrupt. Because
the hub mirrors paths at their natural location, the hub is a first-class
participant — no `flok get` needed there for its own copy.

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

## Interactive browser

Running `flok` with no arguments opens a terminal UI (built with
[Bubble Tea](https://github.com/charmbracelet/bubbletea)) that lists your
bundles, shows which paths are synced on this machine (`●` synced / `○` not
here), and lets you act on the selected row without dropping to the shell:

| Key | Action |
|---|---|
| `↑`/`↓`, `j`/`k` | move |
| `⏎` / `tab` | expand / collapse a bundle |
| `s` | sync (pull) the selected bundle or path onto this machine |
| `d` | drop (stop syncing) the selected bundle or path |
| `a` | add a local path to the selected bundle |
| `x` | remove the selected path from the bundle (asks first) |
| `n` | create a new bundle |
| `H` | set / change the hub |
| `r` | refresh |
| `q` | quit |

If no hub is configured yet, it prompts for one inline. Destructive and
merge-into-existing actions ask for confirmation.

## Commands

| Command | Purpose |
|---|---|
| `flok` | Launch the interactive browser (the default with no arguments). |
| `flok hub set <user@host>` | Configure the hub. Verifies SSH connectivity. |
| `flok hub show` | Print the configured hub. |
| `flok new <name>` | Create an empty bundle on the hub. |
| `flok add <name> <path>` | Add a local path to the bundle and start syncing. Refuses to merge into a non-empty folder already on the hub unless `--force`. Use `--ignore <glob>` (repeatable) to exclude subpaths, e.g. a credential file. |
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
        ┌──────────────────────────────────────────────┐
        │   hub (always-on Mac)                          │
        │   ~/.flok/bundles/<name>/paths/<id>            │
        │       (1-line record: tilde-form path)         │
        │   <the path's natural location, e.g.           │
        │    ~/Obsidian/vault/.codex>  ← mutagen syncs here
        └──────────────────────────────────────────────┘
```

- Transport: SSH only. No daemon on the hub, no HTTP API. Mutagen ships its own
  agent to the hub over SSH, so the hub needs neither flok nor mutagen installed.
- File sync: one Mutagen session per (bundle, path, machine), named
  `flok-<bundle>-<id>` where `<id>` is the sha256-prefix of the path. The Mutagen
  endpoint on the hub is the path's natural location, not a private store.
- Path ID: deterministic; the same path generates the same ID on every machine,
  so sessions are addressable without extra bookkeeping.

## Caveats

- **Same username helps.** Tilde paths are expanded per-machine. If usernames
  differ (`alice` vs `alice.work`), absolute paths under `$HOME` differ —
  Claude/Codex per-project encoded directories (which bake the absolute path
  into their name) won't line up. Outside the home directory this is a non-issue.
- **First-add wins.** When you `flok add` a path whose natural location on the
  hub is empty (or absent), the local contents seed it. If that location already
  has files, `flok add` refuses unless you pass `--force` — then it merges your
  local folder into the hub's (a two-way sync, this machine winning conflicts).
  Order for a clean setup: one machine seeds, others `flok get`.
- **Conflict resolution.** Mutagen runs in `two-way-resolved` mode — last-write
  wins on file-level conflicts. The hub holds a live working copy too (not a dumb
  store), so when two machines edit the same file between syncs, one version is
  overwritten. If you care about a file, commit it to git; flok is for movement,
  not history.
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
