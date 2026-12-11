#!/usr/bin/env bash
# Builds a service's image, moves it to the account that runs it (apps on ser8,
# or what the service's deploy.conf names: another account, another machine)
# and restarts its Quadlet unit there.
# Runs as eno74 on ser8, from anywhere in the repository.
#
#   deploy/podman/deploy.sh study                 build, install, restart, health check
#   deploy/podman/deploy.sh study --dry-run       print what would run; changes nothing
#   deploy/podman/deploy.sh study --install-only  build and install, do not (re)start
#   deploy/podman/deploy.sh study --rollback      run the previous image again
#
# Layout per service (docs/containers.md):
#   deploy/podman/<service>/Containerfile      the image; build context is the repository root
#   deploy/podman/<service>/<unit>.container   the Quadlet unit, run as <unit>.service
#   deploy/podman/<service>/deploy.conf        IMAGE, HEALTH_URL or HEALTH_CMD, and optionally
#                                              TARGET, RUN_AS, BUILD_ON, REQUIRED,
#                                              REQUIRED_SECRETS, FILES, USER_UNITS, REPLACES
#                                              (study/deploy.conf says what study sets; the
#                                              others are described where they are read)
#
# Image tags in the target account: <IMAGE>:current (what the unit runs) and
# <IMAGE>:previous (what --rollback goes back to). Older images are removed.
#
# This script never reads, copies or prints an environment file, a key, a
# secret or a data directory; it only checks that the paths in REQUIRED and the
# podman secrets in REQUIRED_SECRETS exist.
#
# Environment:
#   DEPLOY_TARGET  ssh destination of the account, instead of deploy.conf's
#                  TARGET (default apps@localhost); "local" builds here and
#                  runs the remote part as the current user, for tests
set -euo pipefail

usage() {
	echo "usage: deploy/podman/deploy.sh <service> [--dry-run] [--install-only | --rollback] [--allow-dirty]" >&2
	exit 2
}

service= dry=0 mode=deploy allow_dirty=0
for arg in "$@"; do
	case $arg in
	--dry-run) dry=1 ;;
	--install-only) mode=install ;;
	--rollback) mode=rollback ;;
	--allow-dirty) allow_dirty=1 ;;
	-*) usage ;;
	*) [ -z "$service" ] || usage; service=$arg ;;
	esac
done
[ -n "$service" ] || usage
case $service in *[!a-z0-9-]* | -*) echo "deploy: bad service name: $service" >&2; exit 2 ;; esac

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
dir=$root/deploy/podman/$service
[ -f "$dir/deploy.conf" ] || { echo "deploy: no $dir/deploy.conf" >&2; exit 2; }
IMAGE= HEALTH_URL= HEALTH_CMD= REQUIRED= REQUIRED_SECRETS= REPLACES= TARGET= RUN_AS= BUILD_ON= FILES= USER_UNITS=
# shellcheck source=/dev/null
. "$dir/deploy.conf"
[ -n "$IMAGE" ] && [ -n "$HEALTH_URL$HEALTH_CMD" ] || { echo "deploy: deploy.conf needs IMAGE and HEALTH_URL or HEALTH_CMD" >&2; exit 2; }
shopt -s nullglob
quadlets=("$dir"/*.container)
[ "${#quadlets[@]}" -eq 1 ] || { echo "deploy: need exactly one .container file in $dir" >&2; exit 2; }
quadlet=${quadlets[0]}
unit=$(basename "$quadlet" .container).service
target=${DEPLOY_TARGET:-${TARGET:-apps@localhost}}
# local: one account builds and runs, whatever deploy.conf says.
if [ "$target" = local ]; then RUN_AS= BUILD_ON=; fi
case $RUN_AS in *[!a-z0-9_-]*) echo "deploy: bad RUN_AS: $RUN_AS" >&2; exit 2 ;; esac
case $BUILD_ON in '' | target) ;; *) echo "deploy: BUILD_ON is 'target' or not set" >&2; exit 2 ;; esac
# What goes where under the target's home: the Quadlet unit and the files it
# names (FILES) next to each other, plain systemd user units (USER_UNITS) apart.
installs=("$quadlet:.config/containers/systemd")
for f in $FILES; do installs+=("$dir/$f:.config/containers/systemd"); done
for f in $USER_UNITS; do installs+=("$dir/$f:.config/systemd/user"); done
for i in "${installs[@]}"; do
	[ -f "${i%%:*}" ] || { echo "deploy: no ${i%%:*} (named in deploy.conf)" >&2; exit 2; }
done

# host SCRIPT: runs SCRIPT on the target's host, as the account ssh logs in as
# (stdin is passed on).
host() {
	if [ "$target" = local ]; then
		bash -c "$1"
	else
		ssh -o BatchMode=yes "$target" "$1"
	fi
}
# remote SCRIPT: runs SCRIPT in the account that runs the service (stdin is
# passed on). That is the account ssh logs in as, unless deploy.conf names
# another one (RUN_AS): one without a login, reached with sudo. $as_account,
# put before a command in a host script, runs that command as it: from /, and
# with its runtime directory, where podman and systemctl --user look for its
# user manager. The login's shell there is bash.
as_account=
[ -z "$RUN_AS" ] || as_account="sudo -n -H -u $RUN_AS env -C / XDG_RUNTIME_DIR=/run/user/\$(id -u $RUN_AS)"
remote() {
	if [ -n "$RUN_AS" ]; then
		host "$as_account bash -c $(printf %q "$1")"
	else
		host "$1"
	fi
}

say() { printf 'deploy: %s\n' "$*" >&2; }
step() {
	if [ "$dry" = 1 ]; then
		printf '[dry-run] %s\n' "$1" >&2
		return 0
	fi
	say "$1"
	return 1
}

# Checks that change nothing; they run in --dry-run too.
# The system unit this replaces must not hold the port when the unit starts.
if [ "$mode" != install ] && [ -n "$REPLACES" ] && systemctl is-active --quiet "$REPLACES"; then
	echo "deploy: system unit $REPLACES is still active; cut over first (docs/containers.md) or use --install-only" >&2
	[ "$dry" = 1 ] || exit 1
fi
if [ -n "$REQUIRED" ]; then
	remote "
		missing=0
		for p in $REQUIRED; do [ -e \"\$HOME/\$p\" ] || { echo \"deploy: missing \$HOME/\$p (in $target)\" >&2; missing=1; }; done
		exit \$missing" || [ "$dry" = 1 ] || exit 1
fi
if [ -n "$REQUIRED_SECRETS" ]; then
	remote "
		missing=0
		for s in $REQUIRED_SECRETS; do podman secret exists \"\$s\" || { echo \"deploy: missing podman secret \$s (in $target)\" >&2; missing=1; }; done
		exit \$missing" || [ "$dry" = 1 ] || exit 1
fi

# One try: the URL answers 200, or the command succeeds in the target account.
healthy() {
	if [ -n "$HEALTH_URL" ]; then
		curl -fs -o /dev/null --max-time 2 "$HEALTH_URL"
	else
		remote "$HEALTH_CMD" > /dev/null 2>&1 < /dev/null
	fi
}

health() {
	local i what=${HEALTH_URL:-$HEALTH_CMD}
	step "health check $what (up to 60 s)" && return 0
	for i in $(seq 60); do
		if healthy; then
			say "healthy after ${i} s"
			return 0
		fi
		sleep 1
	done
	say "health check failed: $what; last log lines:"
	remote "systemctl --user --no-pager status $unit | head -5; journalctl --user -u $unit -n 30 --no-pager" >&2 || true
	say "to go back: deploy/podman/deploy.sh $service --rollback"
	return 1
}

restart() {
	step "systemctl --user restart $unit (in $target)" || remote "systemctl --user restart $unit"
}

if [ "$mode" = rollback ]; then
	step "in $target: $IMAGE:previous becomes :current, :current becomes :previous" || remote "
		set -e
		podman image exists $IMAGE:previous || { echo 'deploy: no $IMAGE:previous to roll back to' >&2; exit 1; }
		podman tag $IMAGE:current $IMAGE:rollback
		podman tag $IMAGE:previous $IMAGE:current
		podman tag $IMAGE:rollback $IMAGE:previous
		podman untag $IMAGE:rollback $IMAGE:rollback"
	restart
	health
	exit
fi

# 1. Build. The tag is the commit, so the tree must be what was committed.
commit=$(git -C "$root" rev-parse --short=12 HEAD)
tree=HEAD
if [ -n "$(git -C "$root" status --porcelain)" ]; then
	if [ "$allow_dirty" != 1 ]; then
		echo "deploy: uncommitted changes; commit them or pass --allow-dirty" >&2
		[ "$dry" = 1 ] || exit 1
	fi
	commit=$commit-dirty
	# What BUILD_ON=target sends instead of HEAD: the tracked files as they are
	# now, as a commit that nothing refers to. Files git does not track stay here.
	if [ "$BUILD_ON" = target ]; then
		tree=$(git -C "$root" stash create)
		tree=${tree:-HEAD}
	fi
fi
tag=$IMAGE:$commit
if [ "$BUILD_ON" = target ]; then
	# On the target's host (it is another architecture than this one), by the
	# account ssh logs in as, from the tracked files. That host runs nothing
	# but this service, so only the time is bounded.
	step "git archive $tree | (in $target) timeout 3600 podman build --pull=newer -f deploy/podman/$service/Containerfile -t $tag" || git -C "$root" archive "$tree" | host "
		set -e
		context=\$(mktemp -d)
		trap 'rm -rf \"\$context\"' EXIT
		tar -x -C \"\$context\"
		timeout -k 30 3600 podman build --pull=newer -f \"\$context/deploy/podman/$service/Containerfile\" -t $tag \"\$context\""
else
	build=(podman build --pull=newer -f "$dir/Containerfile" -t "$tag" "$root")
	# ser8 also runs production: bound the build when guard is there.
	if command -v guard > /dev/null; then build=(guard -t 1800 -m 6000 -p 300 -- "${build[@]}"); fi
	step "${build[*]}" || "${build[@]}"
fi

# 2. Move the image to the account that runs it and tag it current.
if [ "$BUILD_ON" != target ]; then
	step "podman save $tag | (in $target) podman load" || podman save "$tag" | remote "podman load -q"
elif [ -n "$RUN_AS" ]; then
	step "in $target: podman save $tag | (as $RUN_AS) podman load; podman rmi $tag (the copy of the account that built it)" || host "
		set -e -o pipefail
		podman save $tag | $as_account podman load -q
		podman rmi $tag > /dev/null"
fi
step "in $target: $IMAGE:current becomes :previous, $tag becomes :current; other tags of $IMAGE removed" || remote "
	set -e
	# Every version of $IMAGE, read before the old :previous loses its name to the retag.
	ids=\$(podman images -q --filter reference=$IMAGE | sort -u)
	if podman image exists $IMAGE:current; then podman tag $IMAGE:current $IMAGE:previous; fi
	podman tag $tag $IMAGE:current
	# The list holds every name of each matching image; untag IMAGE NAME removes
	# that one name (untag IMAGE alone would remove all of them).
	for t in \$(podman images --format '{{.Repository}}:{{.Tag}}' --filter reference=$IMAGE); do
		case \$t in $IMAGE:current | $IMAGE:previous) ;; $IMAGE:*) podman untag \$t \$t ;; esac
	done
	# Only the versions of $IMAGE left without a name; not 'podman image prune', which would also
	# remove every other unnamed image (with DEPLOY_TARGET=local, the build cache).
	for id in \$ids; do
		if [ \"\$(podman image inspect --format '{{len .RepoTags}}' \$id)\" = 0 ]; then podman rmi \$id > /dev/null; fi
	done"
# With DEPLOY_TARGET=local the image store is the same one and the tag is gone
# already; with BUILD_ON=target there is no copy here.
[ "$target" = local ] || [ "$BUILD_ON" = target ] || step "podman rmi $tag (local copy)" || podman rmi "$tag" > /dev/null

# 3. Install the unit and what belongs to it. Quadlet generates $unit from the
# .container file on daemon-reload. USER_UNITS are installed, never enabled.
for i in "${installs[@]}"; do
	step "install $(basename "${i%%:*}") into $target:~/${i##*:}/" || remote "
		set -e
		mkdir -p ~/${i##*:}
		cat > ~/${i##*:}/$(basename "${i%%:*}").new
		mv -f ~/${i##*:}/$(basename "${i%%:*}").new ~/${i##*:}/$(basename "${i%%:*}")" < "${i%%:*}"
done
step "systemctl --user daemon-reload (in $target)" || remote "
	set -e
	systemctl --user daemon-reload
	systemctl --user cat $unit > /dev/null"

if [ "$mode" = install ]; then
	say "installed $tag as $IMAGE:current; $unit not started"
	exit 0
fi

# 4. Restart and check.
restart
health
[ "$dry" = 1 ] || say "deployed $tag ($unit in $target)"
