"""Reject stale proposals on the actual merge tree. No token or branch writes."""
import os
from pathlib import Path
import re
import subprocess
import sys


def git(*args):
    return subprocess.check_output(["git", *args], text=True).rstrip("\n")


def changed(start, end):
    return set(filter(None, git("diff", "--no-renames", "--name-only", "-z", start, end).split("\0")))


def require_commit(value):
    if not re.fullmatch("[0-9a-f]{40}", value) or git("cat-file", "-t", value) != "commit":
        raise ValueError("Missing event commit")


def knowledge(paths):
    return {p for p in paths if p.startswith("knowledge/") or
            Path(p).name in ("SKILL.md", "SCENARIO.md")}


def check(base, candidate, head="", branch=""):
    for rev in (base, candidate):
        require_commit(rev)
    if git("rev-parse", "HEAD") != candidate or git("merge-base", base, candidate) != base:
        raise ValueError("Unexpected merge snapshot")
    delta = changed(base, candidate)
    if not delta:
        raise ValueError("No net change; confirm duplicate and close after review")
    if not head:
        # A queue snapshot can contain several parents. Assess the full tree in CI.
        return
    require_commit(head)
    if git("show", "-s", "--format=%P", candidate).split() != [base, head]:
        raise ValueError("Candidate parents do not match the PR event")
    fork = git("merge-base", base, head)
    incoming = knowledge(changed(fork, head))
    if not incoming:
        return
    if not incoming & delta:
        raise ValueError("Knowledge portion is redundant; review the remaining changes")
    start = fork
    auto = re.fullmatch(r"knowledge/auto-([a-f0-9]{40})", branch)
    if auto:
        # A branch refresh must not erase the bot's original evidence boundary.
        start = auto.group(1)
        require_commit(start)
        if git("merge-base", base, start) != start:
            raise ValueError("Original evidence is no longer on main")
    upstream = changed(start, base)
    if incoming & upstream:
        raise ValueError("Same knowledge changed on main; regenerate the proposal")
    if any(p.endswith(".go") or p in ("go.mod", "go.sum") for p in upstream) or knowledge(upstream):
        raise ValueError("Knowledge or Go implementation advanced; refresh evidence against main")


if __name__ == "__main__":
    try:
        if os.environ["GITHUB_EVENT_NAME"] == "pull_request" and not os.getenv("PR_HEAD"):
            raise ValueError("Missing PR head")
        check(os.environ["BASE"], os.environ["GITHUB_SHA"], os.getenv("PR_HEAD", ""),
              os.getenv("HEAD_BRANCH", ""))
    except (ValueError, subprocess.CalledProcessError) as error:
        print("::error::Knowledge merge blocked. Recheck the current base and proposal.")
        print(error, file=sys.stderr)
        sys.exit(1)
