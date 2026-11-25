#!/usr/bin/env bash
# Runs `go test` inside hard limits on memory, on the number of processes and
# on time, so that a test that goes wrong is stopped by the kernel and cannot
# take the machine down with it. Use this instead of calling `go test`
# directly; CI does too.
#
#   scripts/test.sh ./...
#   scripts/test.sh -race -tags dev ./cmd/... ./internal/...
#
# Why: on 2026-11-25 a test binary that was started as a helper process ran
# its tests again, each of which started more helpers. A few hundred copies
# filled 27 GB of memory on a machine that also runs production services.
# The code can no longer do that (internal/extract, internal/child); these
# limits are for the next mistake.
#
# The limits, and the environment variables that change them:
#   HARNESS_TEST_MEMORY   memory                          default 3G
#   HARNESS_TEST_TASKS    processes and threads           default 150
#   HARNESS_TEST_SECONDS  wall time of the whole run      default 600
# `go test` also gets -timeout 2m per package and -p 2; flags given on the
# command line override both.
#
# With a systemd user manager the tests run in a scope (a cgroup): the memory
# and task limits then hold for the run as a whole. Without one they run under
# rlimits: the memory limit is the address space of each process, and the task
# limit is how many more processes and threads this user may have than at the
# start. The race detector cannot run under an address-space limit, so with
# -race and no user manager only the task and time limits apply.
#
# After the tests, any process still running a test binary is killed and the
# run is reported as failed.
set -u

if [ "$#" -eq 0 ]; then
  echo "usage: scripts/test.sh [go test flags] packages..." >&2
  exit 2
fi

memory=${HARNESS_TEST_MEMORY:-3G}
tasks=${HARNESS_TEST_TASKS:-150}
seconds=${HARNESS_TEST_SECONDS:-600}
# Fewer threads per process, so the task limit means about the same on a
# 2-core CI runner and a 16-core server.
export GOMAXPROCS=${GOMAXPROCS:-4}

GOTMPDIR=$(mktemp -d "${TMPDIR:-/tmp}/harness-test.XXXXXX") || exit 1
export GOTMPDIR

# Step 1: compile, without running anything of this repository. -exec puts
# /bin/true in the place of every test binary. Compiling a large dependency
# takes more memory than any test may use, so it happens outside the limits.
if ! timeout --kill-after=5 "$seconds" go test -p 2 -exec /bin/true "$@" > "$GOTMPDIR/compile.out"; then
  cat "$GOTMPDIR/compile.out"
  rm -rf "$GOTMPDIR"
  echo "test.sh: the tests did not compile" >&2
  exit 1
fi

# Step 2: run the tests inside the limits.
run=(timeout --kill-after=5 "$seconds" go test -timeout 2m -p 2 "$@")
if systemd-run --user --scope --quiet -p TasksMax=16 -- true 2> /dev/null; then
  echo "test.sh: limits: systemd scope, MemoryMax=$memory without swap, TasksMax=$tasks, ${seconds}s" >&2
  # The inner shell runs the tests and then reads from the scope's cgroup how
  # close the run came to its limits.
  # shellcheck disable=SC2016
  systemd-run --user --scope --quiet --collect \
    -p MemoryMax="$memory" -p MemorySwapMax=0 -p TasksMax="$tasks" -- \
    bash -c '
      "$@"
      status=$?
      group=/sys/fs/cgroup$(cut -d: -f3- /proc/self/cgroup)
      if [ -r "$group/memory.peak" ] && [ -r "$group/pids.peak" ]; then
        echo "test.sh: the run used at most $(numfmt --to=iec < "$group/memory.peak") of memory and $(cat "$group/pids.peak") tasks" >&2
      fi
      exit "$status"
    ' test.sh "${run[@]}"
  status=$?
else
  race=no
  for arg in "$@"; do
    if [ "$arg" = "-race" ]; then race=yes; fi
  done
  (
    now=$(ps -L -u "$(id -u)" -o lwp= | wc -l)
    ulimit -u $((now + tasks)) || exit 125
    if [ "$race" = yes ]; then
      echo "test.sh: limits: rlimits, at most $tasks more tasks for this user, ${seconds}s; no memory limit (-race without a systemd user manager)" >&2
    else
      ulimit -v $(($(numfmt --from=iec "$memory") / 1024)) || exit 125
      echo "test.sh: limits: rlimits, address space $memory per process, at most $tasks more tasks for this user, ${seconds}s" >&2
    fi
    exec "${run[@]}"
  )
  status=$?
fi

# Nothing may outlive the tests. A test binary is recognized by where the go
# command built it.
left=0
for exe in /proc/[0-9]*/exe; do
  target=$(readlink "$exe" 2> /dev/null) || continue
  case $target in
    "$GOTMPDIR"/*)
      pid=${exe#/proc/}
      if kill -KILL "${pid%/exe}" 2> /dev/null; then left=$((left + 1)); fi
      ;;
  esac
done
rm -rf "$GOTMPDIR"
if [ "$left" -gt 0 ]; then
  echo "test.sh: $left processes of the test binaries were still running after the tests and were killed. Find out why before running the tests again." >&2
  if [ "$status" -eq 0 ]; then status=1; fi
fi
exit "$status"
