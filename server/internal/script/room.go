package script

import (
	"os"
	"path"
	"strconv"
	"strings"
)

// cgroups is where the kernel says what a container is held to.
var cgroups = groups{of: "/proc/self/cgroup", root: "/sys/fs/cgroup"}

type groups struct{ of, root string }

// container is the memory the container of this process is held to, the least
// that any group around it says; held is false where none says a limit. A path
// that isn't there is one seen from outside the container: its root is there.
func container(g groups) (most uint64, held bool) {
	text, err := os.ReadFile(g.of)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		dir, file := g.root, "memory.max"
		if parts[0] != "0" {
			dir, file = path.Join(g.root, "memory"), "memory.limit_in_bytes"
			if parts[1] != "memory" {
				continue
			}
		}
		for at := path.Clean("/" + parts[2]); ; at = path.Dir(at) {
			said, err := os.ReadFile(path.Join(dir, at, file))
			// "max", and the older form's number past every machine's memory, are none.
			if n, no := strconv.ParseUint(strings.TrimSpace(string(said)), 10, 64); err == nil && no == nil && n < 1<<60 && (!held || n < most) {
				most, held = n, true
			}
			if at == "/" {
				break
			}
		}
	}
	return most, held
}
