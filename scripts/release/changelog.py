"""Build the changelogs and GitHub Release notes from published versions."""

import argparse
from collections import defaultdict
import html
import json
import os
from pathlib import Path
import re
import subprocess


ROOT = Path(__file__).resolve().parents[2]
VERSION = re.compile(r"v[0-9]+\.[0-9]+\.[0-9]+")
CONVENTIONAL = re.compile(r"^([a-z]+)(?:\([^)]+\))?(!)?:\s+")
SYNC_COMMIT = "docs(changelog): 更新版本日志"
START = "<!-- cups-web-changelog:start -->"
END = "<!-- cups-web-changelog:end -->"

CATEGORIES = {
    "breaking": ("破坏性变更", "Breaking changes"),
    "feat": ("新功能", "Features"),
    "fix": ("问题修复", "Fixes"),
    "perf": ("性能改进", "Performance"),
    "docs": ("文档", "Documentation"),
    "maintenance": ("维护", "Maintenance"),
    "other": ("其他变更", "Other changes"),
}
MAINTENANCE_TYPES = {"build", "chore", "ci", "refactor", "revert", "style", "test"}


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT, encoding="utf-8").rstrip("\n")


def is_ancestor(base, target):
    result = subprocess.run(["git", "merge-base", "--is-ancestor", base, target], cwd=ROOT)
    if result.returncode > 1:
        result.check_returncode()
    return result.returncode == 0


def version_key(tag):
    return tuple(map(int, tag[1:].split(".")))


def list_releases(repository, release_data):
    if release_data:
        releases = json.loads(release_data.read_text(encoding="utf-8"))
    else:
        pages = json.loads(subprocess.check_output([
            "gh", "api", "--paginate", "--slurp", f"repos/{repository}/releases?per_page=100",
        ], encoding="utf-8"))
        releases = [release for page in pages for release in page]
    return {
        release["tag_name"]: release for release in releases
        if VERSION.fullmatch(release["tag_name"]) and release["published_at"]
        and not release["prerelease"] and not release["draft"]
    }


def markdown_text(value):
    return re.sub(r"([\\`*_\[\]~])", r"\\\1", html.escape(value, quote=False))


def commits_by_category(revision, github):
    changes = defaultdict(list)
    log = git("log", "--no-merges", "--encoding=UTF-8", "--format=%H%x00%s%x00%b%x00", revision, "--")
    fields = iter(log.split("\0"))
    for sha, subject, body in zip(fields, fields, fields):
        sha = sha.strip()
        if subject == SYNC_COMMIT:
            continue
        match = CONVENTIONAL.match(subject)
        kind = match[1] if match else "other"
        if (match and match[2]) or re.search(r"^BREAKING[ -]CHANGE:", body, re.MULTILINE):
            kind = "breaking"
        elif kind in MAINTENANCE_TYPES:
            kind = "maintenance"
        elif kind not in CATEGORIES:
            kind = "other"
        changes[kind].append(f"- {markdown_text(subject)} ([`{sha[:7]}`]({github}/commit/{sha}))")
    return changes


def render_changes(tag, previous, revision, changes, summary, github, language):
    parts = []
    if summary:
        parts.extend(summary if language is None else [summary[language]])
    if previous and revision:
        label = ("比较版本", "Compare versions")
        text = " / ".join(label) if language is None else label[language]
        parts.append(f"[{text} · {previous}…{tag}]({github}/compare/{previous}...{tag})")
    for kind, labels in CATEGORIES.items():
        if kind in changes:
            title = " / ".join(labels) if language is None else labels[language]
            parts.append(f"### {title}\n\n" + "\n".join(changes[kind]))
    if not changes and not summary:
        if not revision:
            message = (
                f"与 [{previous}]({github}/releases/tag/{previous}) 使用同一提交。",
                f"Uses the same commit as [{previous}]({github}/releases/tag/{previous}).",
            )
        else:
            message = ("本版本没有需要列出的提交。", "This version has no commits to list.")
        parts.append(" ".join(message) if language is None else message[language])
    return "\n\n".join(parts)


def changelog_entry(tag, span, summaries, github, languages):
    previous, revision = span
    commits = commits_by_category(revision, github) if revision else {}
    return [render_changes(tag, previous, revision, commits, summaries.get(tag), github, language)
            for language in languages]


def release_ranges(tags):
    previous = []
    ranges = {}
    for tag in sorted(tags, key=version_key):
        sha = git("rev-parse", "--verify", f"refs/tags/{tag}^{{commit}}")
        for base, base_sha in reversed(previous):
            # A version on a different release branch cannot bound this tag's changes.
            if is_ancestor(base_sha, sha):
                ranges[tag] = (base, f"{base_sha}..{sha}" if base_sha != sha else None)
                break
        else:
            ranges[tag] = (None, sha)
        previous.append((tag, sha))
    return ranges


def with_release_notes(body, changes):
    section = f"{START}\n## 更新记录 / Changelog\n\n{changes}\n{END}"
    if START not in body and END not in body:
        return f"{body}\n\n{section}" if body else section
    if body.count(START) != 1 or body.count(END) != 1 or body.index(START) > body.index(END):
        raise ValueError("GitHub Release contains invalid changelog markers")
    return body[:body.index(START)] + section + body[body.index(END) + len(END):]


def write_changelogs(releases, changes, github):
    headers = (
        "# 版本日志\n\n简体中文 · [English](CHANGELOG.en.md)\n\n"
        "这里记录已发布的正式版本。提交标题保留原文。",
        "# Changelog\n\n[简体中文](CHANGELOG.md) · English\n\n"
        "This page covers published stable versions. Commit subjects appear in their original language.",
    )
    for language, filename in enumerate(("CHANGELOG.md", "CHANGELOG.en.md")):
        sections = [headers[language]]
        for tag in sorted(releases, key=version_key, reverse=True):
            date = releases[tag]["published_at"][:10]
            link = f"[{tag}]({github}/releases/tag/{tag})"
            sections.append(f"## {link}\n\n{date}\n\n{changes[tag][language]}")
        (ROOT / filename).write_text("\n\n".join(sections) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repository", default=os.getenv("GITHUB_REPOSITORY", "hanxi/cups-web"))
    parser.add_argument("--release-data", type=Path, help="Read a JSON array from the Release API")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--notes-for", metavar="TAG", help="Print notes for a new Release")
    mode.add_argument("--update-releases", action="store_true", help="Also update existing GitHub Releases")
    parser.add_argument("--require-tag", help="Fail if this published stable Release is missing")
    args = parser.parse_args()
    if args.release_data and args.update_releases:
        parser.error("--update-releases requires live Release data")
    if args.notes_for and not VERSION.fullmatch(args.notes_for):
        parser.error("--notes-for requires a vX.Y.Z tag")

    repository = args.repository
    github = f"https://github.com/{repository}"
    releases = list_releases(repository, args.release_data)
    summaries = json.loads(Path(__file__).with_name("history.json").read_text(encoding="utf-8"))
    if args.notes_for:
        tag = args.notes_for
        if tag not in releases:
            ranges = release_ranges({*releases, tag})
            (changes,) = changelog_entry(tag, ranges[tag], summaries, github, (None,))
            print(with_release_notes("", changes), end="")
        return

    if not releases:
        parser.error("No published stable releases found")
    if args.require_tag and args.require_tag not in releases:
        parser.error(f"Published stable release {args.require_tag} was not found")
    ranges = release_ranges(releases)
    changes = {
        tag: changelog_entry(tag, span, summaries, github, (0, 1, None))
        for tag, span in ranges.items()
    }
    write_changelogs(releases, changes, github)
    if args.update_releases:
        for tag, release in releases.items():
            body = release["body"] or ""
            updated = with_release_notes(body, changes[tag][2])
            if updated != body:
                subprocess.run([
                    "gh", "api", "--method", "PATCH",
                    f"repos/{repository}/releases/{release['id']}", "--input", "-",
                ], input=json.dumps({"body": updated}), encoding="utf-8",
                    stdout=subprocess.DEVNULL, check=True)
                print(f"Updated GitHub Release {tag}", flush=True)


if __name__ == "__main__":
    main()
