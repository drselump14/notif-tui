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
| `enter` / `m` | Toggle read/unread on selected item |
| `M` | Mark all loaded items read |
| `a` | Toggle showing read items (hidden by default) |
| `r` | Force refresh |
| `q` / `ctrl+c` | Quit |

The list also auto-refreshes live (filesystem watch + a periodic fallback
poll) as new notifications arrive.

## Notes

- Unread/read state shown here can drift slightly from reality if you
  clear notifications from the real Notification Center while `notif-tui`
  is running — hit `r` to resync.
- Built with [bubbletea](https://github.com/charmbracelet/bubbletea) and
  [lipgloss](https://github.com/charmbracelet/lipgloss).
