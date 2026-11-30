#!/usr/bin/env python3
"""Print a narrowed excerpt of a TUI golden for the README.
Usage: excerpt.py <golden> <narrow-by> <line numbers (1-based)...>
Each line loses <narrow-by> columns from its longest run of spaces or '─', so
columns stay aligned and the box stays closed."""
import re
import sys

src, by, nums = sys.argv[1], int(sys.argv[2]), [int(n) for n in sys.argv[3:]]
lines = open(src, encoding="utf-8").read().split("\n")
for n in nums:
    line = lines[n - 1].rstrip()
    runs = [m for m in re.finditer(r" +|─+", line) if m.start() > 0]
    best = max(runs, key=lambda m: len(m.group(0)))
    assert len(best.group(0)) > by, (n, line)
    print(line[: best.start()] + best.group(0)[by:] + line[best.end():])
