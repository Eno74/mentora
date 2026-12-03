#!/usr/bin/env bash
# The owner's part of the contest-harness deployment: every step that needs
# root, and nothing else. Run it from a checkout of this repository, on ser8.
#
#   sudo bash deploy/podman/contest-harness/setup.sh --dry-run            print what would change
#   sudo bash deploy/podman/contest-harness/setup.sh [--deploy-key FILE]  make the changes
#   sudo bash deploy/podman/contest-harness/setup.sh --undo [--dry-run]   take 2 and 3 back
#
# What it changes, in this order. Every step first looks at what is there and
# does nothing when it is already so; a second run prints only "ok" lines.
#   1. /etc/subuid and /etc/subgid: a range of 65536 ids for contest, when it
#      has none (rootless podman maps the container's users into it).
#   2. /etc/harness/contest-egress.nft and
#      /etc/systemd/system/contest-egress.service, from deploy/podman/, enabled
#      and loaded: no new connection from uid 1006 to a private range, the
#      tailnet range or the host's loopback, except the resolver stub.
#      This holds for the whole account, the old contest-runner included; that
#      one is already refused the private ranges by its own unit and has no
#      use for loopback (docs/contest-harness.md says how to check).
#   3. Linger for contest: its user manager starts at boot, and with it the
#      container. After 2, so the rules are there before the first start.
#   4. /home/contest/contest-harness/data (mode 700, contest): the directory
#      that becomes the container's only volume.
#   5. With --deploy-key FILE: the public key in FILE is added to
#      /home/contest/.ssh/authorized_keys, so deploy/podman/deploy.sh (run by
#      the key's owner) can `ssh contest@localhost`. Without the option the
#      file is not touched.
# Then it checks the rules as contest and prints what it saw.
#
# It does not touch the old runner: not contest-runner.service or .timer, not
# /etc/harness/contest-runner.env, not /home/contest/harness-contest.
# It reads no secret and creates none; the token and the logins are the
# owner's steps after this one (docs/contest-harness.md).
#
# --undo removes 2 and 3 (the rules, their unit, linger). It leaves the id
# ranges, the data directory and the authorized key: removing those is a
# decision about data and access, to be made by hand.
set -euo pipefail

account=contest
uid=1006 # contest-egress.nft and contest-egress.service name this uid

usage() {
	echo "usage: sudo bash $0 [--dry-run] [--deploy-key FILE.pub | --undo]" >&2
	exit 2
}

dry=0 undo=0 key=
while [ $# -gt 0 ]; do
	case $1 in
	--dry-run) dry=1 ;;
	--undo) undo=1 ;;
	--deploy-key) [ $# -ge 2 ] || usage; key=$2; shift ;;
	*) usage ;;
	esac
	shift
done
[ "$undo" = 0 ] || [ -z "$key" ] || usage

src=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd) # deploy/podman
nft_src=$src/contest-egress.nft
unit_src=$src/contest-egress.service
nft_dst=/etc/harness/contest-egress.nft
unit_dst=/etc/systemd/system/contest-egress.service
linger=/var/lib/systemd/linger/$account
home=$(getent passwd "$account" | cut -d: -f6)
data=$home/contest-harness/data

root=1
if [ "$(id -u)" != 0 ]; then
	root=0
	[ "$dry" = 1 ] || { echo "run with sudo (or with --dry-run to see what it would do)" >&2; exit 1; }
	echo "note: not root. What only root can read ($home, the loaded rules) is reported as if absent."
fi
[ -f "$nft_src" ] && [ -f "$unit_src" ] || { echo "setup: run it from the repository: $nft_src and $unit_src must be there" >&2; exit 1; }
[ -n "$home" ] && [ "$(id -u "$account" 2> /dev/null)" = "$uid" ] || { echo "setup: account $account with uid $uid not found; the rules are written for that uid" >&2; exit 1; }
if [ -n "$key" ]; then
	[ -f "$key" ] && [ "$(wc -l < "$key")" -le 1 ] && ssh-keygen -l -f "$key" > /dev/null 2>&1 \
		|| { echo "setup: $key is not a file with one public key" >&2; exit 1; }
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
summary() {
	if [ "$dry" = 1 ]; then echo "dry run: $changes change(s) would be made, none was"; else echo "done: $changes change(s)"; fi
}

if [ "$undo" = 1 ]; then
	if [ -e "$unit_dst" ]; then
		change "stop and disable contest-egress.service (the table inet contest_egress is deleted)" -- systemctl disable --now contest-egress.service
		change "remove $unit_dst" -- rm -f "$unit_dst"
		change "systemctl daemon-reload" -- systemctl daemon-reload
	else
		ok "no $unit_dst"
	fi
	if [ -e "$nft_dst" ]; then change "remove $nft_dst" -- rm -f "$nft_dst"; else ok "no $nft_dst"; fi
	if [ -e "$linger" ]; then
		change "disable linger for $account (its user manager and the container stop when no session is left)" -- loginctl disable-linger "$account"
	else
		ok "no linger for $account"
	fi
	echo "left as they are: the $account lines in /etc/subuid and /etc/subgid, $data, $home/.ssh/authorized_keys"
	summary
	exit 0
fi

# 1. Subordinate ids.
# next_start FILE: the first id after every range in FILE (at least 100000).
next_start() { awk -F: 'BEGIN { m = 100000 } { e = $2 + $3; if (e > m) m = e } END { print m }' "$1"; }
for kind in uid gid; do
	file=/etc/sub$kind
	if grep -q "^$account:" "$file"; then
		ok "$file has $(grep "^$account:" "$file" | tr '\n' ' ')"
	else
		start=$(next_start "$file")
		change "$file: add $account:$start:65536" -- usermod "--add-sub${kind}s" "$start-$((start + 65535))" "$account"
	fi
done

# 2. Egress rules. Checked before anything is installed: a file nft refuses
# must not replace one that works.
if [ "$root" = 1 ]; then
	nft -c -f "$nft_src" || { echo "setup: nft does not accept $nft_src; nothing changed for step 2 and after" >&2; exit 1; }
fi
[ -d /etc/harness ] || change "create /etc/harness (root, 755)" -- install -d -m 755 /etc/harness
nft_changed=0
if cmp -s "$nft_src" "$nft_dst" 2> /dev/null; then
	ok "$nft_dst is current"
else
	nft_changed=1
	change "install $nft_dst (root, 644) from deploy/podman/contest-egress.nft" -- install -m 644 "$nft_src" "$nft_dst"
fi
if cmp -s "$unit_src" "$unit_dst" 2> /dev/null; then
	ok "$unit_dst is current"
else
	change "install $unit_dst (root, 644) from deploy/podman/contest-egress.service" -- install -m 644 "$unit_src" "$unit_dst"
	change "systemctl daemon-reload" -- systemctl daemon-reload
fi
if systemctl is-enabled --quiet contest-egress.service 2> /dev/null && systemctl is-active --quiet contest-egress.service; then
	ok "contest-egress.service is enabled and active"
	# Active already, so starting it would not read the new file. nft -f replaces the table in one step.
	[ "$nft_changed" = 0 ] || change "load the new rules (replaces the table inet contest_egress)" -- nft -f "$nft_dst"
else
	change "enable and start contest-egress.service (loads the table inet contest_egress)" -- systemctl enable --now contest-egress.service
fi

# 3. Linger.
if [ -e "$linger" ]; then
	ok "linger is on for $account"
else
	change "enable linger for $account (starts user@$uid.service now and at boot)" -- loginctl enable-linger "$account"
fi

# 4. The data directory. Only these two directories; nothing below them is touched.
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

# 5. The deploy key.
if [ -n "$key" ]; then
	auth=$home/.ssh/authorized_keys
	if [ -f "$auth" ] && grep -qxF "$(cat "$key")" "$auth"; then
		ok "$auth has the key in $key"
	else
		[ -d "$home/.ssh" ] || change "create $home/.ssh ($account, 700)" -- install -d -m 700 -o "$account" -g "$account" "$home/.ssh"
		[ ! -s "$auth" ] || [ -z "$(tail -c 1 "$auth")" ] || { echo "setup: $auth does not end in a newline; fix that by hand, then run again" >&2; exit 1; }
		[ -f "$auth" ] || change "create $auth ($account, 600)" -- install -m 600 -o "$account" -g "$account" /dev/null "$auth"
		change "append the key in $key ($(ssh-keygen -l -f "$key" | cut -d' ' -f2)) to $auth" -- dd if="$key" of="$auth" oflag=append conv=notrunc status=none
	fi
else
	ok "no --deploy-key: $home/.ssh/authorized_keys not touched"
fi

summary

# The rules as the account sees them. sshd answers on the host's loopback, so a
# connection root can open and contest cannot is the rule at work; the public
# address also shows that names still resolve (the resolver stub exception).
if [ "$dry" = 1 ]; then
	echo "after the real run this script tries, as $account: 127.0.0.1:22 (expected blocked), example.com:443 (expected open)"
	exit 0
fi
try() { if "$@" timeout 5 bash -c "exec 3<>/dev/tcp/$host/$port" 2> /dev/null; then echo open; else echo blocked; fi; }
echo "--- check (as root, then as $account)"
host=127.0.0.1 port=22
echo "root     127.0.0.1:22    $(try)   expected: open"
echo "$account  127.0.0.1:22    $(try runuser -u "$account" --)   expected: blocked"
host=example.com port=443
echo "$account  example.com:443 $(try runuser -u "$account" --)   expected: open"
echo "counters: nft list table inet contest_egress"
