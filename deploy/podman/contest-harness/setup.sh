#!/usr/bin/env bash
# Prepares the contest VM for the contest-harness container: every step that
# needs root there, and nothing else. The VM is a machine of its own (Ubuntu
# 24.04) that runs only this container. Not for ser8: nothing of the contest
# harness is installed there. docs/contest-harness.md.
#
# It runs on the VM, as root, from a copy of this directory. From a checkout on
# ser8 (contest-vm is the VM's entry in ~/.ssh/config; its login has sudo):
#
#   git archive HEAD deploy/podman/contest-harness | ssh contest-vm 'rm -rf contest-harness-setup && mkdir contest-harness-setup && tar -x -C contest-harness-setup --strip-components=3'
#   ssh contest-vm sudo bash contest-harness-setup/setup.sh --dry-run   print what would change
#   ssh contest-vm sudo bash contest-harness-setup/setup.sh             make the changes
#
# What it changes, in this order. Every step first looks at what is there and
# does nothing when it is already so; a second run prints only "ok" lines.
#    1. Packages: podman, passt (pasta), uidmap, nftables, unattended-upgrades.
#    2. /etc/apt/apt.conf.d/52contest-harness-upgrades.conf (apt-upgrades.conf
#       here) and the apt timers: security updates every day, and a restart at
#       05:30 when an update needs one.
#    3. rpcbind off: nothing here mounts NFS, and it listens on every address.
#    4. The time zone: the timer's hours and the container's clock are local.
#    5. The account contest, uid 1006: no login shell, no password, no key.
#       Everything of the harness runs as it; an administrator reaches it with
#       sudo -u.
#    6. /etc/subuid and /etc/subgid: a range of 65536 ids for contest, when
#       useradd gave it none (rootless podman maps the container's users there).
#    7. /etc/harness/contest-egress.nft and
#       /etc/systemd/system/contest-egress.service, enabled and loaded: nothing
#       from uid 1006 to the instance metadata service and the rest of
#       link-local, to a private range (the VCN), to 100.64.0.0/10 or to the
#       host's loopback.
#    8. Linger for contest: its user manager starts at boot, and with it the
#       container. After 7, so the rules are there before the first start.
#    9. /home/contest/contest-harness/data (mode 700, contest): the directory
#       that becomes the container's only volume.
#   10. The podman secret contest-harness-gh-token, when there is none, holding
#       a placeholder: the unit does not start without the secret, and the
#       token is the owner's to make. A secret that exists is never read or
#       replaced.
# Then it checks the rules as contest, prints what it saw, and fails when that
# is not what the rules promise.
#
# It reads no secret and no token; the token and the model login are the
# owner's steps after this one (docs/contest-harness.md). To take it all back,
# terminate the VM.
set -euo pipefail

account=contest
uid=1006 # contest-egress.nft and contest-egress.service name this uid
home=/home/$account
zone=Asia/Seoul # the contest sites state their deadlines in this zone
packages="podman passt uidmap nftables unattended-upgrades"
secret=contest-harness-gh-token

usage() {
	echo "usage: sudo bash $0 [--dry-run]" >&2
	exit 2
}
dry=0
case $# in
0) ;;
1) [ "$1" = --dry-run ] || usage; dry=1 ;;
*) usage ;;
esac

src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
apt_src=$src/apt-upgrades.conf
apt_dst=/etc/apt/apt.conf.d/52contest-harness-upgrades.conf
nft_src=$src/contest-egress.nft
nft_dst=/etc/harness/contest-egress.nft
unit_src=$src/contest-egress.service
unit_dst=/etc/systemd/system/contest-egress.service
linger=/var/lib/systemd/linger/$account
data=$home/contest-harness/data

root=1
if [ "$(id -u)" != 0 ]; then
	root=0
	[ "$dry" = 1 ] || { echo "run with sudo (or with --dry-run to see what it would do)" >&2; exit 1; }
	echo "note: not root. What only root can read ($home, the loaded rules, the secret) is reported as if absent."
fi
for f in "$apt_src" "$nft_src" "$unit_src"; do
	[ -f "$f" ] || { echo "setup: $f is missing; run it from a copy of deploy/podman/contest-harness" >&2; exit 1; }
done
# Before anything is changed: the account is this script's own (step 5) or not
# there yet. A contest account of another kind means another machine (ser8 has
# one with a login, for the old runner), and nothing here is for that one.
exists=0
if entry=$(getent passwd "$account"); then
	exists=1
	[ "$(echo "$entry" | cut -d: -f3,6,7)" = "$uid:$home:/usr/sbin/nologin" ] \
		|| { echo "setup: there is an account $account here that this script did not make (not uid $uid, home $home, no login shell). Is this the contest VM? Nothing changed." >&2; exit 1; }
elif getent passwd "$uid" > /dev/null; then
	echo "setup: uid $uid, which the rules name, belongs to another account. Nothing changed." >&2
	exit 1
fi

changes=0
ok() { printf 'ok       %s\n' "$*"; }
# change DESCRIPTION -- COMMAND...: prints the description; runs the command unless --dry-run.
change() {
	local what=$1
	shift 2
	changes=$((changes + 1))
	if [ "$dry" = 1 ]; then
		printf 'would    %s\n         $ %s\n' "$what" "$*"
	else
		printf 'change   %s\n         $ %s\n' "$what" "$*"
		"$@"
	fi
}
# COMMAND... as the account: from / (the caller's directory may be closed to
# it) and with an environment of its own (the caller's may point into the
# caller's home, as XDG_CONFIG_HOME does where sudo keeps it).
as_account() { (cd / && exec runuser -u "$account" -- env -i HOME="$home" XDG_RUNTIME_DIR="/run/user/$uid" PATH=/usr/sbin:/usr/bin:/sbin:/bin "$@"); }

# 1. Packages.
missing=
for p in $packages; do
	[ "$(dpkg-query -W -f='${db:Status-Status}' "$p" 2> /dev/null)" = installed ] || missing="$missing $p"
done
if [ -z "$missing" ]; then
	ok "installed: $packages"
else
	change "apt-get update" -- apt-get update -q
	# shellcheck disable=SC2086
	change "install$missing" -- env DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get install -y -q $missing
fi

# 2. Security updates on their own.
if cmp -s "$apt_src" "$apt_dst" 2> /dev/null; then
	ok "$apt_dst is current"
else
	change "install $apt_dst (root, 644) from apt-upgrades.conf" -- install -m 644 "$apt_src" "$apt_dst"
fi
for t in apt-daily.timer apt-daily-upgrade.timer; do
	if systemctl is-enabled --quiet "$t" 2> /dev/null && systemctl is-active --quiet "$t"; then
		ok "$t is enabled and active"
	else
		change "enable and start $t" -- systemctl enable --now "$t"
	fi
done

# 3. rpcbind.
if systemctl is-active --quiet rpcbind.socket rpcbind.service || systemctl is-enabled --quiet rpcbind.socket rpcbind.service 2> /dev/null; then
	change "stop and disable rpcbind (port 111)" -- systemctl disable --now rpcbind.socket rpcbind.service
else
	ok "rpcbind is not running and not enabled"
fi

# 4. Time zone.
zone_now=$(timedatectl show -p Timezone --value)
if [ "$zone_now" = "$zone" ]; then
	ok "the time zone is $zone"
else
	change "time zone: $zone_now becomes $zone" -- timedatectl set-timezone "$zone"
fi

# 5. The account.
if [ "$exists" = 1 ]; then
	ok "account $account: uid $uid, no login shell"
else
	change "create the account $account (uid $uid, no login shell, no password)" -- useradd --uid "$uid" --user-group --create-home --home-dir "$home" --shell /usr/sbin/nologin "$account"
fi

# 6. Subordinate ids.
# next_start FILE: the first id after every range in FILE (at least 100000).
next_start() { awk -F: 'BEGIN { m = 100000 } { e = $2 + $3; if (e > m) m = e } END { print m }' "$1"; }
for kind in uid gid; do
	file=/etc/sub$kind
	if grep -q "^$account:" "$file"; then
		ok "$file has $(grep "^$account:" "$file" | tr '\n' ' ')"
	elif [ "$exists" = 0 ] && [ "$dry" = 1 ]; then
		ok "$file: useradd gives a new account its range; looked at in the real run"
	else
		start=$(next_start "$file")
		change "$file: add $account:$start:65536" -- usermod "--add-sub${kind}s" "$start-$((start + 65535))" "$account"
	fi
done

# 7. Egress rules. Checked before anything is installed: a file nft refuses
# must not replace one that works.
if [ "$root" = 1 ] && command -v nft > /dev/null; then
	nft -c -f "$nft_src" || { echo "setup: nft does not accept $nft_src; nothing changed for step 7 and after" >&2; exit 1; }
fi
[ -d /etc/harness ] || change "create /etc/harness (root, 755)" -- install -d -m 755 /etc/harness
nft_changed=0
if cmp -s "$nft_src" "$nft_dst" 2> /dev/null; then
	ok "$nft_dst is current"
else
	nft_changed=1
	change "install $nft_dst (root, 644) from contest-egress.nft" -- install -m 644 "$nft_src" "$nft_dst"
fi
if cmp -s "$unit_src" "$unit_dst" 2> /dev/null; then
	ok "$unit_dst is current"
else
	change "install $unit_dst (root, 644) from contest-egress.service" -- install -m 644 "$unit_src" "$unit_dst"
	change "systemctl daemon-reload" -- systemctl daemon-reload
fi
if systemctl is-enabled --quiet contest-egress.service 2> /dev/null && systemctl is-active --quiet contest-egress.service; then
	ok "contest-egress.service is enabled and active"
	# Active already, so starting it would not read the new file. nft -f replaces the table in one step.
	[ "$nft_changed" = 0 ] || change "load the new rules (replaces the table inet contest_egress)" -- nft -f "$nft_dst"
else
	change "enable and start contest-egress.service (loads the table inet contest_egress)" -- systemctl enable --now contest-egress.service
fi

# 8. Linger.
if [ -e "$linger" ]; then
	ok "linger is on for $account"
else
	change "enable linger for $account (starts user@$uid.service now and at boot)" -- loginctl enable-linger "$account"
fi

# 9. The data directory. Only these two directories; nothing below them is touched.
for d in "$home/contest-harness" "$data"; do
	if [ ! -d "$d" ]; then
		change "create $d ($account, 700)" -- install -d -m 700 -o "$account" -g "$account" "$d"
	elif [ "$(stat -c '%U:%G %a' "$d")" != "$account:$account 700" ]; then
		change "$d is $(stat -c '%U:%G %a' "$d"); make it $account:$account" -- chown "$account:$account" "$d"
		change "$d: mode 700" -- chmod 700 "$d"
	else
		ok "$d is $account:$account 700"
	fi
done

# 10. The secret's place.
create_placeholder_secret() {
	# Linger has just started the user manager; podman wants its runtime directory.
	for _ in $(seq 50); do
		[ ! -d "/run/user/$uid" ] || break
		sleep 0.2
	done
	printf 'placeholder-no-token-yet' | as_account podman secret create "$secret" - > /dev/null
}
if [ "$root" = 1 ] && [ -d "/run/user/$uid" ] && as_account podman secret exists "$secret" 2> /dev/null; then
	ok "podman secret $secret exists (not read)"
else
	change "create the podman secret $secret of $account with a placeholder in it, no token" -- create_placeholder_secret
fi

if [ "$dry" = 1 ]; then
	echo "dry run: $changes change(s) would be made, none was"
	echo "after the real run this script tries, as $account: 127.0.0.1:22 and 169.254.169.254:80 (expected blocked), example.com:443 (expected open)"
	exit 0
fi
echo "done: $changes change(s)"

# The rules as the account sees them. sshd answers on the host's loopback, so a
# connection root can open and contest cannot is the rule at work. contest
# cannot ask for a name, so root looks up the public address.
public=$(getent ahostsv4 example.com | awk '{ print $1; exit }')
bad=0
# try WHO HOST PORT EXPECTED [NAME]: one connection as root or as the account.
try() {
	local as=() got=blocked
	[ "$1" = root ] || as=(as_account)
	if "${as[@]}" timeout 5 bash -c "exec 3<>/dev/tcp/$2/$3" 2> /dev/null; then got=open; fi
	printf '%-8s %-19s %-8s expected: %s\n' "$1" "${5:-$2}:$3" "$got" "$4"
	case $4 in open | blocked) [ "$got" = "$4" ] || bad=1 ;; esac
}
echo "--- check (as root, then as $account)"
try root 127.0.0.1 22 open
try "$account" 127.0.0.1 22 blocked
try root 169.254.169.254 80 "open on a cloud VM"
try "$account" 169.254.169.254 80 blocked
try "$account" "$public" 443 open example.com
echo "counters: nft list table inet contest_egress"
[ "$bad" = 0 ] || { echo "setup: the check above did not come out as expected" >&2; exit 1; }
