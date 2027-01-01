#!/usr/bin/env bash
# Usage: ./bootstrap.test.sh
# Runs bootstrap.sh with real git and but, a fake gh, and a local folder in place of GitHub.
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/bootstrap.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home REMOTES=$tmp/remotes PATH=$tmp/bin:$PATH
unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME
mkdir -p "$HOME" "$REMOTES" "$tmp/bin"
cd "$tmp"

git config --global "url.$REMOTES/.insteadOf" https://github.com/
git config --global user.name Default
git config --global user.email default@example.com

cat > "$tmp/bin/gh" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
  "auth status") ;;
  "repo view")
    [[ -d $REMOTES/$3.git ]] || { echo "GraphQL: Could not resolve to a Repository" >&2; exit 1; }
    if git -C "$REMOTES/$3.git" rev-parse -q --verify main >/dev/null; then echo false; else echo true; fi ;;
  "repo create") echo "$4" > "$REMOTES/visibility"; git init -q --bare -b main "$REMOTES/$3.git" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$tmp/bin/gh"

fail() { echo "FAIL: $*" >&2; cat "$tmp/log" >&2; exit 1; }
run() { printf '%s\n' "$@" | "$script" >"$tmp/log" 2>&1; }

# New repository: an invalid link and e-mail are asked again
run nope https://github.com/me/app "" "My App" "" "Ada L" bad ada@example.com s || fail "new repository"
app=$HOME/projects/app
[[ $(git -C "$REMOTES/me/app.git" log --format='%an <%ae> %cn <%ce> %s' main) == \
  "Ada L <ada@example.com> Ada L <ada@example.com> Initial commit" ]] || fail "identity or commit"
[[ $(git -C "$REMOTES/me/app.git" show main:README.md) == "# My App" ]] || fail "title"
[[ $(cat "$REMOTES/visibility") == --private ]] || fail "visibility"
[[ $(git config --global user.name) == Default ]] || fail "global identity changed"
(cd "$app" && but status) >"$tmp/log" 2>&1 || fail "but status"

# Repository with commits: cloned, nothing added
run https://github.com/me/app.git "~/copy" "" "" s || fail "existing repository"
[[ $(git -C "$REMOTES/me/app.git" rev-list --count main) == 1 ]] || fail "extra commit"
[[ -f $HOME/copy/README.md ]] || fail "clone"

# Empty repository
git init -q --bare -b main "$REMOTES/me/empty.git"
run https://github.com/me/empty/ "" "" "" "" s || fail "empty repository"
[[ $(git -C "$REMOTES/me/empty.git" show main:README.md) == "# empty" ]] || fail "empty: README"

# Refusals: folder in use, folder inside a repository, user says no
if run https://github.com/me/app "$app"; then fail "used folder accepted"; fi
grep -q "non è una cartella vuota" "$tmp/log" || fail "used folder message"
if run https://github.com/me/app "$app/a/b"; then fail "nested folder accepted"; fi
grep -q "dentro un altro repository" "$tmp/log" || fail "nested folder message"
run https://github.com/me/no "" "" "" "" "" n || fail "cancel"
[[ ! -e $REMOTES/me/no.git && ! -e $HOME/projects/no ]] || fail "cancel left something behind"

echo OK
