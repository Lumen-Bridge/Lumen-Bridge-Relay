#!/usr/bin/env bash
# Sets the local git identity to the authenticated GitHub account.
#
# Usage: tools/setup_git_identity.sh
set -euo pipefail

login="$(gh api user --jq .login)"
email="$(gh api user --jq '.email // empty')"
if [ -z "$email" ]; then
  email="${login}@users.noreply.github.com"
fi

git config user.name "$login"
git config user.email "$email"

printf 'git identity: %s <%s>\n' "$login" "$email"
