# Bermudamon

Bermuda ships one Claude Code mod, [`mods/bermudamon`](../mods/bermudamon/README.md):
a pet in the prompt footer that follows your work and your bermuda checklist.

```
/plugin marketplace add bon5co/bermuda
/plugin install bermudamon@bermuda
```

![The footer at four terminal widths](../assets/bermudamon-footer.png)

The repository root carries `.claude-plugin/marketplace.json`, which is how
Claude Code finds the mod; `go install` does not touch it, and it is a different
thing from the mod for the Herdr app in `herdr-mods/bermuda`. It reads
the same store the `bermuda` command does, so install the command too
([Install](../README.md#install)) for the checklist part to work.
