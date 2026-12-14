#!/usr/bin/env python3
# Documentation gate: prose rules, chapter status lines, ADR index coverage, and
# relative link resolution. Runs in CI and from `just check`.
#
# Usage: scripts/docs-check.sh

import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
errors: list[str] = []


def tracked_markdown() -> list[Path]:
    out = subprocess.check_output(
        ["git", "-C", str(ROOT), "ls-files", "*.md"], text=True
    )
    return [ROOT / line for line in out.splitlines() if line]


def check_prose(paths: list[Path]) -> None:
    for path in paths:
        for lineno, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            if "—" in line:
                rel = path.relative_to(ROOT)
                errors.append(f"{rel}:{lineno}: em-dash (use a comma, semicolon, or period)")


def check_status(paths: list[Path]) -> None:
    pattern = re.compile(r"^\*\*Status:\*\* (authoritative|seed|stub)$", re.M)
    for path in paths:
        if path.parent.name != "architecture":
            continue
        if not pattern.search(path.read_text(encoding="utf-8")):
            rel = path.relative_to(ROOT)
            errors.append(f"{rel}: missing or invalid '**Status:**' line")


def check_adr_index(paths: list[Path]) -> None:
    index = ROOT / "docs/architecture/09_architecture_decisions.md"
    if not index.exists():
        errors.append("docs/architecture/09_architecture_decisions.md is missing")
        return
    text = index.read_text(encoding="utf-8")
    for path in sorted((ROOT / "docs/decisions").glob("[0-9][0-9][0-9][0-9]-*.md")):
        if path.name.startswith("0000-"):
            continue
        if f"../decisions/{path.name}" not in text:
            rel = path.relative_to(ROOT)
            errors.append(f"{rel}: not linked from chapter 09")


LINK = re.compile(r"!?\[[^\]]*\]\(([^)]+)\)")
SCHEME = re.compile(r"^[a-z][a-z0-9+.-]*:", re.I)


def check_links(paths: list[Path]) -> None:
    for path in paths:
        rel = path.relative_to(ROOT)
        for lineno, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            for raw in LINK.findall(line):
                target = raw.strip()
                if target.startswith("<") and target.endswith(">"):
                    target = target[1:-1]
                target = target.split()[0] if target else ""
                if not target or target.startswith("#") or SCHEME.match(target):
                    continue
                target = target.split("#", 1)[0]
                if not target:
                    continue
                resolved = (path.parent / target).resolve()
                if not resolved.exists():
                    errors.append(f"{rel}:{lineno}: broken link {target!r}")


def main() -> int:
    paths = tracked_markdown()
    check_prose(paths)
    check_status(paths)
    check_adr_index(paths)
    check_links(paths)
    if errors:
        print("docs-check: problems found", file=sys.stderr)
        for err in errors:
            print(f"  {err}", file=sys.stderr)
        return 1
    print(f"docs-check: {len(paths)} tracked Markdown files clean")
    return 0


if __name__ == "__main__":
    sys.exit(main())
