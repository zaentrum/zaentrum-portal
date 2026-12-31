#!/bin/sh
# usage: check-scripts.sh <image of portal-api> <folder with script.test>
#
# Runs the tests of a script's locks (server/internal/script) in portal-api's
# image, confined as the platform's pod is: a user without rights, no
# capability, no way to gain one, nothing to write to, a fifth of a processor
# and 352 MiB. Then in containers in which a lock can't be put on, or that are
# too small: there no script may run. One of them needs a setting of the kernel,
# which sudo changes and puts back. The tests are built without cgo, as the image
# is:
#   CGO_ENABLED=0 go test -c -o <folder>/script.test ./internal/script
set -eu
image=$1
folder=$(cd "$2" && pwd)

confined() {
  memory=$1
  shift
  docker run --rm --read-only --tmpfs /tmp --network none --user 65532:65532 \
    --cap-drop ALL --security-opt no-new-privileges \
    --memory "$memory" --memory-swap "$memory" --cpus 0.2 \
    --volume "$folder:/tests:ro" --entrypoint /tests/script.test --env CI=true "$@"
}

# without <system call> is a profile that lets through every call but that one.
without() {
  printf '{"defaultAction":"SCMP_ACT_ALLOW","syscalls":[{"names":["%s"],"action":"SCMP_ACT_ERRNO"}]}' "$1" > "$folder/$1.json"
}

echo "== the runtime's own profile"
confined 352m "$image" -test.v -test.fuzzcachedir /tmp

echo "== no profile"
confined 352m --security-opt seccomp=unconfined "$image" -test.v -test.run 'EveryOtherCall|LooksForItself|WhatAProcessHas|RunsInAProcess'

echo "== no filter may be put on"
without seccomp
confined 352m --security-opt "seccomp=$folder/seccomp.json" --env "SCRIPT_TEST_NONE=lock: seccomp: operation not permitted" \
  "$image" -test.v -test.run 'WithoutItsLocks'

echo "== nothing may be given up, and no process be tied to portal-api"
without prctl
confined 352m --security-opt "seccomp=$folder/prctl.json" --env "SCRIPT_TEST_NONE=process: not started" \
  "$image" -test.v -test.run 'WithoutItsLocks'

echo "== a kernel that doesn't hold the limit of memory"
setting=/sys/module/kernel/parameters/ignore_rlimit_data
trap 'echo N | sudo tee "$setting" > /dev/null' EXIT
echo Y | sudo tee "$setting" > /dev/null
confined 352m --env "SCRIPT_TEST_NONE=lock: limit of memory: the kernel does not hold it" \
  "$image" -test.v -test.run 'WithoutItsLocks'
echo N | sudo tee "$setting" > /dev/null

echo "== portal-api at the most it may have"
confined 352m --env SCRIPT_TEST_HOLDS=1 "$image" -test.v -test.run 'RoomForBoth'

echo "== a pod too small"
confined 256m --env "SCRIPT_TEST_SMALL=memory: 256 MiB of 352 MiB" "$image" -test.v -test.run 'PodTooSmall'
confined 351m --env "SCRIPT_TEST_SMALL=memory: 351 MiB of 352 MiB" "$image" -test.v -test.run 'PodTooSmall'
