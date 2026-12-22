#!/bin/sh
# Where the platform's origin is an IPv4 address, the portal is the one place
# people are sent to it (docs/platform, home, the web apps). The Ingress then
# answers every name the machine is reached by, and a sign-in under another
# name would be refused; so a request whose host is not the origin's gets a
# redirect (302) to the same path at the origin, every path but /healthz.
#
# PUBLIC_ORIGIN is the origin, as the operator's chart gives it
# (http://192.168.1.50). Where it is not set, or its host is a name, nothing
# is redirected: this writes an empty file. nginx.conf includes it in the
# server block. It is written at every start, to /tmp, which every user the
# container may run as can write.
set -eu

conf="${PORTAL_ORIGIN_CONF:-/tmp/portal-origin.conf}"
origin="${PUBLIC_ORIGIN:-}"
origin="${origin%/}"

# Only what an origin is made of goes into nginx's configuration, on one line.
case "$origin" in
  *[!a-z0-9.:/]*) origin="" ;;
esac

# The host, where it is an IPv4 address as a browser writes it (no leading
# zeros: a browser would read them another way, and be sent round for ever).
octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
host=$(printf '%s\n' "$origin" | sed -nE "s#^https?://(($octet\.){3}$octet)(:[0-9]{1,5})?\$#\1#p")

if [ -z "$host" ]; then
  : > "$conf"
  exit 0
fi

# `\$` is nginx's variable, not the shell's.
cat > "$conf" <<EOF
set \$portal_elsewhere "";
if (\$host != "$host") { set \$portal_elsewhere 1; }
if (\$uri = /healthz) { set \$portal_elsewhere ""; }
if (\$portal_elsewhere) { return 302 $origin\$request_uri; }
EOF
echo "zaentrum-portal: a request for another host is sent to $origin"
