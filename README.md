<p align="center">
  <img src="images/data_symmetry_w_text_animated.gif" alt="Header GIF">
</p>

# Data-Symmetry

A powerful, high-performance command-line utility built in Go for maintaining order and efficiency across your file systems. **Data-Symmetry** (`ds`) provides a suite of concurrent tools for identifying junk, eliminating duplicates, and synchronizing directory trees. Run it without installing via `uvx data-symmetry`. It is built to be used by people and AI agents alike (`--json`, stable exit codes).

-----

## ✨ Features

The tool offers four primary commands, each designed for a specific file management task:

### 1\. `junksweep`

Finds and optionally deletes common temporary and junk files from a specified directory.

  * **Target Files**: Identifies files matching patterns like Office temporary files (`~$$`), generic temporary files (`.tmp`), LibreOffice locks (`.~lock.`), backup copies (`.bak`), and system files like `Thumbs.db` and `.DS_Store`.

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

**Safety:**
  * The plan is always shown first.
  * Nothing changes without a `y` at the single prompt, or `--yes`. Without a terminal and without `--yes`, the run is a dry run. `--dry-run` forces one.
  * Overlapping reference, cleanup and `--move-to` folders are refused.
  * Immediately before each removal, the file is re-checked: it must still exist, be unchanged since the scan, and not be the reference itself (for example a hard link).
  * `--move-to` keeps relative paths (`<move-to>/<cleanup folder name>/<path>`) and never overwrites. Across volumes it copies the file, verifies the copy's hash, and only then removes the original.
  * Afterwards, only directories emptied by this run are removed, never the tree root. `--keep-empty-dirs` keeps them too.

### 4\. `cachewhack`

System-wide cache-folder exterminator. Discovers and safely deletes (or empties) application and OS cache directories, freeing disk space without harming user data.

  * **Auto-Discovery**: Chrome, Edge, VS Code, npm, pip, JetBrains IDEs, Adobe, OS temp folders, etc.
  * **Cross-Platform**: Windows (`%LOCALAPPDATA%`, `%WINDIR%\Temp`), macOS (`~/Library/Caches`), Linux (`/tmp`, `~/.cache`).
  * **Safety First**: Dry-run by default, depth-limited scanning, deny-list protection, interactive confirmation.
  * **Flexible**: `--empty` flag wipes contents while preserving folder structure; concurrent workers for speed.

-----

## 💻 Installation

### Run with uvx (no install)

```bash
uvx data-symmetry twincheck -a /backup -b /live
uvx --from data-symmetry ds dupekill --cleanup /photos --dry-run   # same binary, as `ds`
uv tool install data-symmetry                                      # keep `ds` on PATH
```

The PyPI wheels hold the native Go binary for Linux, macOS and Windows on x86-64 and ARM64. Python is only used to fetch them.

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
# Scan a directory for junk files (dry-run)
ds junksweep --dir /path/to/my-photo-archive

# Scan and save the list to an output file
ds junksweep -d /path/to/my-photo-archive -o junk_files.txt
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

`twincheck` and `dupekill` behave predictably without a terminal:

  * **Output:** the report goes to stdout (or `--out`). Status lines, warnings and prompts go to stderr. Progress bars only appear on a terminal.
  * **`--json`:** a single machine-readable document. It includes `problems` (anything unreadable) and, for `dupekill`, the full plan, `applied` and per-file `results` (`processed`, `skipped` with reasons, `failed`).
  * **`dupekill`:** never prompts without a terminal. It reports the plan and does nothing, unless `--yes` is given. Recommended agent flow: run with `--dry-run --json`, review the plan, then repeat with `--yes --json`.
  * **Exit status:**
    * `0`: success (for `twincheck`, the trees match).
    * `1`: `twincheck` found differences.
    * `2`: error, problems while scanning, or failed operations.

`junksweep` and `cachewhack` only delete after an interactive confirmation. Without a terminal they abort.

### `ds cachewhack` Examples

```bash
# Dry-run: see what would be deleted and how much space is reclaimable
ds cachewhack

# Actually delete the discovered cache folders (prompts for confirmation)
ds cachewhack --force

# Empty folders instead of deleting them (keeps directory structure)
ds cachewhack -f -e
```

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
