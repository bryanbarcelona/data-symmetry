<p align="center">
  <img src="images/data_symmetry_w_text_animated.gif" alt="Header GIF">
</p>

# Data-Symmetry

A powerful, high-performance command-line utility built in Go for maintaining order and efficiency across your file systems. **Data-Symmetry** (`ds`) provides a suite of concurrent tools for identifying junk, eliminating duplicates, and synchronizing directory trees. Run it without installing via `uvx data-symmetry`. It is built to be used by people and AI agents alike (`--json`, stable exit codes).

-----

## ✨ Features

The tool offers four primary commands, each designed for a specific file management task:

### 1\. `junksweep`

Finds temporary and junk files under `--dir` and deletes them after one confirmation.

  * **Junk files:** Office owner files (`~$*`), Word temp files (`~wrl*`), LibreOffice locks (`.~lock.*`), `*.tmp`, `*.bak`, `Thumbs.db` and `.DS_Store`. Matching is case-insensitive and anchored to the start, the end or the whole name, so `layout.tmpl` or `photo.bak.jpg` never match.
  * **Safety:** the list is always shown first, with the same prompt, `--yes` and `--dry-run` rules as `dupekill`. Each file is re-checked right before deletion, and a file changed since the scan is skipped. Links and junctions are never followed.

### Shared matching engine

`twincheck` and `dupekill` share one scanner, one set of hashers and one matcher, and take the same `--match` strategies. `twincheck` lists files that have **no** counterpart in the other tree. `dupekill` acts on files that **do** have one.

| `--match` | Two files match when they have… |
|---|---|
| `path` | the same relative path |
| `path+size` | the same relative path and size *(twincheck default)* |
| `name+size` | the same file name and size, in any folder |
| `path+hash` | the same relative path and content |
| `hash` | the same content, anywhere; catches renames and moves *(dupekill default)* |
| `smart` | the same path and size, or else the same content anywhere *(twincheck only)* |
| `pixel` | identical decoded pixels, whatever the format, encoder or metadata (JPEG, PNG, GIF, WebP, BMP, TIFF, HEIC) |
| `perceptual` | visually similar images (resized, recompressed) within `--threshold` bits (0–64, default 5) |

Content matching only reads what it must. A **size pre-filter** comes first: only files whose size appears on both sides are hashed. `pixel` uses the equivalent **dimension pre-filter**.
  * **`--partial-hash`** (`hash`, `path+hash`, `smart`): hashes three 1 MB segments (start, middle, end) first. Files under 3 MB are hashed in full. Every partial match is then verified with a full hash.
  * **`--unsafe`**: with `--partial-hash`, skips that verification. This carries a near-zero false-positive risk for photos and videos, and is not recommended for arbitrary files.
  * **`--case-sensitive`**: path and name comparison is case-insensitive by default.
  * **`--workers`**: number of concurrent readers (default 32). Lower it for spinning disks.

Scanning never follows symlinks or junctions and never opens special files. Unreadable directories and files that cannot be hashed are listed as **problems** and set exit status 2. They are never silently dropped.

### 2\. `twincheck` (alias `compare`)

Compares two directory trees and lists the files of each tree that have no counterpart in the other. Read-only.

  * **`-a`, `-b`**: the two trees.
  * **`--match`**: see above. `-H` is shorthand for `--match smart`.
  * **`--show`**: `all` *(default)*, `only-a` or `only-b`.

The old `--hash-mode off|smart|strict` and `--mode missing_a|missing_b` flags still work, with a deprecation notice.

### 3\. `dupekill` (alias `dedupe`)

Deletes duplicate files, or moves them away with `--move-to`.

  * **Reference + cleanup**: files in `--cleanup` (repeatable) that duplicate a file in `--reference` are removed. The reference tree is never modified.
  * **Single tree**: with `--cleanup` alone, duplicates within that tree are removed, and the alphabetically first path of each group is kept.

The old `--mode` and `--ignore-case` flags still work, with a deprecation notice. Use `--match` and `--case-sensitive` instead.

**Safety:**
  * The plan is always shown first.
  * Nothing changes without a `y` at the single prompt, or `--yes`. Without a terminal and without `--yes`, the run is a dry run. `--dry-run` forces one.
  * Overlapping reference, cleanup and `--move-to` folders are refused.
  * Immediately before each removal, the file is re-checked: it must still exist, be unchanged since the scan, and not be the reference itself (for example a hard link).
  * `--move-to` keeps relative paths (`<move-to>/<cleanup folder name>/<path>`) and never overwrites. Across volumes it copies the file, verifies the copy's hash, and only then removes the original.
  * Afterwards, only directories emptied by this run are removed, never the tree root. `--keep-empty-dirs` keeps them too.

### 4\. `cachewhack`

Finds cache folders of browsers, editors and package managers and deletes them, or with `--empty` empties them. It takes no path: it searches only fixed locations for the current OS.

  * **Locations:** Windows: `%LOCALAPPDATA%` (top level only), `%WINDIR%\Temp`, and the pip, npm, JetBrains, Teams, Chrome, Edge, VS Code and Adobe folders. macOS: `/Library/Caches/Adobe` and `~/Library/Caches`. Linux: `/tmp`, `/var/tmp` and `~/.cache`.
  * **Matching:** a folder counts as a cache when its name matches a pattern such as `*cache*`, `gpucache`, `npm-cache`, `go-build` or `pip`. `Package Cache` and `SLStore` are never touched. `ds cachewhack --help` lists every location and pattern.
  * **Safety:** the list and total size are always shown first, with the same prompt, `--yes` and `--dry-run` rules as `dupekill`. Folders in use, such as a running browser's cache, fail to delete and are reported. Close those programs first.

-----

## 💻 Installation

### Run with uvx (no install)

```bash
uvx data-symmetry twincheck -a /backup -b /live
uvx --from data-symmetry ds dupekill --cleanup /photos --dry-run   # same binary, as `ds`
uv tool install data-symmetry                                      # keep `ds` on PATH
```

The PyPI wheels hold the native Go binary for Linux, macOS and Windows on x86-64 and ARM64. Python is only used to fetch them.
### Claude Code skill

So that Claude knows the tool and uses it safely (dry run first, `--yes` only after approval), install the bundled skill:

```
/plugin install data-symmetry --marketplace bryanbarcelona/data-symmetry
```

On older Claude Code versions: `/plugin marketplace add bryanbarcelona/data-symmetry`, then `/plugin install data-symmetry@data-symmetry`.

### Pre-built binaries

Download the latest release for your OS and architecture from the [Releases page](https://github.com/bryanbarcelona/data-symmetry/releases). Extract and place `ds` (or `ds.exe` on Windows) somewhere on your `PATH`.

### From source

Requires Go 1.25+.

```bash
go install github.com/bryanbarcelona/data-symmetry/cmd/ds@latest
```

The binary will be installed as `ds` in your `$GOPATH/bin`. Make sure that directory is on your `PATH`.

-----

## 🚀 Usage

The main command is `ds`, followed by the desired sub-command.

### `ds junksweep` Examples

```bash
# List junk files without deleting anything
ds junksweep --dir /path/to/my-photo-archive --dry-run

# List them, then delete after one confirmation
ds junksweep -d /path/to/my-photo-archive

# Save the list to a file
ds junksweep -d /path/to/my-photo-archive --dry-run -o junk_files.txt
```

### `ds twincheck` Examples

```bash
# Fast comparison: path + size only (no hashing)
ds twincheck -a /drive/a -b /drive/b

# Smart: path + size, then content for whatever did not match by path
ds twincheck -a /backup/data -b /live/data -H

# Content anywhere: catches renames and moves
ds twincheck -a /master/disk -b /clone/disk --match hash -o report.txt

# Only what the new phone is missing, as JSON
ds compare -a /photos/old-phone -b /photos/new-phone --match hash --partial-hash --show only-a --json
```

### `ds dupekill` Examples

```bash
# Preview: which files in /cleanup/ duplicate (by content) a file in /reference/
ds dupekill --reference /path/to/reference --cleanup /path/to/cleanup --dry-run

# Delete them (prompts once)
ds dupekill --reference /path/to/reference --cleanup /path/to/cleanup

# Use multiple cleanup directories
ds dupekill --reference /master/photos --cleanup /photos/unsorted --cleanup /photos/old

# Single-tree dedupe: remove duplicates within one folder (keeps alphabetically first)
ds dupekill --cleanup /path/to/folder

# Fast mode for large media libraries: partial hash + size pre-filter + full verify
ds dupekill --reference /old-phone --cleanup /new-phone --partial-hash

# Fastest mode for trusted sources (e.g. verifying a phone transfer):
# skips full-hash verify, safe for photos/videos
ds dupekill --reference /old-phone --cleanup /new-phone --partial-hash --unsafe

# Match by file name + size instead of content (useful when content is guaranteed identical)
ds dupekill --reference /master --cleanup /incoming --match name+size

# Move duplicates to a folder instead of deleting them (keeps relative paths)
ds dupekill --reference /master --cleanup /archive --move-to /trash/dupes

# Match images by actual pixel content, ignoring metadata/format/re-encoding
ds dupekill --reference /master/photos --cleanup /downloads --match pixel

# Match resized or recompressed copies of photos (lower --threshold is stricter)
ds dupekill --reference /master/photos --cleanup /downloaded --match perceptual --threshold 4
```

### Scripts and AI agents

Every command behaves the same way without a terminal:

  * **Output:** the report goes to stdout (or `--out`). Status lines, progress bars and prompts go to stderr, and only when it is a terminal. Without one, stderr carries only errors and deprecation notices.
  * **`--json`:** the report as one JSON object, compact unless it is printed to a terminal. Empty optional fields are omitted. Each command's `--help` lists its fields. Every report includes `problems` (anything unreadable). The commands that delete also include the plan, `applied`, `not_applied_reason` and, once applied, per-item `results` (done, `skipped` with reasons, `failed`).
  * **Deleting:** without a terminal, nothing is deleted unless `--yes` is given; the plan is reported instead. Recommended agent flow: run with `--dry-run --json`, review the plan, then repeat with `--yes --json`.
  * **Exit status:**
    * `0`: success (for `twincheck`, the trees match).
    * `1`: `twincheck` found differences.
    * `2`: error, problems while scanning, or failed operations.

### `ds cachewhack` Examples

```bash
# See what would be deleted and how much space it frees
ds cachewhack --dry-run

# Delete the cache folders (prompts once)
ds cachewhack

# Empty them instead, keeping the folders themselves
ds cachewhack --empty
```

The old `--force` flag is no longer needed. It still works and prints a deprecation notice, since the plan is now always followed by a prompt.

For full flag details on any command:

```bash
ds <command> --help
```

-----

## 🤝 Contributing

Contributions are welcome\! Please feel free to open an issue or submit a pull request.

-----

## 📄 License

This project is licensed under the **MIT License**.

---

## 🤖 AI Usage Declaration

Congratulations! You've officially found the part of this README that is legally obligated to tell you: yes, a robot helped write this.

Every word has been personally vetted by me, your fearless human editor, in between existential debates with my In-N-Out burger. The robot did the typing, sure, but the seasoning? That's all human. So rest easy: this README is 100% human-approved, slightly onion-scented, and may cause sudden urges to visit fast-food joints.

---

© 2025 Bryan Barcelona. All rights reserved.
