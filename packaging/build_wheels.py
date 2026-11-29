# /// script
# requires-python = ">=3.10"
# dependencies = []
# ///
"""Build platform wheels that carry the Go ``ds`` binary, for ``uvx`` and pip.

Each wheel holds one cross-compiled binary as a script
(``data_symmetry-<v>.data/scripts/ds``) plus a small launcher package, so

    uvx data-symmetry twincheck -a A -b B
    uvx --from data-symmetry ds dupekill --cleanup C --dry-run

both work without Go or any Python dependency on the target machine.

Usage:
    uv run packaging/build_wheels.py [--version 0.8.0] [--target linux/amd64 ...]

The version comes from the release tag on HEAD (the single source of truth)
unless --version is given, e.g. a dev version for CI smoke tests.
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import os
import shutil
import subprocess
import sys
import tempfile
import zipfile
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
LAUNCHER = Path(__file__).resolve().parent / "data_symmetry"
NAME = "data-symmetry"
DIST_NAME = "data_symmetry"
MODULE = "github.com/bryanbarcelona/data-symmetry"
ZIP_DATE = (1980, 1, 1, 0, 0, 0)  # fixed timestamps: reproducible wheels


@dataclass(frozen=True)
class Target:
    goos: str
    goarch: str
    platforms: tuple[str, ...]

    @property
    def exe(self) -> str:
        return "ds.exe" if self.goos == "windows" else "ds"

    @property
    def key(self) -> str:
        return f"{self.goos}/{self.goarch}"


# Go 1.25 needs macOS 12+. Linux binaries are static (CGO_ENABLED=0 and the
# nodynamic tag), so one wheel serves glibc and musl distributions.
TARGETS = (
    Target(
        "linux",
        "amd64",
        ("manylinux_2_17_x86_64", "manylinux2014_x86_64", "musllinux_1_1_x86_64"),
    ),
    Target(
        "linux",
        "arm64",
        ("manylinux_2_17_aarch64", "manylinux2014_aarch64", "musllinux_1_1_aarch64"),
    ),
    Target("darwin", "amd64", ("macosx_12_0_x86_64",)),
    Target("darwin", "arm64", ("macosx_12_0_arm64",)),
    Target("windows", "amd64", ("win_amd64",)),
    Target("windows", "arm64", ("win_arm64",)),
)

SUMMARY = "Compare, deduplicate and tidy huge file trees (Go binary, runs via uvx)"

DESCRIPTION = """\
# Data-Symmetry (`ds`)

A fast, concurrent command-line tool for file trees:

- `twincheck` (alias `compare`): read-only diff of two trees by path, size,
  content hash, decoded pixels or perceptual similarity.
- `dupekill` (alias `dedupe`): delete or move duplicates, with a dry run,
  a single confirmation, and re-checks before every removal.
- `junksweep`, `cachewhack`: find temp/junk files and cache folders.

Run without installing:

```
uvx data-symmetry twincheck -a /backup -b /live --json
uvx data-symmetry dupekill --reference /master --cleanup /incoming --dry-run
```

`--json` gives machine-readable reports on stdout; status goes to stderr.
Exit codes: 0 success/identical, 1 differences (twincheck), 2 error.

Source and documentation: https://github.com/bryanbarcelona/data-symmetry
"""


def tag_version() -> str:
    """Return the version of the release tag on HEAD (the single source)."""
    result = subprocess.run(
        ["git", "describe", "--tags", "--exact-match", "--match", "v[0-9]*"],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        sys.exit("HEAD has no release tag (vX.Y.Z); pass --version for a dev build")
    return result.stdout.strip()


def go_build(target: Target, version: str, out: Path) -> None:
    env = {
        **os.environ,
        "CGO_ENABLED": "0",
        "GOOS": target.goos,
        "GOARCH": target.goarch,
    }
    ldflags = f"-s -w -X {MODULE}/internal/build.Version={version}"
    cmd = [
        "go",
        "build",
        "-trimpath",
        "-tags",
        "nodynamic",
        "-ldflags",
        ldflags,
        "-o",
        str(out),
        "./cmd/ds",
    ]
    subprocess.run(cmd, cwd=ROOT, env=env, check=True)


def record_hash(data: bytes) -> str:
    digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=")
    return "sha256=" + digest.decode()


def metadata(version: str) -> str:
    return (
        "Metadata-Version: 2.4\n"
        f"Name: {NAME}\n"
        f"Version: {version}\n"
        f"Summary: {SUMMARY}\n"
        "Home-page: https://github.com/bryanbarcelona/data-symmetry\n"
        "License-Expression: MIT\n"
        "License-File: LICENSE\n"
        "Requires-Python: >=3.8\n"
        "Classifier: Environment :: Console\n"
        "Classifier: Operating System :: OS Independent\n"
        "Classifier: Topic :: System :: Filesystems\n"
        "Classifier: Topic :: Utilities\n"
        "Project-URL: Source, https://github.com/bryanbarcelona/data-symmetry\n"
        "Description-Content-Type: text/markdown\n"
        "\n" + DESCRIPTION
    )


def write_wheel(target: Target, version: str, binary: Path, out_dir: Path) -> Path:
    tag = "py3-none-" + ".".join(target.platforms)
    wheel = out_dir / f"{DIST_NAME}-{version}-{tag}.whl"
    dist_info = f"{DIST_NAME}-{version}.dist-info"
    data = f"{DIST_NAME}-{version}.data"

    wheel_meta = (
        "Wheel-Version: 1.0\n"
        "Generator: data-symmetry build_wheels.py\n"
        "Root-Is-Purelib: false\n"
    )
    wheel_meta += "".join(f"Tag: py3-none-{p}\n" for p in target.platforms)

    entries: list[tuple[str, bytes, int]] = []  # (archive path, content, unix mode)
    for src in sorted(LAUNCHER.glob("*.py")):
        entries.append((f"{DIST_NAME}/{src.name}", src.read_bytes(), 0o644))
    entries.append((f"{data}/scripts/{target.exe}", binary.read_bytes(), 0o755))
    entries.append((f"{dist_info}/METADATA", metadata(version).encode(), 0o644))
    entries.append((f"{dist_info}/WHEEL", wheel_meta.encode(), 0o644))
    entries.append(
        (
            f"{dist_info}/entry_points.txt",
            b"[console_scripts]\ndata-symmetry = data_symmetry.__main__:main\n",
            0o644,
        )
    )
    entries.append(
        (f"{dist_info}/licenses/LICENSE", (ROOT / "LICENSE").read_bytes(), 0o644)
    )

    record = "".join(
        f"{path},{record_hash(content)},{len(content)}\n"
        for path, content, _ in entries
    )
    record += f"{dist_info}/RECORD,,\n"
    entries.append((f"{dist_info}/RECORD", record.encode(), 0o644))

    with zipfile.ZipFile(wheel, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        for path, content, mode in entries:
            info = zipfile.ZipInfo(path, date_time=ZIP_DATE)
            info.external_attr = (0o100000 | mode) << 16  # regular file + permissions
            info.compress_type = zipfile.ZIP_DEFLATED
            zf.writestr(info, content)
    return wheel


def main() -> None:
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument(
        "--version", help="package version (default: the release tag on HEAD)"
    )
    parser.add_argument(
        "--out", type=Path, default=ROOT / "dist" / "wheels", help="output directory"
    )
    parser.add_argument(
        "--target",
        action="append",
        choices=[t.key for t in TARGETS],
        help="GOOS/GOARCH to build (repeatable; default: all)",
    )
    args = parser.parse_args()

    version = (args.version or tag_version()).removeprefix("v")
    targets = [t for t in TARGETS if not args.target or t.key in args.target]
    args.out.mkdir(parents=True, exist_ok=True)

    tmp = Path(tempfile.mkdtemp(prefix="ds-wheels-"))
    try:
        for target in targets:
            binary = tmp / target.key.replace("/", "-") / target.exe
            go_build(target, version, binary)
            wheel = write_wheel(target, version, binary, args.out)
            print(f"{wheel.name}  ({wheel.stat().st_size / 1e6:.1f} MB)")
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    main()
