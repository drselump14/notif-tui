# notif-tui

A terminal UI for macOS Notification Center — see what's unread, read the
full text, mark things read, without opening the Notification Center panel.

![demo](demo.gif)

*(Demo uses synthetic notifications, not real data.)*

## Why

macOS doesn't give you a quick way to scan what's piled up in Notification
Center from the terminal. `notif-tui` reads the same on-disk store the
system itself uses and gives you a fast, keyboard-driven list.

## How it works

Notification Center keeps its state in a sqlite database at
`~/Library/Group Containers/group.com.apple.usernoted/db2/db`. A
notification is "unread" when its UUID is in the `delivered` set for its
app but not yet in `displayed`. `notif-tui` reads that directly (read-only)
and renders it as a list + detail panel.

Marking something read in `notif-tui` is **local only** — it writes to its
own file (`~/.notif-tui/read.json`), never to the system database. That
database is actively managed by a running system daemon; writing into it
directly risks corrupting it or racing with the daemon, so this tool
doesn't attempt it. Marking read here hides the item from `notif-tui`'s own
list; it does not clear the real banner/badge in Notification Center.

## Install

Requires Go and **Full Disk Access** granted to whatever terminal app runs
it (System Settings → Privacy & Security → Full Disk Access) — the
notification database lives under a protected path.

```sh
git clone https://github.com/drselump14/notif-tui.git
cd notif-tui
go build -o notif-tui .
cp notif-tui ~/.local/bin/   # or anywhere on your PATH
```

## Usage

```sh
notif-tui          # interactive TUI
notif-tui --list   # plain-text dump (tab-separated), for scripting
```

### Keys

| Key | Action |
|---|---|
| `↑`/`k` / `↓`/`j` / mouse wheel | Move selection |
| `e` / `enter` | Toggle read/unread on selected item |
| `A` | Mark all loaded items read |
| `a` | Toggle showing read items (hidden by default) |
| `x` | Mute source: Firefox opens its notification permissions (site copied to clipboard); other apps open their macOS Notifications settings |
| `X` | Open the app's macOS Notifications settings (e.g. silence all of Firefox) |
| `1` / `+` | Rank the selected notification high (same key again to undo) |
| `2` | Rank it normal |
| `3` / `-` | Rank it low and mark it read |
| `D` | Mark every low-importance notification read (asks: press `D` again) |
| `s` | Sort by importance (default) or newest first |
| `r` | Force refresh |
| `q` / `ctrl+c` | Quit |

The list also auto-refreshes live (filesystem watch + a periodic fallback
poll) as new notifications arrive.

## Importance (`1` / `2` / `3`)

Rank notifications high, normal or low and the list learns what matters to
you; no model, nothing leaves the Mac. A rank counts for three levels: the app, the kind
(the title's first word, e.g. `⏳` for waiting Claude sessions) and the
title pattern (its first part, digits as `#`: one chat, one session,
`file moved`). New notifications are scored from the most specific level
with ranks (high counts 1, normal 0.5, low 0), and the list sorts by that score (ties newest first).

The first column shows it: `▲`/`■`/`▼` your own rank, a red `●` important, a
yellow `●` in between, a gray `●` low, blank with nothing to go on. The
detail panel says what a score was learned from. An app's ranks alone never
make a notification high or low, since one app (terminal-notifier) can relay
many unrelated senders. Ranks are kept in `~/.notif-tui/ranks.json`.

## Notes

- Unread/read state shown here can drift slightly from reality if you
  clear notifications from the real Notification Center while `notif-tui`
  is running — hit `r` to resync.
- Built with [bubbletea](https://github.com/charmbracelet/bubbletea) and
  [lipgloss](https://github.com/charmbracelet/lipgloss).
