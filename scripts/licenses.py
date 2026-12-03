#!/usr/bin/env python3
"""Makes the Credits page's license texts: server/internal/site/static/licenses.txt.

    python3 scripts/licenses.py WINDOWS_LICENSES

Run it when dependencies change. It needs Go (with the modules downloaded),
webui/node_modules, and WINDOWS_LICENSES: the folder from CI's
"windows-licenses" artifact, or from
    docker build -f clients/windows/Dockerfile --target licenses -o DIR .

Identical texts are written once, under everything that uses them. The credits
themselves are listed in server/internal/site/credits.go.
"""

import json
import pathlib
import re
import subprocess
import sys
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parent.parent
OUT = ROOT / "server/internal/site/static/licenses.txt"
NAMES = re.compile(r"(licen[cs]e|copying|notice|unlicense)", re.I)

# What isn't in a package manager: name, then where its license text is.
OTHERS = [
    ("Bouncy Castle (Android)", "https://raw.githubusercontent.com/bcgit/bc-java/main/LICENSE.html"),
    ("Kotlin standard library (Android), Material Symbols (Android)", "https://www.apache.org/licenses/LICENSE-2.0.txt"),
    ("NSIS (the Windows installer)", "https://raw.githubusercontent.com/kichik/nsis/master/COPYING"),
]

texts: dict[str, list[str]] = {}  # license text -> what uses it
missing: list[str] = []


def add(name: str, body: str) -> None:
    body = "\n".join(line.rstrip() for line in body.replace("\r\n", "\n").replace("\f", "").strip("﻿\n ").split("\n"))
    users = texts.setdefault(body, [])
    if name not in users:
        users.append(name)


def add_folder(name: str, folder: pathlib.Path, spdx: str = "") -> None:
    files = [f for f in sorted(folder.iterdir()) if f.is_file() and NAMES.search(f.name)] if folder.is_dir() else []
    # Offered under several licenses: the MIT text is enough.
    if re.search(r"\bMIT\b", spdx) and " OR " in spdx.upper().replace("/", " OR ") and " AND " not in spdx.upper():
        mit = [f for f in files if "mit" in f.name.lower()]
        files = mit or files
    # Slint: the one we use it under.
    if "Slint-Royalty-free" in spdx:
        files = sorted(folder.glob("GPL-3.0*")) if folder.is_dir() else []
    if not files:
        missing.append(f"{name} ({spdx})" if spdx else name)
    for f in files:
        add(name, f.read_text(errors="replace"))


def go_modules() -> None:
    for where, packages in (("server", ["./cmd/ccopy-cloud", "./cmd/ccopy-server"]), ("clients/cli", ["."])):
        out = subprocess.run(["go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}", *packages],
                             cwd=ROOT / where, check=True, capture_output=True, text=True).stdout
        for line in sorted(set(out.split())):
            path, version, folder = line.split("|")
            add_folder(f"{path} {version}", pathlib.Path(folder))
    goroot = subprocess.run(["go", "env", "GOROOT"], check=True, capture_output=True, text=True).stdout.strip()
    add("Go", (pathlib.Path(goroot) / "LICENSE").read_text())


def npm_packages() -> None:
    wanted = list(json.loads((ROOT / "webui/package.json").read_text())["dependencies"])
    seen: set[str] = set()
    while wanted:
        name = wanted.pop()
        folder = ROOT / "webui/node_modules" / name
        if name in seen or not folder.is_dir():
            continue
        seen.add(name)
        info = json.loads((folder / "package.json").read_text())
        wanted += list(info.get("dependencies", {}))
        add_folder(f"{name} {info['version']}", folder, str(info.get("license", "")))


def crates(folder: pathlib.Path) -> None:
    for line in (folder / "crates.txt").read_text().splitlines():
        crate, spdx, _repo = line.split("|", 2)
        name, version = crate.split()[:2]
        add_folder(f"{name} {version} (Windows)", folder / f"{name}-{version.removeprefix('v')}", spdx)


def main() -> None:
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    go_modules()
    npm_packages()
    crates(pathlib.Path(sys.argv[1]))
    for name, url in OTHERS:
        with urllib.request.urlopen(url, timeout=30) as r:
            body = r.read().decode()
        if url.endswith(".html"):
            body = re.sub(r"\n\s*\n+", "\n\n", re.sub(r"<[^>]+>", "", body))
        add(name, body)
    out = ["The licenses of what Cross Copy Paste uses. Who made what: https://crosscopypaste.com/credits"]
    for body, users in sorted(texts.items(), key=lambda kv: kv[1][0].lower()):
        out.append("=" * 78 + "\n" + "\n".join(users) + "\n" + "-" * 78 + "\n\n" + body)
    if missing:
        out.append("=" * 78 + "\nThese name their license, and include no text of their own; the texts above apply.\n" + "-" * 78 + "\n\n" + "\n".join(sorted(missing)))
    OUT.write_text("\n\n\n".join(out) + "\n")
    print(f"{OUT.relative_to(ROOT)}: {len(texts)} texts, {OUT.stat().st_size // 1024} KB; without a text of their own: {missing}")


if __name__ == "__main__":
    main()
