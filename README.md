# pc-utils

Small utilities for running and looking after my PCs.

| Tool | What it does | Language |
|---|---|---|
| [pcwatch](tools/pcwatch) | Live btop-style monitor for a remote PC over SSH | Go |

## Layout

```text
tools/
  <name>/        one self-contained tool per folder
    README.md    what it does, setup, usage
    Makefile     build, test, install, uninstall
```

Tools don't share code or dependencies, so each can use whatever language suits
it and be removed without affecting the others.

## Install a tool

```bash
make list                     # what is here
make install TOOL=pcwatch     # into ~/.local/bin
make test                     # test every tool
```

## Add a tool

1. Create `tools/<name>/` with a `README.md` and a `Makefile` that has `build`,
   `test`, `install` and `uninstall` targets.
2. Install into `$(PREFIX)/bin`, with `PREFIX` defaulting to `~/.local`.
3. Add a row to the table above, and any build output to that tool's
   `.gitignore`.

Keep hostnames, addresses and keys out of the code: this repo is public. Use
SSH aliases, environment variables or files in `~/.config` instead.

## Licence

[Apache 2.0](LICENSE)
