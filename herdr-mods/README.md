# Bermuda in the Herdr app

A mod is a piece of the [Herdr app](https://herdr.dev)'s window. This folder holds
Bermuda's: the board as a pane, beside your terminals.

![The Bermuda pane](bermuda/preview.png)

| folder | what it adds |
|--------|--------------|
| [`bermuda`](bermuda/RECIPE.md) | a pane with what needs you, runs, jobs, threads, checklists, A.LOG and IMPROVE |

A checklist shows every item with its box: ticked, open, waiting on somebody, or dropped.

![A checklist in the Bermuda pane](../assets/app-checklist.png)

## What you need

- the Herdr app with herdr-core (`hc`). Built and used with 0.1.21 and 0.1.23 on
  macOS; Linux and Windows have not been tried yet
- Bermuda 4.1.0 or newer. With 4.0.0 the pane works, but IMPROVE stays empty and
  checklists show only their open items:
  `go install github.com/bon5co/bermuda/v4/cmd/bermuda@latest`

The pane looks for `bermuda` on the `PATH`, then in `~/.local/bin` and
`~/go/bin`. If yours is somewhere else, the pane asks for its path and remembers it.

## Install it by hand

```bash
git clone --depth 1 https://github.com/bon5co/bermuda
ls ~/.config/herdr-app/mods/bermuda   # must not exist yet
mkdir -p ~/.config/herdr-app/mods
cp -R bermuda/herdr-mods/bermuda/mods/bermuda ~/.config/herdr-app/mods/
herdr-app check ~/.config/herdr-app/mods/bermuda
```

Open it from the command palette: **Bermuda**. For a key, copy the line in
[`bermuda/keys.json`](bermuda/keys.json) into the `global` section of
`~/.config/herdr-app/keys.json`: `⇧⌘J` on a Mac, `Ctrl+Shift+J` elsewhere.

To remove it, delete `~/.config/herdr-app/mods/bermuda` and that line.

## Or ask an agent

> Add the Herdr mod at github.com/bon5co/bermuda, folder herdr-mods/bermuda.
> Read its RECIPE.md and every file first, and follow "Layouts and mods other
> people made" in ~/.config/herdr-app/AGENTS.md.

## What it runs

Mods are trusted code, so here is all of it. The pane runs two programs, both on
this computer, and never reaches the network:

- **`bermuda`**: `board --json` every 5 seconds while the window is visible,
  `thread log` and `improve read` for what you are looking at, and, when you press a button,
  `job run`, `flow resume`, `flow close` or `start`.
- **`hc`** (herdr-core): `run`, `wait`, `read` and `rm`, to give `job run` and
  `flow resume` a terminal of their own. They last as long as the work does, so they
  carry on when you close the pane or the window.

On macOS and Linux both go through `env`, which sets `BERMUDA_HERDR=hc` so that
what you start here runs here. The pane writes no files of its own. It keeps the tab
you were on and a path you typed in the Herdr app's own state.
