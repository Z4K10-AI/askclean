#!/bin/sh
# End-to-end tests for install.sh.
#
# They run the real installer the way `curl ... | sh` does, against a fake
# GitHub: small stand-ins for curl, wget, FreeBSD's fetch, uname, sysctl and
# sw_vers serve a release made in a temporary folder. Nothing goes online.
# Each case runs with a clean environment whose HOME, TMPDIR and PATH point
# into that temporary folder, so the real home folder, shell settings and
# PATH are never read or changed.
#
#   sh .github/installer-tests/test-install.sh
#   sh .github/installer-tests/test-install.sh --dist dist
#   sh .github/installer-tests/test-install.sh --installer old/install.sh
#
# With --dist, it also checks the archives GoReleaser wrote to that folder
# (`goreleaser release --snapshot --clean`): every platform the installers
# support has an archive with the name they download, holding the program,
# and installing the one for this computer gives a program that starts.
#
# The exit status is 0 when every case passed.

set -eu
LC_ALL=C
export LC_ALL

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
installer="$repo/install.sh"
dist=""

while [ $# -gt 0 ]; do
	case "$1" in
	--installer)
		# Test another copy of install.sh, such as an older version.
		[ $# -ge 2 ] || {
			echo "--installer needs a file" >&2
			exit 2
		}
		installer=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
		shift 2
		;;
	--dist)
		[ $# -ge 2 ] || {
			echo "--dist needs a folder" >&2
			exit 2
		}
		dist=$(cd "$2" && pwd)
		shift 2
		;;
	-h | --help)
		sed -n '2,20p' "$0"
		exit 0
		;;
	*)
		echo "unknown option: $1" >&2
		exit 2
		;;
	esac
done

work=$(mktemp -d "${TMPDIR:-/tmp}/askclean-install-test.XXXXXXXX")
# shellcheck disable=SC2317
cleanup() {
	chmod -R u+w "$work" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# ---------------------------------------------------------------------------
# The sandbox: the only commands a case can find on its PATH.

base="$work/base"
fakes="$work/fakes"
mkdir -p "$base" "$fakes"

for tool in awk cat chmod cp grep gzip head mkdir mktemp mv rm sed tail tar tr; do
	tool_path=$(command -v "$tool" 2>/dev/null || true)
	case "$tool_path" in
	/*) ln -s "$tool_path" "$base/$tool" ;;
	*)
		if [ "$tool" != gzip ]; then
			echo "test-install: '$tool' is needed to run these tests" >&2
			exit 1
		fi
		;;
	esac
done

# Real SHA-256 tools on this computer, for the cases that offer them.
real_sha256sum=$(command -v sha256sum 2>/dev/null || true)
real_shasum=$(command -v shasum 2>/dev/null || true)
real_openssl=$(command -v openssl 2>/dev/null || true)

# sha256_file FILE prints the SHA-256 of FILE with whatever this computer has.
sha256_file() {
	if [ -n "$real_sha256sum" ]; then
		"$real_sha256sum" "$1" | awk '{ print $1 }'
	elif [ -n "$real_shasum" ]; then
		"$real_shasum" -a 256 "$1" | awk '{ print $1 }'
	elif [ -n "$real_openssl" ]; then
		"$real_openssl" dgst -sha256 "$1" | awk '{ print $NF }'
	else
		echo "test-install: no SHA-256 tool found" >&2
		exit 1
	fi
}

# The fake web server, shared by the fake downloaders. serve URL sets
# srv_status (200, 403 or 404), srv_hop (the redirect target, if any),
# srv_final (the URL the download ends at) and srv_body (a file with the
# response body), and logs the request.
cat >"$fakes/serve.sh" <<'EOF'
serve() {
	srv_url=$1
	srv_hop=""
	srv_final=$1
	srv_body="$FAKE_LOG.body"
	: >"$srv_body"
	printf '%s %s\n' "$fake_tool" "$srv_url" >>"$FAKE_LOG"
	gh="https://github.com/Z4K10-AI/askclean"
	case "$srv_url" in
	https://api.github.com/repos/Z4K10-AI/askclean/releases/latest)
		if [ "${FAKE_API:-ok}" = fail ]; then
			srv_status=403
			return 0
		fi
		srv_status=200
		printf '{\n  "url": "https://api.github.com/repos/Z4K10-AI/askclean/releases/1",\n  "tag_name": "%s",\n  "name": "askclean %s"\n}\n' \
			"$FAKE_LATEST" "$FAKE_LATEST" >"$srv_body"
		;;
	"$gh/releases/latest")
		srv_status=200
		srv_hop="$gh/releases/tag/$FAKE_LATEST"
		srv_final=$srv_hop
		printf '<html>askclean %s</html>\n' "$FAKE_LATEST" >"$srv_body"
		;;
	"$gh/releases/download/"*)
		srv_rest=${srv_url#"$gh/releases/download/"}
		srv_tag=${srv_rest%%/*}
		srv_file=${srv_rest#*/}
		case "$srv_tag/$srv_file" in
		*..* | */*/* | .*)
			srv_status=404
			return 0
			;;
		esac
		if [ -f "$FAKE_SERVER/$srv_tag/$srv_file" ]; then
			srv_status=200
			# GitHub sends release files from another host.
			srv_hop="${FAKE_REDIRECT_SCHEME:-https}://release-assets.example.com/$srv_tag/$srv_file"
			srv_final=$srv_hop
			cp "$FAKE_SERVER/$srv_tag/$srv_file" "$srv_body"
		else
			srv_status=404
		fi
		;;
	*)
		srv_status=404
		;;
	esac
}
EOF

# curl: only the options install.sh uses. Anything else fails loudly, so a
# change to the installer's curl command shows up here.
cat >"$fakes/curl" <<'EOF'
#!/bin/sh
fake_tool=curl
. "$FAKE_LIB"
out="" writeout="" proto="" head=0 fail=0 url=""
while [ $# -gt 0 ]; do
	case "$1" in
	--proto) proto=$2; shift 2 ;;
	--output) out=$2; shift 2 ;;
	--write-out) writeout=$2; shift 2 ;;
	--retry) shift 2 ;;
	--head) head=1; shift ;;
	--fail) fail=1; shift ;;
	--tlsv1.2 | --silent | --show-error | --location) shift ;;
	-*) echo "fake curl: unexpected option $1" >&2; exit 98 ;;
	*) url=$1; shift ;;
	esac
done
if [ "$proto" != "=https" ]; then
	echo "fake curl: called without --proto =https" >&2
	exit 97
fi
serve "$url"
case "$srv_hop" in
http:*)
	echo 'curl: (1) Protocol "http" not supported or disabled in libcurl' >&2
	exit 1
	;;
esac
if [ "$srv_status" != 200 ]; then
	if [ "$fail" = 1 ]; then
		echo "curl: (22) The requested URL returned error: $srv_status" >&2
		exit 22
	fi
fi
if [ "$head" = 0 ] && [ -n "$out" ]; then
	cp "$srv_body" "$out"
fi
case "$writeout" in
*'%{url_effective}'*) printf '%s' "$srv_final" ;;
esac
exit 0
EOF

# wget: GNU wget (knows --https-only) or, with FAKE_WGET=busybox, BusyBox
# wget (does not).
cat >"$fakes/wget" <<'EOF'
#!/bin/sh
fake_tool=wget
. "$FAKE_LIB"
out="" https_only=0 spider=0 url=""
while [ $# -gt 0 ]; do
	case "$1" in
	--help)
		echo "Usage: wget [OPTION]... [URL]..."
		if [ "${FAKE_WGET:-gnu}" = gnu ]; then
			echo "       --https-only                only follow secure HTTPS links"
		fi
		exit 0
		;;
	--https-only)
		if [ "${FAKE_WGET:-gnu}" != gnu ]; then
			echo "wget: unrecognized option '--https-only'" >&2
			exit 1
		fi
		https_only=1
		shift
		;;
	-O) out=$2; shift 2 ;;
	-q | -S) shift ;;
	--spider) spider=1; shift ;;
	-*) echo "fake wget: unexpected option $1" >&2; exit 98 ;;
	*) url=$1; shift ;;
	esac
done
serve "$url"
case "$srv_hop" in
http:*)
	if [ "$https_only" = 1 ]; then
		exit 1
	fi
	;;
esac
if [ "$spider" = 1 ]; then
	{
		if [ -n "$srv_hop" ]; then
			echo "  HTTP/1.1 302 Found"
			echo "  Location: $srv_hop"
		fi
		echo "  HTTP/1.1 $srv_status"
	} >&2
	exit 0
fi
if [ "$srv_status" != 200 ]; then
	exit 8
fi
cp "$srv_body" "$out"
exit 0
EOF

# fetch: FreeBSD's fetch(1). With -v it reports redirects on stderr the way
# libfetch does ("302 redirect to <url>").
cat >"$fakes/fetch" <<'EOF'
#!/bin/sh
fake_tool=fetch
. "$FAKE_LIB"
out="" verbose=0 url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out=$2; shift 2 ;;
	-v) verbose=1; shift ;;
	-q) verbose=0; shift ;;
	-*) echo "fake fetch: unexpected option $1" >&2; exit 98 ;;
	*) url=$1; shift ;;
	esac
done
serve "$url"
if [ "$verbose" = 1 ]; then
	echo "resolving server address: example:443" >&2
	echo "requesting $url" >&2
	if [ -n "$srv_hop" ]; then
		echo "302 redirect to $srv_hop" >&2
		echo "requesting $srv_hop" >&2
	fi
fi
case "$srv_status" in
200) ;;
403) echo "fetch: $url: Forbidden" >&2; exit 1 ;;
*) echo "fetch: $url: Not Found" >&2; exit 1 ;;
esac
cp "$srv_body" "$out"
exit 0
EOF

cat >"$fakes/uname" <<'EOF'
#!/bin/sh
case "${1:-}" in
-s) echo "$FAKE_UNAME_S" ;;
-m) echo "$FAKE_UNAME_M" ;;
-r) echo "$FAKE_UNAME_R" ;;
*) echo "fake uname: unexpected argument ${1:-}" >&2; exit 98 ;;
esac
EOF

# sysctl: only what install.sh asks on a Mac. An Intel Mac has no
# sysctl.proc_translated at all.
cat >"$fakes/sysctl" <<'EOF'
#!/bin/sh
if [ "${1:-}" = -n ] && [ "${2:-}" = sysctl.proc_translated ] && [ -n "${FAKE_ROSETTA:-}" ]; then
	echo "$FAKE_ROSETTA"
	exit 0
fi
echo "sysctl: unknown oid '${2:-}'" >&2
exit 1
EOF

cat >"$fakes/sw_vers" <<'EOF'
#!/bin/sh
if [ "${1:-}" = -productVersion ]; then
	echo "${FAKE_MACOS:-15.1}"
	exit 0
fi
exit 98
EOF

# FreeBSD's sha256 -q FILE, built on whatever this computer has.
{
	echo '#!/bin/sh'
	# shellcheck disable=SC2016 # written as-is into the fake tool
	echo '[ "${1:-}" = -q ] || exit 98'
	if [ -n "$real_sha256sum" ]; then
		echo "\"$real_sha256sum\" \"\$2\" | awk '{ print \$1 }'"
	elif [ -n "$real_shasum" ]; then
		echo "\"$real_shasum\" -a 256 \"\$2\" | awk '{ print \$1 }'"
	else
		echo "\"$real_openssl\" dgst -sha256 \"\$2\" | awk '{ print \$NF }'"
	fi
} >"$fakes/sha256"

chmod +x "$fakes/curl" "$fakes/wget" "$fakes/fetch" "$fakes/uname" \
	"$fakes/sysctl" "$fakes/sw_vers" "$fakes/sha256"

# ---------------------------------------------------------------------------
# Fake releases.

# make_release ROOT TAG [MODE] writes the archives for every platform and a
# checksums.txt into ROOT/TAG. MODE: ok, badsum (checksums do not match),
# nosum (checksums.txt lacks the entries) or nobin (archives without the
# program).
make_release() {
	mr_dir="$1/$2"
	mr_version=${2#v}
	mr_mode=${3:-ok}
	mkdir -p "$mr_dir"
	mr_stage="$work/stage.$$"
	rm -rf "$mr_stage"
	mkdir -p "$mr_stage"
	# The ${1:-} is for the fake program, not for this shell.
	# shellcheck disable=SC2016
	printf '#!/bin/sh\nif [ "${1:-}" = version ]; then echo "askclean %s (test)"; exit 0; fi\necho "fake askclean"\n' \
		"$mr_version" >"$mr_stage/askclean"
	chmod 755 "$mr_stage/askclean"
	echo "license" >"$mr_stage/LICENSE"
	echo "readme" >"$mr_stage/README.md"
	: >"$mr_dir/checksums.txt"
	for mr_os in darwin linux freebsd; do
		for mr_arch in amd64 arm64; do
			mr_name="askclean_${mr_version}_${mr_os}_${mr_arch}.tar.gz"
			if [ "$mr_mode" = nobin ]; then
				(cd "$mr_stage" && tar -czf "$mr_dir/$mr_name" LICENSE README.md)
			else
				(cd "$mr_stage" && tar -czf "$mr_dir/$mr_name" askclean LICENSE README.md)
			fi
			mr_sum=$(sha256_file "$mr_dir/$mr_name")
			case "$mr_mode" in
			badsum) mr_sum=0000000000000000000000000000000000000000000000000000000000000000 ;;
			nosum) continue ;;
			esac
			printf '%s  %s\n' "$mr_sum" "$mr_name" >>"$mr_dir/checksums.txt"
		done
	done
	rm -rf "$mr_stage"
}

make_release "$work/server" v9.9.9
make_release "$work/server" v9.9.8
make_release "$work/server-badsum" v9.9.9 badsum
make_release "$work/server-nosum" v9.9.9 nosum
make_release "$work/server-nobin" v9.9.9 nobin

# ---------------------------------------------------------------------------
# Running a case.

ncase=0
npass=0
failures=""

# new_case NAME starts a case: a fresh home and temp folder. Settings for
# run_installer can be changed after it: tools (the downloaders and hashers
# the case can find), shell_cmd (the shell the script is piped into) and
# extra_path (folders put first on PATH).
new_case() {
	ncase=$((ncase + 1))
	case_name=$1
	case_dir="$work/cases/$ncase"
	home="$case_dir/home"
	mkdir -p "$home" "$case_dir/tmp" "$case_dir/bin"
	tools="curl sha256sum"
	shell_cmd=/bin/sh
	extra_path=""
	case_ok=1
}

# run_installer [VAR=value ...] pipes install.sh into the shell with a clean
# environment: the defaults below, then the given settings. It sets out
# (everything printed) and status (the exit status).
run_installer() {
	for t in $tools; do
		case "$t" in
		curl | wget | fetch | sha256) ln -s "$fakes/$t" "$case_dir/bin/$t" ;;
		sha256sum) [ -z "$real_sha256sum" ] || ln -s "$real_sha256sum" "$case_dir/bin/sha256sum" ;;
		shasum) [ -z "$real_shasum" ] || ln -s "$real_shasum" "$case_dir/bin/shasum" ;;
		openssl) [ -z "$real_openssl" ] || ln -s "$real_openssl" "$case_dir/bin/openssl" ;;
		*) echo "test-install: unknown tool $t" >&2; exit 1 ;;
		esac
	done
	for t in uname sysctl sw_vers; do
		ln -s "$fakes/$t" "$case_dir/bin/$t"
	done
	case_path="$case_dir/bin:$base"
	if [ -n "$extra_path" ]; then
		case_path="$extra_path:$case_path"
	fi
	: >"$case_dir/requests.log"
	# Piped, like curl ... | sh: the shell reads the script from a pipe.
	# shellcheck disable=SC2002
	if out=$(cd "$case_dir" && cat "$installer" | env -i \
		HOME="$home" \
		TMPDIR="$case_dir/tmp" \
		PATH="$case_path" \
		SHELL=/bin/sh \
		FAKE_LIB="$fakes/serve.sh" \
		FAKE_LOG="$case_dir/requests.log" \
		FAKE_SERVER="$work/server" \
		FAKE_LATEST=v9.9.9 \
		FAKE_UNAME_S=Linux \
		FAKE_UNAME_M=x86_64 \
		FAKE_UNAME_R=6.8.0-generic \
		"$@" \
		"$shell_cmd" 2>&1); then
		status=0
	else
		status=$?
	fi
}

problem() {
	case_ok=0
	printf '    %s\n' "$*"
}

expect_status() {
	[ "$status" = "$1" ] || problem "exit status $status, want $1"
}

expect_out() {
	case "$out" in
	*"$1"*) ;;
	*) problem "output lacks: $1" ;;
	esac
}

expect_no_out() {
	case "$out" in
	*"$1"*) problem "output should not contain: $1" ;;
	esac
}

expect_requested() {
	grep -F -q -- "$1" "$case_dir/requests.log" || problem "no request for: $1"
}

expect_installed() {
	if [ ! -f "$1" ] || [ ! -x "$1" ]; then
		problem "not installed: $1"
	fi
}

expect_absent() {
	[ ! -e "$1" ] || problem "should not exist: $1"
}

# expect_clean checks that the installer removed its temporary folder and
# left no half-copied program in the install folder.
expect_clean() {
	for leftover in "$case_dir/tmp"/* "$home/.local/bin"/.askclean-install.*; do
		[ ! -e "$leftover" ] || problem "left behind: $leftover"
	done
}

end_case() {
	if [ "$case_ok" = 1 ]; then
		npass=$((npass + 1))
		printf 'ok   %s\n' "$case_name"
	else
		printf 'FAIL %s\n' "$case_name"
		printf '%s\n' "$out" | sed 's/^/    | /'
		failures="$failures
  $case_name"
	fi
}

bin="\$HOME/.local/bin"

# ---------------------------------------------------------------------------
# The cases.

# The normal install, in every POSIX-like shell this computer has.
for sh_name in sh dash bash zsh ksh; do
	sh_path=$(command -v "$sh_name" 2>/dev/null || true)
	[ -n "$sh_path" ] || continue
	new_case "curl, latest release, piped into $sh_name"
	shell_cmd=$sh_path
	run_installer
	expect_status 0
	expect_out "Installing askclean v9.9.9 for linux/amd64"
	expect_out "checksum OK"
	expect_out "askclean 9.9.9 (test)"
	expect_out "To uninstall later, delete $home/.local/bin/askclean"
	expect_requested "curl https://api.github.com/repos/Z4K10-AI/askclean/releases/latest"
	expect_requested "releases/download/v9.9.9/askclean_9.9.9_linux_amd64.tar.gz"
	expect_installed "$home/.local/bin/askclean"
	expect_clean
	end_case
done

new_case "curl, GitHub API refuses, falls back to the releases/latest redirect"
run_installer FAKE_API=fail
expect_status 0
expect_requested "curl https://github.com/Z4K10-AI/askclean/releases/latest"
expect_out "Installing askclean v9.9.9"
expect_installed "$home/.local/bin/askclean"
expect_clean
end_case

new_case "curl, a download redirected to plain http is refused"
run_installer FAKE_REDIRECT_SCHEME=http
expect_status 1
expect_out "could not download"
expect_absent "$home/.local/bin/askclean"
expect_clean
end_case

new_case "GNU wget only"
tools="wget sha256sum"
run_installer
expect_status 0
expect_requested "wget https://github.com/Z4K10-AI/askclean/releases/download/v9.9.9/askclean_9.9.9_linux_amd64.tar.gz"
expect_installed "$home/.local/bin/askclean"
expect_clean
end_case

new_case "GNU wget, API refuses, falls back to the redirect"
tools="wget sha256sum"
run_installer FAKE_API=fail
expect_status 0
expect_out "Installing askclean v9.9.9"
expect_clean
end_case

new_case "GNU wget refuses a download redirected to plain http"
tools="wget sha256sum"
run_installer FAKE_REDIRECT_SCHEME=http
expect_status 1
expect_absent "$home/.local/bin/askclean"
end_case

new_case "BusyBox wget (no --https-only)"
tools="wget sha256sum"
run_installer FAKE_WGET=busybox
expect_status 0
expect_installed "$home/.local/bin/askclean"
end_case

new_case "stock FreeBSD: only fetch and sha256, csh user"
tools="fetch sha256"
run_installer FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=amd64 FAKE_UNAME_R=14.1-RELEASE SHELL=/bin/csh
expect_status 0
expect_out "Installing askclean v9.9.9 for freebsd/amd64"
expect_out "checksum OK"
expect_requested "fetch https://github.com/Z4K10-AI/askclean/releases/download/v9.9.9/askclean_9.9.9_freebsd_amd64.tar.gz"
expect_installed "$home/.local/bin/askclean"
expect_out "echo 'set path = (\"$bin\" \$path)' >> ~/.cshrc"
expect_no_out "export PATH"
expect_clean
end_case

new_case "FreeBSD fetch, API refuses, redirect fallback, arm64, tcsh with ~/.tcshrc"
tools="fetch sha256"
touch "$home/.tcshrc"
run_installer FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=arm64 FAKE_UNAME_R=14.1-RELEASE FAKE_API=fail SHELL=/usr/local/bin/tcsh
expect_status 0
expect_requested "fetch https://github.com/Z4K10-AI/askclean/releases/latest"
expect_out "Installing askclean v9.9.9 for freebsd/arm64"
expect_out ">> ~/.tcshrc"
expect_clean
end_case

new_case "FreeBSD fetch: a download redirected to plain http is refused"
tools="fetch sha256"
run_installer FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=amd64 FAKE_UNAME_R=14.1-RELEASE FAKE_REDIRECT_SCHEME=http
expect_status 1
expect_out "redirected away from https"
expect_absent "$home/.local/bin/askclean"
expect_clean
end_case

new_case "FreeBSD fetch: a missing version says so"
tools="fetch sha256"
run_installer FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=amd64 FAKE_UNAME_R=14.1-RELEASE ASKCLEAN_VERSION=v1.0.0
expect_status 1
expect_out "Not Found"
expect_out "could not download"
expect_clean
end_case

new_case "FreeBSD fetch: no release found, the advice uses fetch too"
tools="fetch sha256"
run_installer FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=amd64 FAKE_UNAME_R=14.1-RELEASE FAKE_API=fail FAKE_LATEST=none
expect_status 1
expect_out "could not find the latest askclean release"
expect_out "fetch -q -o - https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | ASKCLEAN_VERSION=v1.2.3 sh"
expect_clean
end_case

new_case "FreeBSD without any downloader names fetch"
tools="sha256"
run_installer FAKE_UNAME_S=FreeBSD FAKE_UNAME_M=amd64 FAKE_UNAME_R=14.1-RELEASE
expect_status 1
expect_out "none of fetch, curl or wget is installed"
end_case

new_case "Linux never uses a command called fetch"
tools="fetch sha256sum"
run_installer
expect_status 1
expect_out "neither curl nor wget is installed"
end_case

new_case "checksum mismatch installs nothing"
run_installer FAKE_SERVER="$work/server-badsum"
expect_status 1
expect_out "checksum mismatch"
expect_out "Nothing was installed"
expect_absent "$home/.local/bin/askclean"
expect_clean
end_case

new_case "checksums.txt without an entry installs nothing"
run_installer FAKE_SERVER="$work/server-nosum"
expect_status 1
expect_out "has no valid entry"
expect_absent "$home/.local/bin/askclean"
expect_clean
end_case

new_case "archive without the program installs nothing"
run_installer FAKE_SERVER="$work/server-nobin"
expect_status 1
expect_out "does not contain the askclean program"
expect_absent "$home/.local/bin/askclean"
expect_clean
end_case

new_case "no SHA-256 tool: stops before downloading"
tools="curl"
run_installer
expect_status 1
expect_out "no SHA-256 tool found"
[ ! -s "$case_dir/requests.log" ] || problem "downloaded something anyway"
end_case

new_case "shasum (macOS) and openssl work as hashers"
tools="curl shasum"
[ -n "$real_shasum" ] || tools="curl openssl"
run_installer
expect_status 0
expect_out "checksum OK"
end_case

new_case "ASKCLEAN_VERSION without the v"
run_installer ASKCLEAN_VERSION=9.9.8
expect_status 0
expect_out "Installing askclean v9.9.8"
expect_out "askclean 9.9.8 (test)"
end_case

new_case "ASKCLEAN_VERSION that is not a version is refused"
run_installer 'ASKCLEAN_VERSION=v1;touch /tmp/x'
expect_status 1
expect_out "is not a version number"
[ ! -s "$case_dir/requests.log" ] || problem "downloaded something anyway"
end_case

new_case "ASKCLEAN_INSTALL_DIR with a quoted ~"
run_installer 'ASKCLEAN_INSTALL_DIR=~/bin'
expect_status 0
expect_installed "$home/bin/askclean"
expect_out "To uninstall later, delete $home/bin/askclean"
end_case

new_case "ASKCLEAN_INSTALL_DIR must be a full path"
run_installer ASKCLEAN_INSTALL_DIR=relative/bin
expect_status 1
expect_out "must be a full path"
end_case

new_case "an existing askclean is replaced"
mkdir -p "$home/.local/bin"
echo old >"$home/.local/bin/askclean"
run_installer
expect_status 0
grep -q 'askclean 9.9.9' "$home/.local/bin/askclean" || problem "old program not replaced"
expect_clean
end_case

new_case "a folder where the program should go is left alone"
mkdir -p "$home/.local/bin/askclean"
echo keep >"$home/.local/bin/askclean/note.txt"
run_installer
expect_status 1
expect_out "is a folder"
[ -f "$home/.local/bin/askclean/note.txt" ] || problem "the folder was changed"
expect_clean
end_case

if [ "$(id -u)" != 0 ]; then
	new_case "a folder that cannot be written: no sudo, clear advice"
	mkdir -p "$case_dir/locked"
	chmod 555 "$case_dir/locked"
	run_installer ASKCLEAN_INSTALL_DIR="$case_dir/locked"
	expect_status 1
	expect_out "never uses sudo"
	expect_out "curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | ASKCLEAN_INSTALL_DIR=\"\$HOME/bin\" sh"
	expect_absent "$case_dir/locked/askclean"
	end_case
fi

new_case "folder already on PATH: no PATH advice"
extra_path="$home/.local/bin"
run_installer
expect_status 0
expect_no_out "is not on your PATH"
expect_no_out "the PATH line in"
end_case

new_case "PATH advice for zsh"
run_installer SHELL=/bin/zsh
expect_status 0
expect_out "echo 'export PATH=\"$bin:\$PATH\"' >> ~/.zshrc"
expect_out "and, if you added it, the PATH line in ~/.zshrc."
end_case

new_case "PATH advice for bash on Linux"
run_installer SHELL=/bin/bash
expect_out ">> ~/.bashrc"
end_case

new_case "PATH advice for fish"
run_installer SHELL=/usr/bin/fish
expect_out "fish_add_path \"$bin\""
end_case

new_case "PATH advice for sh"
run_installer
expect_out ">> ~/.profile"
end_case

# A bash login shell reads only the first of ~/.bash_profile, ~/.bash_login
# and ~/.profile that exists, so creating ~/.bash_profile would hide an
# existing ~/.profile.
new_case "PATH advice for bash on macOS keeps using an existing ~/.profile"
echo 'export FROM_PROFILE=yes' >"$home/.profile"
run_installer SHELL=/bin/bash FAKE_UNAME_S=Darwin FAKE_UNAME_M=arm64 FAKE_UNAME_R=24.1.0
expect_status 0
expect_out ">> ~/.profile"
expect_no_out ">> ~/.bash_profile"
end_case

new_case "PATH advice for bash on macOS uses an existing ~/.bash_login"
touch "$home/.bash_login" "$home/.profile"
run_installer SHELL=/bin/bash FAKE_UNAME_S=Darwin FAKE_UNAME_M=arm64 FAKE_UNAME_R=24.1.0
expect_out ">> ~/.bash_login"
end_case

new_case "PATH advice for bash on macOS prefers ~/.bash_profile"
touch "$home/.bash_profile" "$home/.profile"
run_installer SHELL=/bin/bash FAKE_UNAME_S=Darwin FAKE_UNAME_M=arm64 FAKE_UNAME_R=24.1.0
expect_out ">> ~/.bash_profile"
end_case

new_case "PATH advice for bash on macOS with no settings file yet"
run_installer SHELL=/bin/bash FAKE_UNAME_S=Darwin FAKE_UNAME_M=arm64 FAKE_UNAME_R=24.1.0
expect_out ">> ~/.bash_profile"
end_case

new_case "Intel Mac"
run_installer FAKE_UNAME_S=Darwin FAKE_UNAME_M=x86_64 FAKE_UNAME_R=24.1.0
expect_status 0
expect_out "for darwin/amd64"
end_case

new_case "Terminal under Rosetta on Apple silicon gets the ARM build"
run_installer FAKE_UNAME_S=Darwin FAKE_UNAME_M=x86_64 FAKE_UNAME_R=24.1.0 FAKE_ROSETTA=1
expect_status 0
expect_out "for darwin/arm64"
expect_requested "askclean_9.9.9_darwin_arm64.tar.gz"
end_case

new_case "macOS 10.15 is too old: stops before downloading"
run_installer FAKE_UNAME_S=Darwin FAKE_UNAME_M=x86_64 FAKE_UNAME_R=19.6.0 FAKE_MACOS=10.15.7
expect_status 1
expect_out "needs macOS 11 Big Sur or newer"
expect_out "Nothing was installed"
[ ! -s "$case_dir/requests.log" ] || problem "downloaded something anyway"
expect_absent "$home/.local/bin/askclean"
end_case

new_case "macOS 11.0 is new enough"
run_installer FAKE_UNAME_S=Darwin FAKE_UNAME_M=x86_64 FAKE_UNAME_R=20.1.0 FAKE_MACOS=11.0
expect_status 0
end_case

new_case "Linux 2.6 is too old: stops before downloading"
run_installer FAKE_UNAME_R=2.6.32-754.el6.x86_64
expect_status 1
expect_out "needs Linux kernel 3.2 or newer"
[ ! -s "$case_dir/requests.log" ] || problem "downloaded something anyway"
end_case

new_case "Linux 3.2 is new enough"
run_installer FAKE_UNAME_R=3.2.0-4-amd64
expect_status 0
end_case

new_case "unsupported system"
run_installer FAKE_UNAME_S=SunOS
expect_status 1
expect_out "no ready-made askclean download for SunOS"
end_case

new_case "unsupported processor"
run_installer FAKE_UNAME_M=i686
expect_status 1
expect_out "for the i686 processor"
end_case

new_case "Windows shells are sent to install.ps1"
run_installer FAKE_UNAME_S=MINGW64_NT-10.0
expect_status 1
expect_out "irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex"
end_case

new_case "--help"
if out=$(env -i PATH="$base" /bin/sh "$installer" --help 2>&1); then status=0; else status=$?; fi
expect_status 0
expect_out "never uses sudo"
end_case

# ---------------------------------------------------------------------------
# The real archives from GoReleaser.

if [ -n "$dist" ]; then
	new_case "GoReleaser archives: names and contents match what the installers download"
	sums="$dist/checksums.txt"
	if [ ! -f "$sums" ]; then
		problem "no checksums.txt in $dist"
		dist_version=""
	else
		dist_version=$(sed -n 's/^[0-9a-f]\{64\}  askclean_\(.*\)_linux_amd64\.tar\.gz$/\1/p' "$sums" | head -n 1)
		[ -n "$dist_version" ] || problem "checksums.txt has no linux_amd64 archive"
	fi
	if [ -n "$dist_version" ]; then
		for target in darwin_amd64 darwin_arm64 linux_amd64 linux_arm64 freebsd_amd64 freebsd_arm64; do
			name="askclean_${dist_version}_${target}.tar.gz"
			grep -q "  ${name}\$" "$sums" || problem "checksums.txt does not list $name"
			if [ -f "$dist/$name" ]; then
				tar -tzf "$dist/$name" | grep -qx 'askclean' || problem "$name has no askclean at the top"
			else
				problem "missing $name"
			fi
		done
		for target in windows_amd64 windows_arm64; do
			name="askclean_${dist_version}_${target}.zip"
			grep -q "  ${name}\$" "$sums" || problem "checksums.txt does not list $name"
			if [ ! -f "$dist/$name" ]; then
				problem "missing $name"
			elif command -v unzip >/dev/null 2>&1; then
				unzip -Z1 "$dist/$name" | grep -qx 'askclean.exe' || problem "$name has no askclean.exe at the top"
			fi
		done
	fi
	out="(archive checks)"
	end_case

	if [ -n "$dist_version" ]; then
		new_case "GoReleaser archive for this computer installs and starts"
		mkdir -p "$case_dir/server/v$dist_version"
		cp "$dist"/askclean_*.tar.gz "$dist/checksums.txt" "$case_dir/server/v$dist_version/"
		run_installer FAKE_SERVER="$case_dir/server" FAKE_LATEST="v$dist_version" \
			FAKE_UNAME_S="$(uname -s)" FAKE_UNAME_M="$(uname -m)" FAKE_UNAME_R="$(uname -r)"
		expect_status 0
		expect_out "checksum OK"
		expect_out "  askclean $dist_version"
		expect_no_out "did not start"
		expect_installed "$home/.local/bin/askclean"
		end_case
	fi
fi

# ---------------------------------------------------------------------------

echo ""
if [ -n "$failures" ]; then
	echo "$npass of $ncase cases passed. Failed:$failures"
	exit 1
fi
echo "All $ncase cases passed."
