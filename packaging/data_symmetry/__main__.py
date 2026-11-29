"""Run the bundled ``ds`` binary.

The wheel installs ``ds`` as a native script next to this package's console
script, so ``uvx --from data-symmetry ds`` runs it directly. This module backs
the ``data-symmetry`` command (``uvx data-symmetry``) and ``python -m
data_symmetry`` by locating that binary and handing over to it.
"""

from __future__ import annotations

import os
import subprocess
import sys
import sysconfig


def find_ds() -> str:
    """Return the path of the installed ``ds`` binary."""
    exe = "ds.exe" if sys.platform == "win32" else "ds"
    dirs = [sysconfig.get_path("scripts"), os.path.dirname(sys.executable)]
    user_scheme = "nt_user" if os.name == "nt" else "posix_user"
    if user_scheme in sysconfig.get_scheme_names():
        dirs.append(sysconfig.get_path("scripts", user_scheme))
    for d in dirs:
        candidate = os.path.join(d, exe)
        if os.path.isfile(candidate):
            return candidate
    raise FileNotFoundError(f"{exe} not found in: {', '.join(dirs)}")


def main() -> None:
    """Replace this process with ``ds`` (or wait for it on Windows)."""
    ds = find_ds()
    args = [ds, *sys.argv[1:]]
    if sys.platform != "win32":
        os.execv(ds, args)
    proc = subprocess.Popen(args)
    while True:
        try:
            sys.exit(proc.wait())
        except KeyboardInterrupt:
            continue  # ds receives Ctrl+C itself and decides how to exit


if __name__ == "__main__":
    main()
