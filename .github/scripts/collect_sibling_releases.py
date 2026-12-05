#!/usr/bin/env python3
"""Collect build archives from latest sibling GitHub Releases into release-assets."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import posixpath
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

ARCHIVE_SUFFIXES = (
    ".zip",
    ".tar.gz",
    ".tgz",
    ".exe",
    ".msix",
    ".msixbundle",
    ".msi",
    ".deb",
    ".rpm",
    ".appimage",
    ".dmg",
    ".pkg",
)
IGNORED_EXACT = {"sha256sums", "sha256sums.txt"}


class SafeRedirectHandler(urllib.request.HTTPRedirectHandler):
    """Drop Authorization when GitHub API redirects asset downloads to S3/CDN hosts."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        redirected = super().redirect_request(req, fp, code, msg, headers, newurl)
        if redirected is None:
            return None
        parsed_old = urllib.parse.urlparse(req.full_url)
        parsed_new = urllib.parse.urlparse(redirected.full_url)
        if parsed_new.scheme != "https":
            raise urllib.error.URLError(f"refusing non-HTTPS redirect to {parsed_new.scheme}")
        if parsed_old.hostname != parsed_new.hostname:
            redirected.remove_header("Authorization")
        return redirected


def build_opener() -> urllib.request.OpenerDirector:
    return urllib.request.build_opener(SafeRedirectHandler())


def api_headers(token: str, accept: str = "application/vnd.github+json") -> dict[str, str]:
    headers = {
        "Accept": accept,
        "User-Agent": "ShitBotUltra-Release-Bundler",
        "X-GitHub-Api-Version": "2022-11-28",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    return headers


def fetch_json(opener: urllib.request.OpenerDirector, url: str, token: str):
    req = urllib.request.Request(url, headers=api_headers(token))
    with opener.open(req, timeout=30) as resp:
        return json.load(resp)


def safe_asset_name(name: str) -> str | None:
    if not name or "/" in name or "\\" in name or name in {".", ".."}:
        return None
    cleaned = posixpath.basename(name)
    if cleaned != name or ".." in cleaned:
        return None
    return cleaned


def is_wanted_asset(name: str) -> bool:
    lower = name.lower()
    if lower in IGNORED_EXACT:
        return False
    if lower.endswith(".sha256"):
        stem = lower[:-len(".sha256")]
        return any(stem.endswith(ext) for ext in ARCHIVE_SUFFIXES)
    return any(lower.endswith(ext) for ext in ARCHIVE_SUFFIXES)


def resolve_release(
    opener: urllib.request.OpenerDirector,
    repo: str,
    token: str,
    include_prerelease: bool,
) -> dict | None:
    base = f"https://api.github.com/repos/{repo}"
    if not include_prerelease:
        try:
            release = fetch_json(opener, f"{base}/releases/latest", token)
            if isinstance(release, dict) and not release.get("draft"):
                return release
        except urllib.error.HTTPError as err:
            if err.code != 404:
                raise

    releases = fetch_json(opener, f"{base}/releases?per_page=15", token)
    if not isinstance(releases, list):
        return None
    non_drafts = [r for r in releases if isinstance(r, dict) and not r.get("draft")]
    if include_prerelease:
        return non_drafts[0] if non_drafts else None
    for r in non_drafts:
        if not r.get("prerelease"):
            return r
    return None


def download_asset(
    opener: urllib.request.OpenerDirector,
    asset: dict,
    dest: Path,
    token: str,
) -> str:
    url = asset.get("url") or asset.get("browser_download_url")
    if not url or not str(url).startswith("https://"):
        raise ValueError(f"asset {asset.get('name')} has no HTTPS download URL")
    req = urllib.request.Request(url, headers=api_headers(token, accept="application/octet-stream"))
    tmp = dest.with_suffix(dest.suffix + ".part")
    digest = hashlib.sha256()
    try:
        with opener.open(req, timeout=180) as resp, tmp.open("wb") as fh:
            while chunk := resp.read(256 * 1024):
                fh.write(chunk)
                digest.update(chunk)
        actual_sha = digest.hexdigest()
        api_digest = str(asset.get("digest") or "")
        if api_digest.startswith("sha256:"):
            expected_sha = api_digest.removeprefix("sha256:").strip().lower()
            if actual_sha != expected_sha:
                raise ValueError(
                    f"SHA-256 mismatch for {dest.name}: got {actual_sha}, expected {expected_sha}"
                )
        tmp.replace(dest)
        return actual_sha
    finally:
        if tmp.exists():
            tmp.unlink()


def collect_repo(
    opener: urllib.request.OpenerDirector,
    label: str,
    repo: str,
    out_dir: Path,
    token: str,
    include_prerelease: bool,
) -> tuple[str, str, int]:
    try:
        release = resolve_release(opener, repo, token, include_prerelease)
    except Exception as exc:  # noqa: BLE001 - release bundler warns without blocking Core publish
        print(f"::warning::Failed to query {repo} releases: {exc}", file=sys.stderr)
        return "查询失败 / unavailable", f"https://github.com/{repo}/releases", 0

    if release is None:
        print(f"::warning::No matching release found for {repo}", file=sys.stderr)
        return "暂无可用发行版 / none", f"https://github.com/{repo}/releases", 0

    tag = str(release.get("tag_name") or "unknown")
    html_url = str(release.get("html_url") or f"https://github.com/{repo}/releases")
    assets = release.get("assets") or []

    wanted: list[tuple[str, dict]] = []
    for asset in assets:
        if not isinstance(asset, dict):
            continue
        name = safe_asset_name(str(asset.get("name") or ""))
        if name and is_wanted_asset(name):
            wanted.append((name, asset))

    # Download binaries first, then companion .sha256 files; generate missing .sha256 locally.
    binaries = [(n, a) for n, a in wanted if not n.lower().endswith(".sha256")]
    checksums = {n: a for n, a in wanted if n.lower().endswith(".sha256")}

    downloaded_count = 0
    for name, asset in binaries:
        dest = out_dir / name
        if dest.exists():
            print(f"::warning::Skipping {name} from {repo}: file already exists in release-assets", file=sys.stderr)
            continue
        sha = download_asset(opener, asset, dest, token)
        downloaded_count += 1
        sha_name = f"{name}.sha256"
        sha_dest = out_dir / sha_name
        if sha_name in checksums and not sha_dest.exists():
            download_asset(opener, checksums[sha_name], sha_dest, token)
        elif not sha_dest.exists():
            sha_dest.write_text(f"{sha}  {name}\n", encoding="utf-8")

    print(f"Collected {downloaded_count} artifact(s) from {repo} ({tag}) for {label}")
    return tag, html_url, downloaded_count


def main() -> int:
    parser = argparse.ArgumentParser(description="Collect CLI and Desktop release assets for Core.")
    parser.add_argument("--out-dir", required=True)
    parser.add_argument("--notes-path", required=True)
    parser.add_argument("--core-tag", required=True)
    parser.add_argument("--core-repo", default="ShitBot-Team/ShitBotUltra")
    parser.add_argument("--include-prerelease", default="false")
    parser.add_argument("--cli-repo", default="ShitBot-Team/ShitBotUltra-CLI")
    parser.add_argument("--desktop-repo", default="ShitBot-Team/ShitBotUltra-Desktop")
    args = parser.parse_args()

    out_dir = Path(args.out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN") or ""
    include_prerelease = args.include_prerelease.strip().lower() == "true"

    opener = build_opener()
    cli_tag, cli_url, cli_count = collect_repo(
        opener, "CLI", args.cli_repo, out_dir, token, include_prerelease
    )
    desktop_tag, desktop_url, desktop_count = collect_repo(
        opener, "Desktop", args.desktop_repo, out_dir, token, include_prerelease
    )

    notes = [
        "## 包含组件 / Bundled Builds",
        "",
        "| 组件 / Component | 版本 / Version | 附件数 / Files | 发布页 / Release |",
        "| --- | --- | --- | --- |",
        f"| **Core** | `{args.core_tag}` | - | [{args.core_repo}](https://github.com/{args.core_repo}/releases/tag/{args.core_tag}) |",
        f"| **CLI** | `{cli_tag}` | {cli_count} | [{args.cli_repo}]({cli_url}) |",
        f"| **Desktop** | `{desktop_tag}` | {desktop_count} | [{args.desktop_repo}]({desktop_url}) |",
        "",
        "> 完整性校验文件见下方 `SHA256SUMS.txt` 与各压缩包附带的 `.sha256`。",
        "",
    ]
    Path(args.notes_path).write_text("\n".join(notes), encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
