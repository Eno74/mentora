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
# Options: --dry-run; --export-key KEY, the one ssh public key that may ask for
# the dashboard's export (a file on the VM, or the key's line as one argument;
# it replaces the key that is there); --no-export-key, remove that key. With
# neither, the key that is there stays.
#
# What it changes, in this order. Every step first looks at what is there and
# does nothing when it is already so; a second run prints only "ok" lines.
#    1. Packages: podman, passt (pasta), uidmap, nftables, unattended-upgrades,
#       python3 (the export program).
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
#   11. The dashboard's export (docs/contest-harness.md, "dashboard export"):
#       the account contest-export (no password; its home and its
#       authorized_keys are root's), /usr/local/bin/contest-export
#       (contest-export here), /etc/sudoers.d/contest-export
#       (contest-export.sudoers here: that program as contest, nothing else),
#       and, with --export-key, the one key in
#       /var/lib/contest-export/.ssh/authorized_keys, with
#       restrict,command="/usr/local/bin/contest-export" in front of it.
# Then it checks the rules as contest and the export as contest-export, prints
# what it saw, and fails when that is not what the rules promise.
#
# It reads no secret and no token; the token and the model login are the
# owner's steps after this one (docs/contest-harness.md). To take it all back,
# terminate the VM.
set -euo pipefail

account=contest
uid=1006 # contest-egress.nft and contest-egress.service name this uid
home=/home/$account
zone=Asia/Seoul # the contest sites state their deadlines in this zone
packages="podman passt uidmap nftables unattended-upgrades python3"
secret=contest-harness-gh-token
export_account=contest-export
export_home=/var/lib/$export_account
export_dst=/usr/local/bin/contest-export # contest-export.sudoers and the program itself name this path
sudoers_dst=/etc/sudoers.d/contest-export
keys=$export_home/.ssh/authorized_keys

usage() {
	echo "usage: sudo bash $0 [--dry-run] [--export-key <public key file or line> | --no-export-key]" >&2
	exit 2
}
dry=0
key_mode=keep
key_arg=
while [ $# -gt 0 ]; do
	case $1 in
	--dry-run) dry=1 ;;
	--export-key)
		[ $# -ge 2 ] && [ "$key_mode" = keep ] || usage
		key_mode=set key_arg=$2
		shift
		;;
	--no-export-key)
		[ "$key_mode" = keep ] || usage
		key_mode=remove
		;;
	*) usage ;;
	esac
	shift
done

# The authorized_keys line for --export-key, before anything is changed. Only
# "type base64 [comment]" is taken from what was given: options in front of a
# key (they could name another command) are refused, not copied.
key_line=
key_print=
if [ "$key_mode" = set ]; then
	key_text=$key_arg
	if [ -f "$key_arg" ]; then
		key_text=$(grep -v -E '^[[:space:]]*(#|$)' "$key_arg" || true)
	fi
	key_re='^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|ecdsa-sha2-nistp521|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) ([A-Za-z0-9+/]+=*)( (.*))?$'
	if [[ $key_text == *$'\n'* ]] || ! [[ $key_text =~ $key_re ]]; then
		echo "setup: --export-key wants one ssh public key (a .pub file, or its line \"type base64 [comment]\"). Nothing changed." >&2
		exit 2
	fi
	key_comment=${BASH_REMATCH[4]//[^A-Za-z0-9@._+-]/}
	key_line="${BASH_REMATCH[1]} ${BASH_REMATCH[2]}${key_comment:+ $key_comment}"
	if command -v ssh-keygen > /dev/null; then
		key_print=$(printf '%s\n' "$key_line" | ssh-keygen -l -f - 2> /dev/null | cut -d' ' -f2) \
			&& [ -n "$key_print" ] || { echo "setup: ssh-keygen does not read --export-key as a public key. Nothing changed." >&2; exit 2; }
	fi
	key_line="restrict,command=\"$export_dst\" $key_line"
fi

src=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
apt_src=$src/apt-upgrades.conf
apt_dst=/etc/apt/apt.conf.d/52contest-harness-upgrades.conf
nft_src=$src/contest-egress.nft
nft_dst=/etc/harness/contest-egress.nft
unit_src=$src/contest-egress.service
unit_dst=/etc/systemd/system/contest-egress.service
linger=/var/lib/systemd/linger/$account
data=$home/contest-harness/data
export_src=$src/contest-export
sudoers_src=$src/contest-export.sudoers

root=1
if [ "$(id -u)" != 0 ]; then
	root=0
	[ "$dry" = 1 ] || { echo "run with sudo (or with --dry-run to see what it would do)" >&2; exit 1; }
	echo "note: not root. What only root can read ($home, the loaded rules, the secret) is reported as if absent."
fi
for f in "$apt_src" "$nft_src" "$unit_src" "$export_src" "$sudoers_src"; do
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
export_exists=0
if entry=$(getent passwd "$export_account"); then
	export_exists=1
	[ "$(echo "$entry" | cut -d: -f6,7)" = "$export_home:/bin/sh" ] \
		|| { echo "setup: there is an account $export_account here that this script did not make (not home $export_home, shell /bin/sh). Nothing changed." >&2; exit 1; }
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

# 11. The dashboard's export. The rule is checked before anything of this step
# is installed: a file sudo refuses must not get into /etc/sudoers.d.
if [ "$root" = 1 ] && command -v visudo > /dev/null; then
	visudo -q -c -f "$sudoers_src" || { echo "setup: visudo does not accept $sudoers_src; nothing changed for step 11" >&2; exit 1; }
fi
# FILE MODE LINE: FILE with that one line in it, replaced in one step.
write_line() {
	local tmp
	tmp=$(mktemp "$1.XXXXXX")
	printf '%s\n' "$3" > "$tmp"
	chmod "$2" "$tmp"
	mv "$tmp" "$1"
}
# sshd runs a key's command with the account's shell, so the account has one.
# It has no password, and its only key (below) cannot ask for a shell.
if [ "$export_exists" = 1 ]; then
	ok "account $export_account: home $export_home, no password"
else
	change "create the account $export_account (system account, no password, home $export_home)" -- useradd --system --user-group --no-create-home --home-dir "$export_home" --shell /bin/sh "$export_account"
fi
# root's, so the account cannot give itself another key.
for d in "$export_home" "$export_home/.ssh"; do
	if [ "$(stat -c '%U:%G %a' "$d" 2> /dev/null)" = "root:root 755" ]; then
		ok "$d is root:root 755"
	else
		change "create $d (root, 755)" -- install -d -m 755 -o root -g root "$d"
	fi
done
if cmp -s "$export_src" "$export_dst" 2> /dev/null && [ "$(stat -c '%U:%G %a' "$export_dst")" = "root:root 755" ]; then
	ok "$export_dst is current"
else
	change "install $export_dst (root, 755)" -- install -m 755 -o root -g root "$export_src" "$export_dst"
fi
if cmp -s "$sudoers_src" "$sudoers_dst" 2> /dev/null && [ "$(stat -c '%U:%G %a' "$sudoers_dst")" = "root:root 440" ]; then
	ok "$sudoers_dst is current"
else
	change "install $sudoers_dst: $export_account may run $export_dst as $account, nothing else" -- install -m 440 -o root -g root "$sudoers_src" "$sudoers_dst"
fi
case $key_mode in
keep)
	if [ -s "$keys" ]; then
		ok "$keys: left as it is ($(grep -c . "$keys") key)"
	else
		ok "$keys: no key, so nobody can ask for the export (--export-key installs one)"
	fi
	;;
set)
	if [ "$(cat "$keys" 2> /dev/null)" = "$key_line" ] && [ "$(stat -c '%U:%G %a' "$keys")" = "root:root 644" ]; then
		ok "$keys: this key ${key_print:+($key_print) }is the one installed"
	else
		change "make ${key_print:-the given key} the only key in $keys (root, 644), restricted to $export_dst" -- write_line "$keys" 644 "$key_line"
	fi
	;;
remove)
	if [ -e "$keys" ]; then
		change "remove $keys: no key may ask for the export" -- rm -f "$keys"
	else
		ok "$keys: no key"
	fi
	;;
esac

if [ "$dry" = 1 ]; then
	echo "dry run: $changes change(s) would be made, none was"
	echo "after the real run this script tries, as $account: 127.0.0.1:22 and 169.254.169.254:80 (expected blocked), example.com:443 (expected open); and as $export_account: sudo as $account for another command (expected refused), the export (expected a JSON document)"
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

# The export as its account sees it: the sudoers rule lets it run the export
# program as contest and nothing else, and the program answers with a document
# (the error document, when the container is not running yet).
as_export() { (cd / && exec runuser -u "$export_account" -- env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin "$@"); }
echo "--- check (as $export_account)"
got=refused
if as_export sudo -n -u "$account" /usr/bin/id > /dev/null 2>&1 || as_export sudo -n -u "$account" "$export_dst" x > /dev/null 2>&1 || as_export sudo -n /usr/bin/id > /dev/null 2>&1; then got=allowed; fi
printf '%-8s %-19s %-8s expected: %s\n' export "sudo, other command" "$got" refused
[ "$got" = refused ] || bad=1
document=$(as_export "$export_dst" 2> /dev/null | head -c 200 || true)
got=other
case $document in '{"version":1,"generated_at":'*) got=json ;; '{"version":1,"error":'*) got="error: $(printf '%s' "$document" | cut -d'"' -f6)" ;; esac
printf '%-8s %-19s %-8s expected: %s\n' export "$export_dst" "$got" "json (error: container_unavailable before the first deploy)"
[ "$got" != other ] || bad=1
[ "$bad" = 0 ] || { echo "setup: the check above did not come out as expected" >&2; exit 1; }
