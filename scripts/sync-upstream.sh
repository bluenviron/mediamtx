#!/bin/sh
# Merge the official MediaMTX main branch into the current fork branch for review.
set -eu

cd "$(git rev-parse --show-toplevel)"
if ! git symbolic-ref -q HEAD >/dev/null || [ -n "$(git status --porcelain)" ]; then
    echo "Switch to a branch and commit or stash local changes before syncing." >&2
    exit 1
fi

if ! git remote get-url upstream >/dev/null 2>&1; then
    git remote add upstream https://github.com/bluenviron/mediamtx.git
fi

git fetch --no-tags upstream main
if git merge-base --is-ancestor FETCH_HEAD HEAD; then
    echo "Already up to date with upstream/main."
    exit 0
fi

git merge --no-ff --no-commit FETCH_HEAD
echo "Review the merge, run the tests and use git commit to finish or git merge --abort to cancel."
