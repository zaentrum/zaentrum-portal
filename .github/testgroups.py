#!/usr/bin/env python3
"""The server's Go tests, in groups that run beside each other (build.yml).

A group is a package of SPLIT, or a part of one ("runner-2of4"), or "others":
every package SPLIT does not name. A test belongs to a part by the checksum of
its name, so a new test or package needs no line here or in the workflow. PINNED
names the long tests whose part is chosen, to keep the parts even.

  testgroups.py run GROUP RAN.json    runs a group, notes the tests that ran
  testgroups.py list LISTED.json      notes every test of every package
  testgroups.py check LISTED.json DIR fails unless the groups' notes in DIR
                                      hold each listed test exactly once

All of them run in server/.
"""

import collections
import json
import pathlib
import re
import subprocess
import sys
import zlib

# The packages that have a group of their own, and in how many parts.
SPLIT = {
    "internal/api": 1,
    "internal/runner": 4,
}

# Package: test name: part. Any other test goes by its name's checksum.
PINNED = {
    "internal/runner": {
        "TestFramesEndedAnywhere": 1,
        "TestEndedAnywhere": 1,
        "TestRandomWaitsAgainstAModel": 1,
        "TestRandomFactsAgainstAModel": 2,
        "TestRandomTreesOfAutomations": 3,
        "TestRandomFramesAtTheLoop": 3,
        "TestRandomRunsAgain": 3,
        "TestTheLogSaysTheStateOfFrames": 4,
        "TestFactsEndedAnywhere": 4,
        "TestRC35EndedAnywhereInAScript": 4,
        "TestTwoWithFrames": 4,
        "TestAQuestionEndedAnywhere": 4,
        "TestInnerEndedAnywhere": 4,
    },
}

NAME = re.compile(r"^(Test|Fuzz|Example)[^\s]*$")


def go(*args):
    return subprocess.run(["go", *args], check=True, stdout=subprocess.PIPE, text=True).stdout


def module():
    return go("list", "-m").strip()


def packages():
    return go("list", "./...").split()


def listed(pkgs):
    """The tests of the packages as go test -list names them: (package, name)."""
    p = subprocess.run(["go", "test", "-json", "-list", ".", *pkgs], stdout=subprocess.PIPE, text=True)
    found, output = [], []
    for line in p.stdout.splitlines():
        try:
            e = json.loads(line)
        except ValueError:
            output.append(line + "\n")
            continue
        out = e.get("Output", "")
        output.append(out)
        if e.get("Action") == "output" and NAME.match(out.rstrip("\n")):
            found.append((e["Package"], out.rstrip("\n")))
    if p.returncode != 0:
        sys.stdout.write("".join(output))
        sys.exit(p.returncode)
    return found


def part_of(pkg, name, parts):
    return PINNED.get(pkg, {}).get(name) or zlib.crc32(name.encode()) % parts + 1


def plan(group):
    """The arguments of go test that run the group."""
    mod = module()
    if group == "others":
        named = {f"{mod}/{p}" for p in SPLIT}
        return [p for p in packages() if p not in named]
    m = re.fullmatch(r"([a-z]+)(?:-(\d+)of(\d+))?", group)
    pkg = f"internal/{m[1]}" if m else None
    part, parts = (int(m[2] or 1), int(m[3] or 1)) if m else (0, 0)
    if pkg not in SPLIT or parts != SPLIT[pkg] or not 1 <= part <= parts:
        sys.exit(f"no group {group!r}")
    if parts == 1:
        return [f"./{pkg}"]
    names = sorted({n for _, n in listed([f"./{pkg}"]) if part_of(pkg, n, parts) == part})
    if not names:
        sys.exit(f"{group}: no test")
    print(f"{group}: {len(names)} tests of ./{pkg}", flush=True)
    return ["-run", "^(" + "|".join(map(re.escape, names)) + ")$", f"./{pkg}"]


def run(group, note):
    """go test of the group. Prints what go test prints without -v."""
    # 25m: the limit on a package.
    p = subprocess.Popen(["go", "test", "-json", "-timeout", "25m", *plan(group)], stdout=subprocess.PIPE, text=True)
    held = collections.defaultdict(list)  # a test's output, until it has passed
    ran, times, skipped = [], [], []

    def show(text):
        sys.stdout.write(text)
        sys.stdout.flush()

    for line in p.stdout:
        try:
            e = json.loads(line)
        except ValueError:
            show(line)
            continue
        action, pkg, test = e.get("Action"), e.get("Package"), e.get("Test")
        key = (pkg, test.split("/")[0]) if test else None
        if action in ("output", "build-output"):
            if key:
                held[key].append(e["Output"])
            else:
                show(e["Output"])
        elif test and "/" not in test and action in ("pass", "fail", "skip"):
            ran.append(key)
            times.append((e.get("Elapsed", 0), pkg, test))
            if action == "skip":
                skipped.append(key)
            out = held.pop(key, [])
            if action == "fail":
                show("".join(out))
        elif action == "fail" and not test:
            # a panic or the time limit: what the unfinished tests had said
            for k in [k for k in held if k[0] == pkg]:
                show("".join(held.pop(k)))
    code = p.wait()
    pathlib.Path(note).write_text(json.dumps(ran))
    print(f"\n{group}: {len(ran)} tests ran, {len(skipped)} of them skipped")
    for pkg, test in skipped:
        print(f"  skipped  {pkg} {test}")
    print("tests of a second or more:")
    for seconds, pkg, test in sorted(times, reverse=True):
        if seconds >= 1:
            print(f"  {seconds:8.2f}s  {pkg.rsplit('/', 1)[-1]} {test}")
    sys.exit(code)


def check(listing, notes):
    want = collections.Counter(map(tuple, json.loads(pathlib.Path(listing).read_text())))
    ran = collections.Counter()
    for f in sorted(pathlib.Path(notes).glob("*.json")):
        names = [tuple(k) for k in json.loads(f.read_text())]
        print(f"{f.stem:20} {len(names):5} tests")
        ran.update(names)
    wrong = [f"in no group: {p} {t}" for p, t in sorted(want - ran)]
    wrong += [f"in two groups, or not listed: {p} {t}" for p, t in sorted(ran - want)]
    print(f"{'listed':20} {sum(want.values()):5} tests")
    if wrong or not want:
        sys.exit("\n".join(wrong) or "no test is listed")
    print("each listed test ran exactly once")


def main(argv):
    if len(argv) == 3 and argv[0] == "run":
        run(argv[1], argv[2])
    elif len(argv) == 2 and argv[0] == "list":
        pathlib.Path(argv[1]).write_text(json.dumps(listed(["./..."])))
    elif len(argv) == 3 and argv[0] == "check":
        check(argv[1], argv[2])
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
