#!/usr/bin/env bash
# Publishes docs/*.md to this repository's GitHub wiki.
#
#   ./scripts/publish-wiki.sh            # uses the "origin" remote
#
# The wiki is a separate git repository (<repo>.wiki.git). GitHub creates it when the
# first page is saved in the web UI, and wikis on PRIVATE repositories need a paid plan
# (GitHub Pro/Team/Enterprise). Authentication uses the GitHub CLI (`gh auth login`).
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
origin="$(git -C "$root" remote get-url origin)"
slug="$(echo "$origin" | sed -E 's#(git@github.com:|https://github.com/)##; s#\.git$##')"
wiki="https://github.com/${slug}.wiki.git"

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
gitc=(git -c "credential.helper=!gh auth git-credential")

echo "==> Cloning $wiki"
if ! "${gitc[@]}" clone --quiet "$wiki" "$tmp/wiki" 2>/dev/null; then
  cat >&2 <<MSG
Could not clone the wiki.
 - Open https://github.com/${slug}/wiki and save a first page once (this creates the wiki repository), then re-run.
 - Wikis on private repositories need a paid GitHub plan; on a free plan make the repository public or use docs/ as is.
MSG
  exit 1
fi

# mirror docs/ exactly (pages removed from docs/ disappear from the wiki)
find "$tmp/wiki" -maxdepth 1 -type f -name '*.md' -delete
cp "$root"/docs/*.md "$tmp/wiki/"

cd "$tmp/wiki"
git add -A
if git diff --cached --quiet; then echo "==> Wiki already up to date"; exit 0; fi
git -c user.name="${GIT_AUTHOR_NAME:-$(git -C "$root" config user.name)}" \
    -c user.email="${GIT_AUTHOR_EMAIL:-$(git -C "$root" config user.email)}" \
    commit --quiet -m "Update documentation from docs/ ($(git -C "$root" rev-parse --short HEAD))"
"${gitc[@]}" push --quiet origin HEAD
echo "==> Published $(ls "$root"/docs/*.md | wc -l) pages to https://github.com/${slug}/wiki"
