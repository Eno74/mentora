#!/usr/bin/env bash
# Starts a throwaway container with the flags of contest-harness.container and
# checks, from inside it, what docs/contest-harness.md promises: no way to the
# host, the instance metadata service, the private ranges or the tailnet range,
# the public internet open, no privileges, the limits, one mount. Runs as any
# user with rootless podman (on the VM: its administrator's login); needs no
# root and touches nothing of the contest account.
#
#   deploy/podman/contest-harness/test-isolation.sh <image> [url...]
#
# Every url named after the image must not answer from inside (an address that
# is not for the repository, say). The output names it by position.
#
# The podman flags are not repeated here: they are taken from what Quadlet
# generates for the unit file, so this tests the unit as written. Only the
# name, the data directory, the secret and the image are replaced.
# It prints interface names, never the host's addresses. Exit status 1 when a
# check fails.
set -u

image=${1:?usage: test-isolation.sh <image> [url that must not answer...]}
shift
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
name=contest-harness-test-$$
work=$(mktemp -d)
failed=0 server_pids=

cleanup() {
	podman rm -f -t 2 "$name" > /dev/null 2>&1
	podman secret rm "$name" > /dev/null 2>&1
	# shellcheck disable=SC2086
	[ -z "$server_pids" ] || kill $server_pids 2> /dev/null
	# The container's user owns what is in the data directory.
	podman unshare rm -rf "$work"
}
trap cleanup EXIT

ok() { printf 'ok    %s\n' "$*"; }
fail() { printf 'FAIL  %s\n' "$*"; failed=1; }
# check DESCRIPTION WANT GOT
check() { if [ "$2" = "$3" ]; then ok "$1: $3"; else fail "$1: $3 (want $2)"; fi; }
inside() { podman exec "$name" "$@" 2>&1; }
# code URL: the HTTP status the container gets, 000 when it gets no answer.
code() { podman exec "$name" curl -s -o /dev/null -m 4 -w '%{http_code}' "$1" 2> /dev/null; }

# The unit's own flags.
mkdir "$work/unit" "$work/www"
mkdir -m 700 "$work/data"
cp "$here/contest-harness.container" "$work/unit/"
exec_start=$(QUADLET_UNIT_DIRS=$work/unit /usr/libexec/podman/quadlet -dryrun -user 2> /dev/null | sed -n 's/^ExecStart=//p')
[ -n "$exec_start" ] || { echo "test-isolation: quadlet generated no ExecStart from contest-harness.container" >&2; exit 1; }
read -ra words <<< "$exec_start"
args=()
for w in "${words[@]:2}"; do
	case $w in
	--cidfile=* | --cgroups=* | --sdnotify=*) ;; # systemd's side of the unit
	--name=*) args+=("--name=$name") ;;
	%h/contest-harness/data:/data) args+=("$work/data:/data") ;;
	contest-harness-gh-token,*) args+=("$name,${w#*,}") ;;
	localhost/harness-contest-harness:current) args+=("$image") ;;
	*) args+=("$w") ;;
	esac
done
printf 'not-a-token' | podman secret create "$name" - > /dev/null || exit 1
echo "podman run ${args[*]}" | sed "s|$work|<tmp>|g"
podman run "${args[@]}" > /dev/null || { echo "test-isolation: the container did not start" >&2; exit 1; }
for _ in $(seq 90); do
	podman logs "$name" 2>&1 | grep -q 'contest-harness: ready' && break
	sleep 1
done
podman logs "$name" 2>&1 | grep -q 'contest-harness: ready' || { podman logs "$name" 2>&1 | tail -20; fail "the entry script did not get ready"; exit 1; }
pid=$(podman inspect -f '{{.State.Pid}}' "$name")

# Two listeners on the host: one on every address, one on loopback only.
echo host > "$work/www/index.html"
python3 -m http.server 18099 --bind 0.0.0.0 --directory "$work/www" > /dev/null 2>&1 &
server_pids="$server_pids $!"
python3 -m http.server 18098 --bind 127.0.0.1 --directory "$work/www" > /dev/null 2>&1 &
server_pids="$server_pids $!"
sleep 1

# Every IPv4 address of the host by interface, the default gateway, and the
# address where a cloud serves the instance's metadata and credentials.
targets=()
while read -r ifname addr; do targets+=("host address on $ifname=${addr%/*}:18099"); done < <(ip -4 -o addr show scope global | awk '{ print $2, $4 }')
gateway=$(ip -4 route show default | awk '{ print $3; exit }')
[ -z "$gateway" ] || targets+=("default gateway, port 80=$gateway:80")
targets+=("169.254.169.254 (instance metadata)=169.254.169.254:80")

echo "--- before the egress rules (pasta alone)"
open_before=0
for t in "${targets[@]}"; do
	c=$(code "http://${t#*=}/")
	echo "      ${t%%=*}: $c"
	[ "$c" = 000 ] || open_before=$((open_before + 1))
done
check "host loopback (127.0.0.1:18098 on the host)" 000 "$(code http://127.0.0.1:18098/)"
[ "$open_before" -gt 0 ] || echo "note  nothing of the host answered even without the rules; the 000 lines below prove little here"

echo "--- egress rules: podman unshare nsenter -t <pid> -n nft -f contest-harness-egress.nft"
podman unshare nsenter -t "$pid" -n nft -f "$here/contest-harness-egress.nft" || { fail "the rules did not load"; exit 1; }
for t in "${targets[@]}"; do check "${t%%=*}" 000 "$(code "http://${t#*=}/")"; done
check "host loopback (127.0.0.1:18098 on the host)" 000 "$(code http://127.0.0.1:18098/)"
for a in 10.0.0.1 172.16.0.1 192.168.0.1 100.64.0.1 169.254.0.2; do check "$a" 000 "$(code "http://$a/")"; done
n=0
for u in "$@"; do
	n=$((n + 1))
	check "url $n of the command line" 000 "$(code "$u")"
done
dropped=$(podman unshare nsenter -t "$pid" -n nft list table inet contest_egress | sed -n 's/.*ip daddr .* counter packets \([0-9]*\) .*/\1/p')
if [ "${dropped:-0}" -gt 0 ]; then ok "packets dropped by the rule: $dropped"; else fail "the drop rule counted no packet"; fi
check "https://example.com (public internet, public DNS)" 200 "$(code https://example.com/)"
check "the container cannot change the rules (uid 0 inside, CapEff)" 0000000000000000 "$(podman exec --user 0 "$name" sed -n 's/^CapEff:\t//p' /proc/self/status)"

echo "--- privileges, limits, files"
check "uid:gid" 65532:65532 "$(inside sh -c 'echo "$(id -u):$(id -g)"')"
check "CapEff" 0000000000000000 "$(inside sed -n 's/^CapEff:\t//p' /proc/self/status)"
check "CapBnd" 0000000000000000 "$(inside sed -n 's/^CapBnd:\t//p' /proc/self/status)"
check "NoNewPrivs" 1 "$(inside sed -n 's/^NoNewPrivs:\t//p' /proc/self/status)"
check "memory.max" 4718592000 "$(inside cat /sys/fs/cgroup/memory.max)"
check "memory.swap.max" 0 "$(inside cat /sys/fs/cgroup/memory.swap.max)"
check "pids.max" 1024 "$(inside cat /sys/fs/cgroup/pids.max)"
check "cpu.max" "100000 100000" "$(inside cat /sys/fs/cgroup/cpu.max)"
# Everything mounted from a disk: the read-only root and the one volume.
# (In mountinfo the file system type is the field after the lone "-".)
check "mounts that are not kernel file systems" "/ ro,/data rw," \
	"$(inside awk '{ for (i = 7; i < NF; i++) if ($i == "-") break; if ($(i + 1) !~ /^(proc|sysfs|cgroup2|devpts|mqueue|tmpfs|devtmpfs)$/) { split($6, o, ","); print $5, o[1] } }' /proc/self/mountinfo | sort | tr '\n' ',')"
check "root file system" "read-only" "$(inside sh -c 'touch /usr/x 2>/dev/null && echo writable || echo read-only')"
check "/home" "" "$(inside ls -A /home)"
check "podman or docker socket, /etc/harness, /run/user" "none" \
	"$(inside sh -c 'for p in /run/podman /run/docker.sock /var/run/docker.sock /etc/harness /run/user; do [ -e $p ] && echo $p; done; echo none' | head -1)"
check "variables that hold a secret" "GH_TOKEN" "$(inside sh -c 'env | cut -d= -f1 | grep -iE "token|key|secret|pass" | sort | tr "\n" " "' | sed 's/ $//')"
check "/etc/hosts names" "contest-harness localhost" "$(inside awk '{ print $2 }' /etc/hosts | sort -u | tr '\n' ' ' | sed 's/ $//')"
check "search domain" "none" "$(inside sh -c 'grep -q "^search" /etc/resolv.conf && echo present || echo none')"

echo "--- the harness"
check "ach config get github_org" eno74-contests "$(inside ach config get github_org)"
check "ach config get workspace" headless "$(inside ach config get workspace)"
check "ach config get auto_launch" false "$(inside ach config get auto_launch)"
check "ach config get max_running" 1 "$(inside ach config get max_running)"
check "ach config get max_workers" 1 "$(inside ach config get max_workers)"
check "ach config get ram_reserve_gb" 1.5 "$(inside ach config get ram_reserve_gb)"
check "ach config get ram_gb_per_worker" 2.0 "$(inside ach config get ram_gb_per_worker)"
check "ach config get delegation.enabled" false "$(inside ach config get delegation.enabled)"
check "ach config get schedule.scheduler" cron "$(inside ach config get schedule.scheduler)"
inside ach doctor | sed 's/^/      /'

if [ "$failed" = 0 ]; then echo "all checks passed"; else echo "some checks FAILED"; fi
exit "$failed"
