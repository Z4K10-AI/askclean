#!/bin/sh
# askclean installer for macOS, Linux and FreeBSD.
#
#   curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | sh
#
# or, without curl:
#
#   wget -qO- https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | sh
#
# or, on FreeBSD, with its built-in fetch:
#
#   fetch -q -o - https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | sh
#
# What it does, step by step:
#   1. Works out your system (macOS, Linux or FreeBSD; Intel/AMD or ARM) and
#      stops if it is older than askclean supports (macOS 11, Linux 3.2).
#   2. Downloads the matching askclean release and its checksums.txt from
#      GitHub into a temporary folder, with curl, wget or FreeBSD's fetch.
#   3. Checks the download's SHA-256 checksum. If it does not match, or no
#      checksum tool is available, it stops and installs nothing.
#   4. Copies the askclean program into ~/.local/bin (or the folder you
#      choose). It never uses sudo and never edits your shell settings; if
#      the folder is not on your PATH it prints the line to add yourself.
#
# Settings (environment variables, all optional):
#   ASKCLEAN_VERSION      install this version, e.g. v1.2.3 (default: latest)
#   ASKCLEAN_INSTALL_DIR  install into this folder (default: ~/.local/bin)
#
# Example with settings (put them after the pipe, right before sh):
#   curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | ASKCLEAN_VERSION=v1.2.3 sh
#
# Uninstall: delete the askclean file this script installed.

# When run as `zsh install.sh`, behave like a POSIX shell.
if [ -n "${ZSH_VERSION:-}" ]; then
	emulate sh
fi

set -eu

# Predictable behaviour from sed, tr and friends, whatever the user's locale.
LC_ALL=C
export LC_ALL

REPO="Z4K10-AI/askclean"
GITHUB="https://github.com/${REPO}"
API_LATEST="https://api.github.com/repos/${REPO}/releases/latest"
INSTALLER_SH="https://raw.githubusercontent.com/${REPO}/main/install.sh"
INSTALLER_PS1="https://raw.githubusercontent.com/${REPO}/main/install.ps1"

# Paths the cleanup trap removes. Set only once they exist.
ac_tmp=""
ac_partial=""

# cleanup is called by the EXIT trap below.
# shellcheck disable=SC2317
cleanup() {
	if [ -n "$ac_partial" ] && [ -f "$ac_partial" ]; then
		rm -f "$ac_partial"
	fi
	if [ -n "$ac_tmp" ] && [ -d "$ac_tmp" ]; then
		rm -rf "$ac_tmp"
	fi
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

say() {
	printf '%s\n' "$*"
}

warn() {
	printf 'askclean installer: warning: %s\n' "$*" >&2
}

fail() {
	printf 'askclean installer: error: %s\n' "$*" >&2
	exit 1
}

has() {
	command -v "$1" >/dev/null 2>&1
}

# oneliner SETTING prints the command that runs this installer again with
# SETTING (such as ASKCLEAN_VERSION=v1.2.3), using the downloader in use.
oneliner() {
	case "${ac_dl:-curl}" in
	wget) printf 'wget -qO- %s | %s sh' "$INSTALLER_SH" "$1" ;;
	fetch) printf 'fetch -q -o - %s | %s sh' "$INSTALLER_SH" "$1" ;;
	*) printf 'curl -fsSL %s | %s sh' "$INSTALLER_SH" "$1" ;;
	esac
}

usage() {
	say "askclean installer for macOS, Linux and FreeBSD."
	say ""
	say "Usage:"
	say "  curl -fsSL https://raw.githubusercontent.com/${REPO}/main/install.sh | sh"
	say ""
	say "Settings (environment variables):"
	say "  ASKCLEAN_VERSION=v1.2.3        install a specific version (default: latest)"
	say "  ASKCLEAN_INSTALL_DIR=/a/folder  install there (default: \$HOME/.local/bin)"
	say ""
	say "The installer never uses sudo and never edits your shell settings."
	say "It downloads with curl, wget or (on FreeBSD) fetch."
}

# detect_platform sets ac_os and ac_arch to the names used in release files.
detect_platform() {
	ac_uname_s=$(uname -s)
	case "$ac_uname_s" in
	Darwin) ac_os=darwin ;;
	Linux) ac_os=linux ;;
	FreeBSD) ac_os=freebsd ;;
	MINGW* | MSYS* | CYGWIN* | Windows_NT)
		fail "this script is for macOS, Linux and FreeBSD. On Windows, open PowerShell and run:
  irm ${INSTALLER_PS1} | iex"
		;;
	*)
		fail "there is no ready-made askclean download for ${ac_uname_s} yet.
If Go is installed you can build it yourself:
  go install github.com/${REPO}/cmd/askclean@latest"
		;;
	esac

	ac_uname_m=$(uname -m)
	case "$ac_uname_m" in
	x86_64 | amd64 | x64) ac_arch=amd64 ;;
	arm64 | aarch64 | arm64e) ac_arch=arm64 ;;
	*)
		fail "there is no ready-made askclean download for the ${ac_uname_m} processor yet (only 64-bit Intel/AMD and 64-bit ARM).
If Go is installed you can build it yourself:
  go install github.com/${REPO}/cmd/askclean@latest"
		;;
	esac

	# A Terminal running under Rosetta on an Apple silicon Mac reports
	# x86_64. Install the native ARM build instead; it is faster.
	if [ "$ac_os" = darwin ] && [ "$ac_arch" = amd64 ]; then
		if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null </dev/null || true)" = 1 ]; then
			ac_arch=arm64
		fi
	fi
}

# check_os_version stops, before anything is downloaded, on a system older
# than the Go version askclean is built with supports: askclean would not
# start there. An unreadable version number is not a reason to stop.
check_os_version() {
	case "$ac_os" in
	darwin)
		ac_osver=$(sw_vers -productVersion 2>/dev/null </dev/null || true)
		ac_major="${ac_osver%%.*}"
		case "$ac_major" in
		"" | *[!0-9]*) return 0 ;;
		esac
		if [ "$ac_major" -lt 11 ]; then
			fail "askclean needs macOS 11 Big Sur or newer, and this Mac has macOS ${ac_osver}. Nothing was installed."
		fi
		;;
	linux)
		ac_osver=$(uname -r 2>/dev/null </dev/null || true)
		ac_major="${ac_osver%%.*}"
		ac_minor=0
		case "$ac_osver" in
		*.*)
			ac_minor="${ac_osver#*.}"
			ac_minor="${ac_minor%%[!0-9]*}"
			;;
		esac
		case "$ac_major" in
		"" | *[!0-9]*) return 0 ;;
		esac
		if [ -z "$ac_minor" ]; then
			ac_minor=0
		fi
		if [ "$ac_major" -lt 3 ] || { [ "$ac_major" -eq 3 ] && [ "$ac_minor" -lt 2 ]; }; then
			fail "askclean needs Linux kernel 3.2 or newer, and this system has ${ac_osver}. Nothing was installed."
		fi
		;;
	esac
}

# pick_downloader sets ac_dl to curl, wget or, on FreeBSD, fetch.
pick_downloader() {
	ac_wget_https_only=0
	if has curl; then
		ac_dl=curl
	elif has wget; then
		ac_dl=wget
		# GNU wget can refuse to follow a redirect to plain http; the small
		# BusyBox wget does not know the option.
		if wget --help 2>&1 | grep -q -- '--https-only'; then
			ac_wget_https_only=1
		fi
	elif [ "$ac_os" = freebsd ] && has fetch; then
		# FreeBSD's own fetch(1), which every FreeBSD system has. Only used
		# on FreeBSD: a command called fetch elsewhere may be something else.
		ac_dl=fetch
	elif [ "$ac_os" = freebsd ]; then
		fail "none of fetch, curl or wget is installed. Install one of them (for example: pkg install curl) and run this again."
	else
		fail "neither curl nor wget is installed. Install one of them and run this again."
	fi
}

# bsd_fetch URL FILE downloads URL into FILE with FreeBSD's fetch(1), which
# checks certificates by default. Unlike curl and wget it cannot be told to
# refuse a redirect to plain http, so it runs verbosely with its report in
# FILE.log, and a download that was redirected anywhere but https is thrown
# away.
bsd_fetch() {
	ac_log="$2.log"
	# "command" so that a shell function of the same name can never be used.
	if ! command fetch -v -o "$2" "$1" </dev/null >/dev/null 2>"$ac_log"; then
		# Show fetch's own error line (such as "Not Found"), not its chatter.
		grep '^fetch: ' "$ac_log" >&2 || true
		return 1
	fi
	if sed -n 's/^.*redirect to[[:space:]]*//p' "$ac_log" | grep -v -i -e '^https://' -e '^/' >/dev/null; then
		rm -f "$2"
		printf 'askclean installer: %s was redirected away from https, so the download was not used.\n' "$1" >&2
		return 1
	fi
	return 0
}

# download URL FILE downloads URL into FILE. It returns non-zero on any error,
# including HTTP errors such as 404.
download() {
	if [ "$ac_dl" = curl ]; then
		curl --proto '=https' --tlsv1.2 --fail --silent --show-error --location \
			--retry 3 --output "$2" "$1" </dev/null
	elif [ "$ac_dl" = fetch ]; then
		bsd_fetch "$1" "$2"
	elif [ "$ac_wget_https_only" = 1 ]; then
		wget --https-only -q -O "$2" "$1" </dev/null
	else
		wget -q -O "$2" "$1" </dev/null
	fi
}

# valid_tag TAG succeeds if TAG looks like a release tag (v1.2.3, v1.2.3-rc.1).
# This also guarantees the tag is safe to put into a URL and a file name.
valid_tag() {
	case "$1" in
	v[0-9]*) ;;
	*) return 1 ;;
	esac
	case "$1" in
	*[!0-9A-Za-z.+-]*) return 1 ;;
	esac
	return 0
}

# latest_from_redirect prints the tag that github.com/.../releases/latest
# redirects to. It is the fallback for when the GitHub API refuses (it allows
# 60 requests an hour per network address).
latest_from_redirect() {
	if [ "$ac_dl" = curl ]; then
		ac_final=$(curl --proto '=https' --tlsv1.2 --fail --silent --location --head \
			--output /dev/null --write-out '%{url_effective}' "${GITHUB}/releases/latest" </dev/null) || return 1
	elif [ "$ac_dl" = fetch ]; then
		# fetch -v reports each redirect as "302 redirect to <url>".
		bsd_fetch "${GITHUB}/releases/latest" "$ac_tmp/latest.html" || return 1
		ac_final=$(sed -n 's/^.*redirect to[[:space:]]*\([^[:space:]]*\).*/\1/p' "$ac_tmp/latest.html.log" |
			tail -n 1 | tr -d '\r')
	else
		ac_final=$(wget -S --spider "${GITHUB}/releases/latest" </dev/null 2>&1 |
			sed -n 's/^[[:space:]]*[Ll]ocation:[[:space:]]*\([^[:space:]]*\).*/\1/p' |
			tail -n 1 | tr -d '\r') || return 1
	fi
	printf '%s\n' "${ac_final##*/}"
}

# resolve_version sets ac_tag (v1.2.3) and ac_version (1.2.3).
resolve_version() {
	ac_want="${ASKCLEAN_VERSION:-}"
	case "$ac_want" in
	"" | latest)
		ac_tag=""
		if download "$API_LATEST" "$ac_tmp/latest.json" 2>/dev/null; then
			ac_tag=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$ac_tmp/latest.json" | head -n 1)
		fi
		if ! valid_tag "$ac_tag"; then
			ac_tag=$(latest_from_redirect 2>/dev/null || true)
		fi
		if ! valid_tag "$ac_tag"; then
			fail "could not find the latest askclean release on GitHub.
Check your internet connection, or pick a version from ${GITHUB}/releases and run:
  $(oneliner ASKCLEAN_VERSION=v1.2.3)"
		fi
		;;
	v*) ac_tag="$ac_want" ;;
	*) ac_tag="v$ac_want" ;;
	esac
	if ! valid_tag "$ac_tag"; then
		fail "ASKCLEAN_VERSION=${ac_want} is not a version number like v1.2.3"
	fi
	ac_version="${ac_tag#v}"
}

# pick_hasher sets ac_hasher to a command that can compute SHA-256, or fails.
pick_hasher() {
	if has sha256sum; then
		ac_hasher=sha256sum
	elif has shasum; then
		ac_hasher=shasum
	elif has sha256; then
		ac_hasher=sha256
	elif has openssl; then
		ac_hasher=openssl
	else
		fail "no SHA-256 tool found (sha256sum, shasum, sha256 or openssl), so the download cannot be checked.
Nothing was installed. Install one of those tools and run this again."
	fi
}

# sha256_of FILE prints the lowercase SHA-256 of FILE.
sha256_of() {
	case "$ac_hasher" in
	sha256sum) sha256sum "$1" | awk '{ print $1 }' ;;
	shasum) shasum -a 256 "$1" | awk '{ print $1 }' ;;
	sha256) sha256 -q "$1" ;;
	openssl) openssl dgst -sha256 "$1" | awk '{ print $NF }' ;;
	esac | tr 'A-F' 'a-f'
}

# is_sha256 VALUE succeeds if VALUE is 64 lowercase hex characters.
is_sha256() {
	case "$1" in
	"" | *[!0-9a-f]*) return 1 ;;
	esac
	[ "${#1}" -eq 64 ]
}

# verify_checksum checks the downloaded archive against checksums.txt.
verify_checksum() {
	ac_expected=$(awk -v name="$ac_archive" '$2 == name || $2 == ("*" name) { print $1; exit }' "$ac_tmp/checksums.txt" | tr 'A-F' 'a-f')
	if ! is_sha256 "$ac_expected"; then
		fail "checksums.txt from ${ac_base} has no valid entry for ${ac_archive}. Nothing was installed."
	fi
	ac_actual=$(sha256_of "$ac_tmp/$ac_archive")
	if ! is_sha256 "$ac_actual"; then
		fail "could not compute the SHA-256 checksum of ${ac_archive} with ${ac_hasher}. Nothing was installed."
	fi
	if [ "$ac_actual" != "$ac_expected" ]; then
		fail "checksum mismatch for ${ac_archive}: the download is damaged or was changed on the way.
  expected: ${ac_expected}
  got:      ${ac_actual}
Nothing was installed. Please try again later."
	fi
}

# resolve_install_dir sets ac_dir to the absolute folder to install into.
resolve_install_dir() {
	ac_dir="${ASKCLEAN_INSTALL_DIR:-}"
	if [ -z "$ac_dir" ]; then
		if [ -z "${HOME:-}" ]; then
			fail "HOME is not set. Choose a folder with ASKCLEAN_INSTALL_DIR=/full/path"
		fi
		ac_dir="${HOME}/.local/bin"
	fi
	# Accept a quoted "~/bin", which the shell did not expand. (The quoted ~
	# below is the literal character on purpose.)
	# shellcheck disable=SC2088
	case "$ac_dir" in
	"~" | "~/"*)
		if [ -z "${HOME:-}" ]; then
			fail "HOME is not set, so ${ac_dir} cannot be used. Choose a folder with ASKCLEAN_INSTALL_DIR=/full/path"
		fi
		case "$ac_dir" in
		"~") ac_dir="$HOME" ;;
		*) ac_dir="${HOME}/${ac_dir#"~/"}" ;;
		esac
		;;
	esac
	case "$ac_dir" in
	/*) ;;
	*) fail "ASKCLEAN_INSTALL_DIR must be a full path that starts with / (got: ${ac_dir})" ;;
	esac
	while [ "${#ac_dir}" -gt 1 ] && [ "${ac_dir%/}" != "$ac_dir" ]; do
		ac_dir="${ac_dir%/}"
	done
}

# install_binary copies the checked program into ac_dir as ac_dest.
install_binary() {
	# The $HOME is printed for the person to copy, so it must not expand here.
	# shellcheck disable=SC2016
	ac_no_write="cannot write to ${ac_dir}. This installer never uses sudo.
Choose a folder you own, for example:
  $(oneliner 'ASKCLEAN_INSTALL_DIR="$HOME/bin"')"
	if ! mkdir -p "$ac_dir" 2>/dev/null; then
		fail "$ac_no_write"
	fi
	if [ ! -d "$ac_dir" ] || [ ! -w "$ac_dir" ]; then
		fail "$ac_no_write"
	fi
	ac_dest="${ac_dir}/askclean"
	if [ -d "$ac_dest" ]; then
		fail "${ac_dest} is a folder, so askclean cannot be installed there. Nothing was changed."
	fi
	# Copy next to the destination, then rename over it in one step. A
	# running askclean keeps working, an interrupted install never leaves a
	# half-written program behind, and macOS sees a new file rather than a
	# signed program changed in place (which it would refuse to run).
	# mktemp creates the file itself, so nothing else can be waiting there.
	ac_partial=$(mktemp "${ac_dir}/.askclean-install.XXXXXXXX" 2>/dev/null) || ac_partial=""
	if [ -z "$ac_partial" ] || [ -L "$ac_partial" ] || [ ! -f "$ac_partial" ]; then
		ac_partial=""
		fail "$ac_no_write"
	fi
	cp "$ac_bin" "$ac_partial" || fail "could not copy askclean into ${ac_dir}"
	chmod 755 "$ac_partial" || fail "could not make ${ac_partial} executable"
	mv -f "$ac_partial" "$ac_dest" || fail "could not move askclean into place at ${ac_dest}"
	ac_partial=""
}

# print_path_help explains how to put ac_dir on PATH for the user's shell.
print_path_help() {
	# Show $HOME rather than the expanded home folder when possible.
	ac_show="$ac_dir"
	if [ -n "${HOME:-}" ] && [ "$HOME" != / ]; then
		case "$ac_dir" in
		"$HOME"/*)
			# A literal $HOME is wanted in the printed line.
			# shellcheck disable=SC2016
			ac_show='$HOME'"${ac_dir#"$HOME"}"
			;;
		esac
	fi
	say ""
	say "${ac_dir} is not on your PATH yet, so typing askclean will not find it."
	case "$ac_dir" in
	*[\'\"\\\$\`]*)
		# Quote characters in the folder name would break a copy-paste line.
		say "Add ${ac_dir} to your PATH in your shell's settings, then open a new terminal window."
		return 0
		;;
	esac
	ac_shell="${SHELL:-sh}"
	ac_shell="${ac_shell##*/}"
	# Every ~ below is only printed for the person to copy, so it must not
	# expand here.
	# shellcheck disable=SC2088
	case "$ac_shell" in
	zsh)
		ac_rc="~/.zshrc"
		say "To fix that for zsh, run this once:"
		say ""
		say "  echo 'export PATH=\"${ac_show}:\$PATH\"' >> ${ac_rc}"
		;;
	bash)
		# Most Linux terminals start bash as a non-login shell, which reads
		# ~/.bashrc. Terminal on macOS starts a login shell, which reads only
		# the first of ~/.bash_profile, ~/.bash_login and ~/.profile that
		# exists; a new ~/.bash_profile would make it stop reading an
		# existing ~/.profile, so the line goes into the file bash reads now.
		ac_rc="~/.bashrc"
		if [ "$ac_os" = darwin ]; then
			ac_rc=$(bash_login_file)
		fi
		say "To fix that for bash, run this once:"
		say ""
		say "  echo 'export PATH=\"${ac_show}:\$PATH\"' >> ${ac_rc}"
		;;
	fish)
		say "To fix that for fish, run this once in fish:"
		say ""
		say "  fish_add_path \"${ac_show}\""
		;;
	csh | tcsh)
		# tcsh reads ~/.tcshrc if it exists and ~/.cshrc otherwise.
		ac_rc="~/.cshrc"
		if [ "$ac_shell" = tcsh ] && [ -n "${HOME:-}" ] && [ -e "${HOME}/.tcshrc" ]; then
			ac_rc="~/.tcshrc"
		fi
		say "To fix that for ${ac_shell}, run this once in ${ac_shell}:"
		say ""
		say "  echo 'set path = (\"${ac_show}\" \$path)' >> ${ac_rc}"
		;;
	*)
		ac_rc="~/.profile"
		say "To fix that, run this once:"
		say ""
		say "  echo 'export PATH=\"${ac_show}:\$PATH\"' >> ${ac_rc}"
		;;
	esac
	say ""
	say "Then open a new terminal window. Until then you can run it as: ${ac_dest}"
}

# bash_login_file prints, as ~/name, the file a bash login shell reads: the
# first of ~/.bash_profile, ~/.bash_login and ~/.profile that exists, or
# ~/.bash_profile when there is none.
bash_login_file() {
	for ac_f in .bash_profile .bash_login .profile; do
		if [ -n "${HOME:-}" ] && [ -e "${HOME}/${ac_f}" ]; then
			# shellcheck disable=SC2088
			printf '~/%s\n' "$ac_f"
			return 0
		fi
	done
	# shellcheck disable=SC2088
	printf '~/.bash_profile\n'
}

main() {
	case "${1:-}" in
	-h | --help)
		usage
		return 0
		;;
	"") ;;
	*) fail "unknown option: $1 (try --help)" ;;
	esac

	for ac_tool in uname tar awk sed tr mktemp; do
		has "$ac_tool" || fail "the '${ac_tool}' command is missing; it is needed to install askclean."
	done

	detect_platform
	check_os_version
	pick_downloader
	pick_hasher
	resolve_install_dir

	ac_tmp=$(mktemp -d 2>/dev/null || mktemp -d -t askclean-install.XXXXXXXX) ||
		fail "could not create a temporary folder"
	if [ -z "$ac_tmp" ] || [ ! -d "$ac_tmp" ]; then
		ac_tmp=""
		fail "could not create a temporary folder"
	fi

	resolve_version

	ac_archive="askclean_${ac_version}_${ac_os}_${ac_arch}.tar.gz"
	ac_base="${GITHUB}/releases/download/${ac_tag}"

	say "Installing askclean ${ac_tag} for ${ac_os}/${ac_arch}"
	say "  downloading ${ac_base}/${ac_archive}"
	if ! download "${ac_base}/${ac_archive}" "$ac_tmp/$ac_archive"; then
		fail "could not download ${ac_base}/${ac_archive}
Check your internet connection, and that version ${ac_tag} exists at ${GITHUB}/releases"
	fi
	if ! download "${ac_base}/checksums.txt" "$ac_tmp/checksums.txt"; then
		fail "could not download ${ac_base}/checksums.txt, so the download cannot be checked. Nothing was installed."
	fi

	verify_checksum
	say "  checksum OK (SHA-256 ${ac_actual})"

	mkdir "$ac_tmp/extract"
	if ! tar -xzf "$ac_tmp/$ac_archive" -C "$ac_tmp/extract" </dev/null; then
		fail "could not unpack ${ac_archive}. Nothing was installed."
	fi
	ac_bin="$ac_tmp/extract/askclean"
	if [ -L "$ac_bin" ] || [ ! -f "$ac_bin" ]; then
		fail "${ac_archive} does not contain the askclean program. Nothing was installed."
	fi

	install_binary

	say ""
	say "askclean was installed to ${ac_dest}"
	if ac_reported=$("$ac_dest" version </dev/null 2>&1); then
		if [ -n "$ac_reported" ]; then
			say "  ${ac_reported}"
		fi
	else
		warn "askclean was copied, but it did not start on this computer:
  ${ac_reported}
To remove it again: rm \"${ac_dest}\""
	fi

	ac_rc=""
	case ":${PATH:-}:" in
	*":${ac_dir}:"* | *":${ac_dir}/:"*)
		ac_found=$(command -v askclean 2>/dev/null || true)
		if [ -n "$ac_found" ] && [ "$ac_found" != "$ac_dest" ]; then
			say ""
			warn "another askclean at ${ac_found} comes first on your PATH, so typing askclean runs that one.
Remove it, or run this one as: ${ac_dest}"
		fi
		;;
	*)
		print_path_help
		;;
	esac

	say ""
	say "To uninstall later, delete ${ac_dest}"
	if [ -n "$ac_rc" ]; then
		say "and, if you added it, the PATH line in ${ac_rc}."
	fi
	say ""
	say "askclean never deletes anything without asking you first. Run: askclean"
}

main "$@"
