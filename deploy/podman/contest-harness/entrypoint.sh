#!/bin/sh
# Entry point of the contest-harness image (under tini). Prepares the data
# volume and then sleeps: this container is a place to run things in, and
# everything that does work is started from outside with `podman exec`
# (contest-harness-autorun.service, or the owner by hand).
#
# The volume is /data, which is also $HOME. $ACH_HOME is the harness checkout
# in it. ach writes into its checkout (data/, BOARD.md), so the checkout cannot
# stay in the read-only image: the image's copy is laid over it on every start.
# What ach and the owner put there is kept: data/* that is not a committed
# example, and the board.
set -eu
umask 077

src=/opt/autocontest-harness
mkdir -p "$ACH_HOME"
rsync -rlpt --delete \
	--include='/data/' --include='/data/*.example.*' --exclude='/data/*' \
	--exclude='/BOARD.md' --exclude='/.BOARD-*.md' \
	"$src"/ "$ACH_HOME"/
chmod 700 "$ACH_HOME/data"

# First start only: the settings of this deployment instead of the fork's
# example, then what `ach init` adds (profile.md, logs/). Later starts leave
# both alone, so `ach config set` and the owner's profile survive an upgrade.
if [ ! -e "$ACH_HOME/data/config.json" ]; then
	install -m 600 /opt/contest-harness/config.json "$ACH_HOME/data/config.json"
	echo "contest-harness: installed the settings template as $ACH_HOME/data/config.json"
fi
if [ ! -e "$ACH_HOME/data/profile.md" ]; then
	ach init > /dev/null || echo "contest-harness: ach init failed" >&2
fi

# The checkout as omp's extension package (agents, skill, /contest commands).
# Local and idempotent; a failure is reported by `ach doctor`, not fatal here.
ach install || echo "contest-harness: ach install failed; see 'ach doctor'" >&2

echo "contest-harness: ready ($(ach --version))"
exec sleep infinity
