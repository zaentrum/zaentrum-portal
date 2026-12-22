#!/usr/bin/env bash
# usage: check-image.sh <image>
#
# Starts the image and asks it what the portal's web server answers: the page
# itself, /healthz, and, where PUBLIC_ORIGIN names an origin whose host is an
# IPv4 address, the redirect of a request for another host (N.C4). Needs docker
# and curl; .github/workflows/build.yml runs it after the image build.
set -euo pipefail

image=${1:?usage: check-image.sh <image>}
port=${CHECK_PORT:-18480}
name=portal-image-check
failed=0

stop() { docker rm -f "$name" >/dev/null 2>&1 || true; }
trap stop EXIT

start() {
  stop
  docker run -d --name "$name" -p "127.0.0.1:$port:8080" "$@" "$image" >/dev/null
  for _ in $(seq 1 50); do
    curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && return 0
    sleep 0.2
  done
  echo "the image did not answer"
  docker logs "$name"
  exit 1
}

# answers <host> <path> <status> [<location>]
answers() {
  local got
  got=$(curl -s -o /dev/null -H "Host: $1" -w '%{http_code} %header{location}' "http://127.0.0.1:$port$2")
  local want="$3 ${4:-}"
  if [ "$got" != "$want" ]; then
    echo "FAILED  Host $1 $2: got '$got', want '$want'"
    failed=1
  else
    echo "ok      Host $1 $2: $got"
  fi
}

echo "-- an origin whose host is an IPv4 address"
start -e PUBLIC_ORIGIN=http://192.168.1.50
answers 192.168.1.50 /portal/ 200
answers 192.168.1.50 /portal/invite/abc 200
answers 192.168.1.50 / 302 /portal/
answers zaentrum.local /portal/ 302 http://192.168.1.50/portal/
answers localhost "/portal/app/example?q=1&r=a%20b" 302 "http://192.168.1.50/portal/app/example?q=1&r=a%20b"
answers 192.168.1.51 / 302 http://192.168.1.50/
answers zaentrum.local /portal/assets/none.js 302 http://192.168.1.50/portal/assets/none.js
answers zaentrum.local /healthz 200

echo "-- an origin whose host is a name, and no origin: nothing is redirected"
start -e PUBLIC_ORIGIN=http://media.example.org
answers zaentrum.local /portal/ 200
answers media.example.org /portal/ 200
start
answers zaentrum.local /portal/ 200

exit $failed
