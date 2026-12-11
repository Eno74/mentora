#!/usr/bin/env bash
# The owner's submission details and signature on the contest VM: the two
# files the sessions put into the final copies of a form before the owner
# approves a submission. docs/contest-harness.md, "the owner's details".
#
#   /home/contest/contest-harness/data/owner/submission.md   "- label: value" lines
#   /home/contest/contest-harness/data/owner/signature.png   the signature (seal.png: a seal)
#
# Run by the owner on ser8, as the account whose ~/.ssh/config has the VM
# (contest-vm; CONTEST_VM names another entry). Nothing of the files passes
# through an argument, the shell's history or a chat: the text is typed into
# an editor on the VM, and an image travels on standard input.
#
#   owner-details.sh edit              open submission.md in the VM's editor (sudoedit, as contest)
#   owner-details.sh signature FILE    put the PNG FILE there as signature.png
#   owner-details.sh seal FILE         the same for seal.png
#   owner-details.sh status            what is there: modes, sizes, which labels have a value. No value is shown.
#
# Both files are readable by the agent in the container. That is the risk the
# owner accepted; the document says what it means.
set -euo pipefail

vm=${CONTEST_VM:-contest-vm}
dir=/home/contest/contest-harness/data/owner

usage() {
	sed -n 's/^#   owner-details.sh/usage: owner-details.sh/p' "$0" >&2
	exit 2
}

# image NAME FILE: FILE to the VM as $dir/NAME, written beside it first and
# moved into place, mode 600, and read back to compare.
image() {
	local name=$1 file=$2 sum got
	[ -f "$file" ] || { echo "owner-details: not a file: $file" >&2; exit 1; }
	[ "$(head -c 8 -- "$file" | od -An -tx1 | tr -d ' \n')" = 89504e470d0a1a0a ] || { echo "owner-details: $file is not a PNG" >&2; exit 1; }
	[ "$(wc -c < "$file")" -le 2097152 ] || { echo "owner-details: $file is larger than 2 MB; scale it down first" >&2; exit 1; }
	sum=$(sha256sum < "$file" | cut -d' ' -f1)
	# The path is a fixed one; only the file's bytes come from here, on standard input.
	got=$(ssh "$vm" "sudo -u contest sh -c 'umask 077 && mkdir -p $dir && cat > $dir/.$name.new && mv -f $dir/.$name.new $dir/$name && sha256sum < $dir/$name'" < "$file" | cut -d' ' -f1)
	[ "$got" = "$sum" ] || { echo "owner-details: what arrived on the VM is not the file that was sent" >&2; exit 1; }
	echo "$name is on the VM ($(wc -c < "$file") bytes, mode 600)"
}

case ${1:-} in
edit)
	[ $# = 1 ] || usage
	# -t: the editor wants a terminal. sudoedit edits a copy and writes it back as contest.
	ssh -t "$vm" sudoedit -u contest "$dir/submission.md"
	ssh "$vm" "sudo -u contest chmod 600 $dir/submission.md"
	;;
signature | seal)
	[ $# = 2 ] || usage
	image "$1.png" "$2"
	;;
status)
	[ $# = 1 ] || usage
	ssh "$vm" "sudo -u contest sh -c 'stat -c \"%A %U %s bytes  %n\" $dir $dir/* 2>&1'"
	# The labels and whether each has a value, as the sessions' tool sees them.
	ssh "$vm" "sudo -H -u contest env -C / XDG_RUNTIME_DIR=/run/user/1006 podman exec contest-harness formfill fields" || echo "owner-details: the container did not answer (is it running the image with formfill?)" >&2
	;;
*) usage ;;
esac
