## v0.9.0 (2026-11-29)

### Feat

- **cli**: keep output lean when no terminal is attached
- **cachewhack**: add --json, --yes and --dry-run; never delete without an answer
- **junksweep**: add --json, --yes and --dry-run; match junk names exactly

### Refactor

- **cli**: share the confirmation prompt and size formatting

## v0.8.0 (2026-11-29)

### Feat

- **dupekill**: add perceptual-hash mode for resized and re-encoded images

### Fix

- **dupekill**: resolve aliased paths when checking --move-to for overlap

### Refactor

- share one scan/hash/match engine between twincheck and dupekill

## v0.7.0 (2026-08-26)

### Feat

- **dupekill**: add pixel-hash mode for image duplicate detection

## v0.6.0 (2026-06-19)

### Feat

- **twincheck**: add case-insensitive path comparison (default on)
- **dupekill**: add partial hashing and size pre-filter for large file dedup

## v0.5.0 (2026-04-24)

### Feat

- add progress bars, new dedup modes, and case-insensitive matching

### Refactor

- **dupekill**: move duplicate summary to end of dry-run output

## v0.4.0 (2026-01-10)

### Feat

- **dupekill**: add path-only mode for unsafe duplicate detection

## v0.3.0 (2025-12-31)

### Feat

- integrate cachewhack into main ds program
- add cachewhack module for system-wide cache and junk removal

## v0.2.0 (2025-12-31)

## v0.1.0 (2025-11-04)

### Feat

- ds CLI with junksweep & twincheck sub-commands, automated multi-platform release

### Fix

- **ci**: provide GITHUB_TOKEN to goreleaser-action

### Refactor

- ds CLI with junksweep & twincheck sub-commands, --version
