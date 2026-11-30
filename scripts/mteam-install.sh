#!/bin/sh
# mteam runs this after it lands a modelpick version (.mteam/profile.json,
# "install"; mteam docs/interfaces.md, "Installs"), from a detached checkout
# of that version, with MTEAM_INSTALL_VERSION (the commit) and
# MTEAM_INSTALL_PREVIOUS in the environment.
#
#   staging:    build modelpick into a temp dir and run it. Nothing installed
#               is touched.
#   production: install it as `bash scripts/deploy-local.sh` does, into
#               $MODELPICK_INSTALL_DIR (default $HOME/.local/bin): built to a
#               temp file next to the target, then renamed into place, never
#               overwritten in place (macOS kills a signed binary overwritten
#               in place). Then prove the installed binary is the build: the
#               same bytes, and a `version` that matches. Then kickstart each
#               launchd job that runs the installed `modelpick ui` (found by a
#               label ending in modelpick-ui; MODELPICK_INSTALL_UI_LABEL
#               names labels instead, empty for none) and wait until it has a
#               new pid and its port answers. A non-zero exit makes mteam
#               revert the landing and reinstall the previous version with
#               that version's own script.
#
# It never reads or writes ~/.config/modelpick or a key file: every binary it
# runs gets a throwaway HOME, and it runs only `version` and `help`. The UI is
# restarted only through `launchctl kickstart -k`, never by signalling a pid.
set -eu

env=${1:-}
case $env in
staging | production) ;;
*)
	echo "usage: mteam-install.sh staging|production" >&2
	exit 2
	;;
esac

cd "$(dirname "$0")/.."

scratch=$(mktemp -d "${TMPDIR:-/tmp}/modelpick-install.XXXXXX")
trap 'rm -rf "$scratch"' EXIT
mkdir "$scratch/home"

fail() {
	echo "mteam-install $env: $*" >&2
	exit 1
}

# run_ro <binary> <args>: runs a modelpick binary with a throwaway HOME.
run_ro() {
	bin=$1
	shift
	HOME="$scratch/home" XDG_CONFIG_HOME="$scratch/home/.config" "$bin" "$@"
}

# smoke <binary>: prints its version line, or fails if it does not run.
smoke() {
	out=$(run_ro "$1" version) || fail "$1 version failed"
	case $out in
	"modelpick "*) ;;
	*) fail "$1 version printed '$out'" ;;
	esac
	run_ro "$1" help >/dev/null || fail "$1 help failed"
	printf '%s\n' "$out"
}

# restart_ui <installed binary>: kickstarts each launchd job whose program is
# that binary and which runs `ui`, then waits for a new pid and for
# its port to answer (any HTTP status: without the token the page says 401).
# MODELPICK_INSTALL_UI_TRIES (default 60, half a second each) bounds the wait.
restart_ui() {
	command -v launchctl >/dev/null 2>&1 || return 0
	labels=${MODELPICK_INSTALL_UI_LABEL-$(launchctl list 2>/dev/null | awk '$3 ~ /modelpick-ui$/ { print $3 }')}
	for label in $labels; do
		service="gui/$(id -u)/$label"
		info=$(launchctl print "$service" 2>/dev/null) || continue
		program=$(printf '%s\n' "$info" | awk '$1 == "program" && $2 == "=" { print $3; exit }')
		[ "$program" = "$1" ] || continue
		printf '%s\n' "$info" | awk '$1 == "ui" { f = 1 } END { exit !f }' || continue
		port=$(printf '%s\n' "$info" | awk '$1 == "--port" { getline; print $1; exit }')
		before=$(printf '%s\n' "$info" | awk '$1 == "pid" && $2 == "=" { print $3; exit }')
		launchctl kickstart -k "$service" || fail "kickstart $service failed"
		i=0
		tries=${MODELPICK_INSTALL_UI_TRIES:-60}
		while [ $i -lt "$tries" ]; do
			now=$(launchctl print "$service" 2>/dev/null | awk '$1 == "pid" && $2 == "=" { print $3; exit }')
			if [ -n "$now" ] && [ "$now" != "$before" ]; then
				[ -z "$port" ] && break
				code=$(curl -s --noproxy '*' -o /dev/null -w '%{http_code}' --max-time 2 "http://127.0.0.1:$port/" 2>/dev/null || true)
				[ -n "$code" ] && [ "$code" != 000 ] && break
			fi
			i=$((i + 1))
			sleep 0.5
		done
		[ $i -lt "$tries" ] || fail "$service did not come back (pid $before -> ${now:-none}, port ${port:-none}) after $tries tries"
		echo "production: $service restarted, pid ${now}, port ${port:-none} answers"
	done
}

case $env in
staging)
	go build -o "$scratch/modelpick" ./cmd/modelpick || fail "build failed"
	got=$(smoke "$scratch/modelpick")
	echo "staging: built and ran $got"
	;;
production)
	bash scripts/deploy-local.sh || fail "deploy-local.sh failed"
	dir=${MODELPICK_INSTALL_DIR:-$HOME/.local/bin}
	built=cmd/modelpick/modelpick
	cmp -s "$built" "$dir/modelpick" || fail "$dir/modelpick is not the build of this version"
	want=$(smoke "$built")
	got=$(smoke "$dir/modelpick")
	[ "$got" = "$want" ] || fail "installed reports '$got', the build '$want'"
	# A build with VCS info reports DATE-HASH6 (a build from a git worktree has
	# none and says "dev"; a tagged one says vN.N.N); then the hash must be
	# the commit mteam installs.
	short=$(printf '%.6s' "${MTEAM_INSTALL_VERSION:-}")
	case $got in
	"modelpick "[0-9]*-*)
		case $got in
		*"-$short"*) ;;
		*) [ -z "$short" ] || fail "installed reports '$got', not commit $MTEAM_INSTALL_VERSION" ;;
		esac
		;;
	esac
	restart_ui "$dir/modelpick"
	echo "production: $dir/modelpick runs $got"
	;;
esac
