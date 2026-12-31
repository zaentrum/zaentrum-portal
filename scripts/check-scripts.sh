#!/bin/sh
# usage: check-scripts.sh <image of portal-api> <folder with script.test>
#
# Runs the tests of a script's locks (server/internal/script) in portal-api's
# image, confined as the platform's pod is: a user without rights, no
# capability, no way to gain one, nothing to write to, a fifth of a processor
# and 320 MiB. The tests are built without cgo, as the image is:
#   CGO_ENABLED=0 go test -c -o <folder>/script.test ./internal/script
set -eu
image=$1
folder=$(cd "$2" && pwd)

confined() {
  docker run --rm --read-only --tmpfs /tmp --network none --user 65532:65532 \
    --cap-drop ALL --security-opt no-new-privileges \
    --memory 320m --memory-swap 320m --cpus 0.2 \
    --volume "$folder:/tests:ro" --entrypoint /tests/script.test "$@"
}

echo "== the runtime's own profile"
confined "$image" -test.v
