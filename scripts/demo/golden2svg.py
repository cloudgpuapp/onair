#!/usr/bin/env python3
"""Render an onair TUI golden file as a terminal-window SVG.

Usage: golden2svg.py <golden> <out.svg> <focused-panel-title> [window title]

The golden is plain text (the test harness strips colour). Colours are put back
by the same rules the TUI's styles.go applies, approximately:

  sensor dot          red     (styleActive)
  service / row "on"  amber   (styleWarn)
  "*" listeners       amber;  loopback listeners dim
  off, unknown, idle  dim
  focused border      blue;   other borders dim
  titles, headings    bold

Every glyph is placed at its own x (column * cell width), so the grid holds
whatever monospace font the viewer has, including for wide characters. Only the
golden's own text is drawn; nothing comes from the machine this runs on.
"""
import sys
import unicodedata
from xml.sax.saxutils import escape

# Palette. Brand: ink, chrome, paper, mute, signal. Terminal accents are the
# TUI's own dark-theme colours (internal/tui/styles.go).
INK, CHROME, PAPER, MUTE, SIGNAL = "#15171C", "#23262D", "#ECE8E1", "#80858F", "#F0524A"
AMBER, ACCENT = "#F5A623", "#5AA9FF"

FONT = 14.0
CELL = FONT * 0.6          # monospace advance
LINE = 20.0
PAD_X, PAD_Y, BAR = 22.0, 18.0, 34.0

BORDER = set("╭╮╰╯│─")


def width(ch):
    return 2 if unicodedata.east_asian_width(ch) in ("W", "F") else 1


def cells(line):
    """[(col, ch)] for every character of line."""
    out, col = [], 0
    for ch in line:
        out.append((col, ch))
        col += width(ch)
    return out, col


def style_line(line, panel, focused, header, footer, row=-1):
    """One style class per character: '', b, r, a, d, x (accent), xb (accent bold)."""
    n = len(line)
    st = [""] * n
    if header:
        # " onair · mbp    1 Live  [2 Network] ...   14:49:22"
        i = line.find("onair")
        j = line.find("    ", i)
        for k in range(i, j if j > 0 else n):
            st[k] = "b"
        a, b = line.find("["), line.find("]")
        for k in range(a, b + 1):
            st[k] = "b"
        return st
    if footer:
        return ["d"] * n

    stripped = line.strip()
    edge = "x" if focused else "d"
    if stripped.startswith("╭"):
        t0 = line.find("╭ ") + 2
        t1 = line.find(" ─", t0)
        for k in range(n):
            st[k] = "b" if t0 <= k < t1 else edge
        return st
    if stripped.startswith("╰"):
        for k, ch in enumerate(line):
            st[k] = edge if ch in BORDER or ch == " " else "d"
        return st
    if not stripped.startswith("│"):
        return st

    # A body line: │ <cursor> <content> │
    first, last = line.find("│"), line.rfind("│")
    st[first] = st[last] = edge
    body = line[first + 1:last]
    off = first + 1
    content = body.strip()

    def paint(sub, cls, start=0):
        k = body.find(sub, start)
        if k >= 0:
            for m in range(k, k + len(sub)):
                st[off + m] = cls
        return k

    paint("›", "xb")

    if panel == "Selected":
        if row == 0:
            for m in range(off, off + len(body)):
                if body[m - off] != " ":
                    st[m] = "b"
        for p in ("to drop:", "hint:"):
            paint(p, "d")
        return st

    if panel in ("Sensors", "Sensors · history"):
        if "●" in body:
            paint("●", "r")
        for tok in ("○", "—", "?", "unknown"):
            paint(tok, "d")
        return st

    if panel == "Sharing":
        if "●" in body:
            k = paint("●", "a")
            for word in ("on (discoverable)", " on "):
                if paint(word, "a", k) >= 0:
                    break
        else:
            for tok in ("○", "off", "?", "unknown"):
                paint(tok, "d")
        return st

    if panel == "Listeners":
        parts = content.split()
        if len(parts) >= 2:
            cls = {"*": "a", "127.0.0.1": "d", "[::1]": "d"}.get(parts[1], "")
            if cls:
                s = off + body.find(content)
                for m in range(s, s + len(content)):
                    st[m] = cls
        return st

    # Network / Management sections.
    if content and content.upper() == content and not any(c in content for c in "●○?›"):
        for m in range(off, off + len(body)):
            if body[m - off] != " ":
                st[m] = "b"
        return st
    if "●" in body:
        paint("●", "a")
    elif "○" in body:
        paint("○", "d")
    elif "?" in body:
        s = off + body.find("?")
        for m in range(s, off + len(body.rstrip())):
            st[m] = "d"
    return st


def render(lines, focused_title, window_title):
    cols = max(cells(l)[1] for l in lines)
    w = PAD_X * 2 + cols * CELL
    h = BAR + PAD_Y * 2 + len(lines) * LINE - (LINE - FONT)
    out = []
    out.append(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w:.0f} {h:.0f}" width="{w:.0f}" height="{h:.0f}" role="img" aria-label="{escape(window_title)}">')
    out.append(f"<title>{escape(window_title)}</title>")
    out.append("<style>"
               "text{font-family:ui-monospace,SFMono-Regular,'SF Mono',Menlo,Consolas,'DejaVu Sans Mono','Liberation Mono',monospace;"
               f"font-size:{FONT:.0f}px;fill:{PAPER};white-space:pre}}"
               f".b{{font-weight:700}}.r{{fill:{SIGNAL}}}.a{{fill:{AMBER}}}.d{{fill:{MUTE}}}"
               f".x{{fill:{ACCENT}}}.xb{{fill:{ACCENT};font-weight:700}}"
               f".wt{{font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Helvetica,Arial,sans-serif;font-size:13px;fill:{MUTE}}}"
               "</style>")
    out.append(f'<rect x="0.5" y="0.5" width="{w-1:.0f}" height="{h-1:.0f}" rx="10" fill="{INK}" stroke="{CHROME}"/>')
    out.append(f'<path d="M0.5 {BAR} V10.5 a10 10 0 0 1 10 -10 H{w-10.5:.0f} a10 10 0 0 1 10 10 V{BAR}Z" fill="{CHROME}"/>')
    for i, c in enumerate((SIGNAL, MUTE, MUTE)):
        out.append(f'<circle cx="{20 + i * 20}" cy="{BAR/2:.0f}" r="6" fill="{c}"/>')
    out.append(f'<text class="wt" x="{w/2:.0f}" y="{BAR/2 + 4.5:.1f}" text-anchor="middle">{escape(window_title)}</text>')

    panel, focused, row = None, False, -1
    for li, line in enumerate(lines):
        s = line.strip()
        if s.startswith("╭"):
            t0 = line.find("╭ ") + 2
            panel = line[t0:line.find(" ─", t0)]
            focused, row = panel == focused_title, -1
        st = style_line(line, panel, focused, li == 0, li == len(lines) - 1, row)
        row += 1
        y = BAR + PAD_Y + FONT + li * LINE - 3
        pos, _ = cells(line)
        runs, cur = [], None
        for (col, ch), cls in zip(pos, st):
            if ch == " ":
                cur = None
                continue
            if cur is None or cur[0] != cls:
                cur = [cls, [], []]
                runs.append(cur)
            cur[1].append(ch)
            cur[2].append(f"{PAD_X + col * CELL:.1f}")
        if not runs:
            continue
        parts = []
        for cls, chars, xs in runs:
            c = f' class="{cls}"' if cls else ""
            parts.append(f'<tspan{c} x="{" ".join(xs)}">{escape("".join(chars))}</tspan>')
        out.append(f'<text y="{y:.1f}">{"".join(parts)}</text>')
        if s.startswith("╰"):
            panel, focused = None, False
    out.append("</svg>")
    return "\n".join(out) + "\n"


def main():
    if len(sys.argv) < 4:
        sys.exit(__doc__)
    src, dst, focused = sys.argv[1:4]
    title = sys.argv[4] if len(sys.argv) > 4 else "onair"
    with open(src, encoding="utf-8") as f:
        lines = [l.rstrip("\n").rstrip() for l in f]
    while lines and not lines[-1]:
        lines.pop()
    with open(dst, "w", encoding="utf-8") as f:
        f.write('<?xml version="1.0" encoding="UTF-8"?>\n')
        f.write(render(lines, focused, title))


if __name__ == "__main__":
    main()
