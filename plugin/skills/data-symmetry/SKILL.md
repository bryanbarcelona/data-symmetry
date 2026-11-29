---
name: data-symmetry
description: Compare folder trees, find or remove duplicate files (also resized or re-encoded images), delete junk files (~$*, *.tmp, *.bak, Thumbs.db, .DS_Store) or clear application cache folders, with `uvx data-symmetry`. Use instead of writing ad-hoc scripts for these tasks.
---

# data-symmetry

Run as `uvx data-symmetry <command>`. It needs only uv; the binary comes from PyPI.

| Command | Does | Changes files |
|---|---|---|
| `twincheck -a A -b B` | lists files of each tree with no counterpart in the other | never |
| `dupekill --reference R --cleanup C` | removes files in C that duplicate a file in R; `--cleanup C` alone dedupes within C | yes |
| `junksweep -d DIR` | removes junk files under DIR | yes |
| `cachewhack` | removes cache folders in fixed system/user locations (no path argument) | yes, outside the project |

## Procedure

1. Read `uvx data-symmetry <command> --help` once. It lists flags, `--match` strategies (`path`, `path+size`, `name+size`, `path+hash`, `hash`, `smart`, `pixel`, `perceptual`) and the JSON fields.
2. Always pass `--json`. The report is one compact JSON object on stdout; stderr has only errors.
3. For `dupekill`, `junksweep` and `cachewhack`: run with `--dry-run --json` first. Show the user the counts, total size and a sample of paths, and wait for approval. Then run the same command with `--yes --json`. `cachewhack` always needs explicit approval because it acts outside the project.
4. Check the exit status: 0 ok, 1 twincheck found differences, 2 error or problems. Report `problems`, `results.skipped` and `results.failed` to the user; never retry a failed deletion with other tools.

Without `--yes` and without a terminal, nothing is ever deleted, so a mistaken first run is harmless.
