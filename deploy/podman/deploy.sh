#!/usr/bin/env bash
# Builds a service's image, moves it to the apps account and restarts its
# Quadlet unit there. Runs as eno74 on ser8, from anywhere in the repository.
#
#   deploy/podman/deploy.sh study                 build, install, restart, health check
#   deploy/podman/deploy.sh study --dry-run       print what would run; changes nothing
#   deploy/podman/deploy.sh study --install-only  build and install, do not (re)start
#   deploy/podman/deploy.sh study --rollback      run the previous image again
#
# Layout per service (docs/containers.md):
#   deploy/podman/<service>/Containerfile      the image; build context is the repository root
#   deploy/podman/<service>/<unit>.container   the Quadlet unit, run as <unit>.service
#   deploy/podman/<service>/deploy.conf        IMAGE, HEALTH_URL, REQUIRED, REPLACES
#
# Image tags in the apps account: <IMAGE>:current (what the unit runs) and
# <IMAGE>:previous (what --rollback goes back to). Older images are removed.
#
# This script never reads, copies or prints an environment file, a key or a
# data directory; it only checks that the paths in REQUIRED exist.
#
# Environment:
#   DEPLOY_TARGET  ssh destination of the apps account (default apps@localhost);
#                  "local" runs the remote part as the current user, for tests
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
IMAGE= HEALTH_URL= REQUIRED= REPLACES=
# shellcheck source=/dev/null
. "$dir/deploy.conf"
[ -n "$IMAGE" ] && [ -n "$HEALTH_URL" ] || { echo "deploy: deploy.conf needs IMAGE and HEALTH_URL" >&2; exit 2; }
shopt -s nullglob
quadlets=("$dir"/*.container)
[ "${#quadlets[@]}" -eq 1 ] || { echo "deploy: need exactly one .container file in $dir" >&2; exit 2; }
quadlet=${quadlets[0]}
unit=$(basename "$quadlet" .container).service
target=${DEPLOY_TARGET:-apps@localhost}

# remote SCRIPT: runs SCRIPT in the apps account (stdin is passed on).
remote() {
	if [ "$target" = local ]; then
		bash -c "$1"
	else
		ssh -o BatchMode=yes "$target" "$1"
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

health() {
	step "health check $HEALTH_URL (up to 60 s)" && return 0
	local i
	for i in $(seq 60); do
		if curl -fs -o /dev/null --max-time 2 "$HEALTH_URL"; then
			say "healthy after ${i} s"
			return 0
		fi
		sleep 1
	done
	say "no answer from $HEALTH_URL; last log lines:"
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
if [ -n "$(git -C "$root" status --porcelain)" ]; then
	if [ "$allow_dirty" != 1 ]; then
		echo "deploy: uncommitted changes; commit them or pass --allow-dirty" >&2
		[ "$dry" = 1 ] || exit 1
	fi
	commit=$commit-dirty
fi
tag=$IMAGE:$commit
build=(podman build --pull=newer -f "$dir/Containerfile" -t "$tag" "$root")
# ser8 also runs production: bound the build when guard is there.
if command -v guard > /dev/null; then build=(guard -t 1800 -m 6000 -p 300 -- "${build[@]}"); fi
step "${build[*]}" || "${build[@]}"

# 2. Move the image to the apps account and tag it current.
step "podman save $tag | (in $target) podman load" || podman save "$tag" | remote "podman load -q"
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
# With DEPLOY_TARGET=local the image store is the same one and the tag is gone already.
[ "$target" = local ] || step "podman rmi $tag (local copy)" || podman rmi "$tag" > /dev/null

# 3. Install the unit. Quadlet generates $unit from it on daemon-reload.
step "install $(basename "$quadlet") into $target:~/.config/containers/systemd/ and daemon-reload" || remote "
	set -e
	mkdir -p ~/.config/containers/systemd
	cat > ~/.config/containers/systemd/$(basename "$quadlet").new
	mv -f ~/.config/containers/systemd/$(basename "$quadlet").new ~/.config/containers/systemd/$(basename "$quadlet")
	systemctl --user daemon-reload
	systemctl --user cat $unit > /dev/null" < "$quadlet"

if [ "$mode" = install ]; then
	say "installed $tag as $IMAGE:current; $unit not started"
	exit 0
fi

# 4. Restart and check.
restart
health
[ "$dry" = 1 ] || say "deployed $tag ($unit in $target)"
