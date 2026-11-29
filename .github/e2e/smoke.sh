#!/bin/sh
# End-to-end smoke test: runs the real askclean binary in a throwaway home
# folder, really moves a fake cache to the Trash, checks nothing else
# changed, and puts it back with `askclean undo`.
# Usage: smoke.sh /path/to/askclean
set -eu
bin=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
HOME="$work/home"
export HOME
unset XDG_CONFIG_HOME XDG_CACHE_HOME XDG_DATA_HOME XDG_STATE_HOME
mkdir -p "$HOME"

case "$(uname -s)" in
Darwin) caches="$HOME/Library/Caches" ;;
*) caches="$HOME/.cache" ;;
esac
cache="$caches/askclean-smoke"
other="$caches/askclean-other" # always another item, never chosen
mkdir -p "$cache" "$other"
# Bigger than anything else a test machine has, so it is always #1 even
# when other items come and go (fallocate is instant; dd where it is not).
fallocate -l 3G "$cache/blob" 2>/dev/null || dd if=/dev/zero of="$cache/blob" bs=1048576 count=3072 2>/dev/null
dd if=/dev/zero of="$other/blob" bs=1048576 count=2 2>/dev/null
keep="$HOME/Documents/keep.txt"
mkdir -p "$HOME/Documents"
echo "must stay" >"$keep"
outside="$work/outside"
mkdir -p "$outside"
echo canary >"$outside/canary"
ln -s "$outside" "$HOME/link-to-outside"

fail() {
	echo "SMOKE FAIL: $*" >&2
	exit 1
}
run() { # run <stdin> <args...>: prints output, keeps it in $work/out
	in=$1
	shift
	printf '%s' "$in" | "$bin" "$@" >"$work/out" 2>&1 || {
		cat "$work/out"
		fail "askclean $* exited with $?"
	}
	cat "$work/out"
}
has() { grep -q -- "$1" "$work/out" || fail "output lacks: $1"; }

echo "== read-only commands"
run '' version
run '' help
has "never deletes anything without asking"
run '' rules >/dev/null
run '' status
run '' scan --min-size 1MB
has "askclean-smoke"

echo "== the fake cache is first in the list"
run 'q
' --dry-run --min-size 1MB
num=$(grep 'askclean-smoke' "$work/out" | head -1 | sed -E 's/^[> ]*([0-9]+[a-z]?) .*/\1/')
case "$num" in 1 | 1a) echo "fake cache is #$num" ;; *) fail "fake cache is not first in the list (#$num)" ;; esac
pick="d
q
"

echo "== dry run changes nothing"
run "${pick}yes
" --dry-run --min-size 1MB
has "DRY RUN"
[ -f "$cache/blob" ] || fail "a dry run removed the cache"

echo "== anything but yes cancels"
run "${pick}y
" --min-size 1MB
[ -f "$cache/blob" ] || fail "'y' was taken as yes"

echo "== yes moves it to the Trash"
run "${pick}yes
" --min-size 1MB
[ ! -e "$cache" ] || fail "the cache is still there after yes"
[ -f "$keep" ] || fail "a file that was not chosen is gone"
[ -f "$other/blob" ] || fail "a cache that was not chosen is gone"
[ -f "$outside/canary" ] || fail "a file outside the home folder is gone"
[ -L "$HOME/link-to-outside" ] || fail "the link was touched"
case "$(uname -s)" in
Darwin) ls "$HOME/.Trash" | grep -q askclean-smoke || fail "not in ~/.Trash" ;;
*)
	[ -d "$HOME/.local/share/Trash/files/askclean-smoke" ] || fail "not in the freedesktop Trash"
	[ -f "$HOME/.local/share/Trash/info/askclean-smoke.trashinfo" ] || fail "no .trashinfo"
	;;
esac

echo "== undo puts it back"
run 'all
yes
' undo
[ -f "$cache/blob" ] || fail "undo did not put the cache back"
echo "SMOKE OK"
