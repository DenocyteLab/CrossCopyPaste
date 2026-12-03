"""Turns compiler and test errors in a build log into GitHub annotations, so
they can be read without the log (which needs signing in): rustc's, Slint's,
and panics in tests. Usage: python3 scripts/ci-annotate.py build.log clients/windows"""
import re
import sys

log, root = sys.argv[1], sys.argv[2].rstrip("/")
# BuildKit prefixes each line with "#<step> <seconds> ".
lines = [re.sub(r"^#\d+ [\d.]+ ", "", l) for l in open(log, errors="replace").read().splitlines()]
found = []


def add(path, line, col, message):
    path = re.sub(r"^/src/", "", path)
    note = f"::error file={root}/{path},line={line}" + (f",col={col}" if col else "") + f"::{message.strip()}"
    if note not in found:
        found.append(note)


for i, l in enumerate(lines):
    m = re.match(r"^\s*(error(?:\[E\d+\])?: .*)$", l)
    if m:
        for nxt in lines[i + 1 : i + 6]:
            loc = re.match(r"^\s*--> (\S+?):(\d+):(\d+)", nxt)
            if loc:
                add(loc[1], loc[2], loc[3], m[1])
                break
    m = re.search(r"((?:/src/)?ui/[\w./-]+\.slint):(\d+):(\d+): (?:error: )?(.*)", l)
    if m:
        add(m[1], m[2], m[3], m[4])
    m = re.search(r"panicked at (src/[^:]+):(\d+):(\d+):", l)
    if m:
        add(m[1], m[2], m[3], "test panicked: " + (lines[i + 1] if i + 1 < len(lines) else ""))
    m = re.match(r"^test (\S+) \.\.\. FAILED", l)
    if m:
        found.append(f"::error::test {m[1]} failed")

print("\n".join(found[:40]) or "::error::the build failed; no compiler error was recognised in its log")
