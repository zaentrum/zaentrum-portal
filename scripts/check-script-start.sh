#!/bin/sh
# usage: check-script-start.sh <empty folder>
#
# A script's process is all of portal-api: what its packages do before main runs
# before the locks are on. This builds portal-api and shows that they open no
# file, connect to nothing and start nothing, that the filter is on before the
# first byte of the job is read (Linux with strace), and which names they look
# for in the environment, which is empty.
set -eu
folder=$(cd "$1" && pwd)
cd "$(dirname "$0")/../server"
export CGO_ENABLED=0

echo "== the environment"
# The standard library's own reader says each name it is asked for.
source="$(go env GOROOT)/src/syscall/env_unix.go"
awk '{ print }
  /^func Getenv\(key string\)/ { print "\tWrite(2, []byte(\"reads \"+key+\"\\n\"))"; n++ }
  /^func Environ\(\)/ { print "\tWrite(2, []byte(\"reads all\\n\"))"; n++ }
  END { exit n != 2 }' "$source" > "$folder/env_unix.go"
printf '{"Replace":{"%s":"%s"}}' "$source" "$folder/env_unix.go" > "$folder/overlay.json"
go build -overlay "$folder/overlay.json" -o "$folder/says" ./cmd/server
env -i "$folder/says" script < /dev/null > "$folder/answer" 2> "$folder/names" || true
# HTTP's own package looks for its debugging switches as it is loaded.
printf 'reads DEBUG_HTTP2_GOROUTINES\nreads GODEBUG\n' > "$folder/expected"
# On a Mac the package os looks for its folder as well.
[ "$(uname -s)" != Darwin ] || echo "reads PWD" >> "$folder/expected"
sort -u "$folder/names" > "$folder/got"
diff "$folder/expected" "$folder/got"
echo "only the debugging switches of net/http"

[ "$(uname -s)" = Linux ] || exit 0

echo "== files, connections, processes"
go build -o "$folder/portal-api" ./cmd/server
strace=$(command -v strace)
# Its answer goes to a pipe: it may write to no file.
env -i "$strace" -f -o "$folder/trace" "$folder/portal-api" script < /dev/null | cat > "$folder/answer"
[ "$(wc -c < "$folder/answer")" -eq 4 ] || { echo "it did not come to be locked"; tail -n 5 "$folder/trace"; exit 1; }
# The runtime's own question, then the two of the locks.
cat > "$folder/expected" <<'END'
/proc/self/fd
/proc/self/oom_score_adj
/sys/kernel/mm/transparent_hugepage/hpage_pmd_size
END
# Another thread's call may cut a line anywhere: its rest comes as "resumed".
sed -n -E '/ (open[a-z0-9]*\(|<\.\.\. open[a-z0-9]* resumed>)/s/^[^"]*"([^"]*)".*/\1/p' "$folder/trace" | sort -u > "$folder/got"
diff "$folder/expected" "$folder/got"
if grep -E ' (socket|socketpair|connect|bind|listen|sendto|sendmsg|execveat|fork|vfork|clone3|unlink|unlinkat|mkdir|mkdirat|rename|renameat|renameat2|memfd_create|io_uring_setup)\(' "$folder/trace"; then
  echo "a call that has no place there"
  exit 1
fi
[ "$(grep -c ' execve(' "$folder/trace")" -eq 1 ]
filter=$(grep -n 'seccomp(SECCOMP_SET_MODE_FILTER' "$folder/trace" | tail -n 1 | cut -d: -f1)
first=$(grep -n -E ' read\(0(,| )' "$folder/trace" | head -n 1 | cut -d: -f1)
[ -n "$filter" ] && [ -n "$first" ] && [ "$filter" -lt "$first" ] || { echo "a read before the filter: line $first, line $filter"; exit 1; }
echo "three files, all of the kernel's; the filter is on before the first read"
