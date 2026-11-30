#!/usr/bin/env python3
"""Rasterise assets/social-preview.svg to assets/social-preview.png (1280x640).

ImageMagick's built-in SVG renderer cannot resolve a CSS font-family list, so
macOS QuickLook (WebKit) renders the SVG, padded to a square because QuickLook
thumbnails are square, and ImageMagick crops the top 1280x640 back out.
Usage: rasterise.py <assets-dir> <scratch-dir>"""
import os
import re
import subprocess
import sys

assets, scratch = sys.argv[1], sys.argv[2]
src = open(f"{assets}/social-preview.svg", encoding="utf-8").read()
sq = src.replace('viewBox="0 0 1280 640" width="1280" height="640"',
                 'viewBox="0 0 1280 1280" width="1280" height="1280"', 1)
assert sq != src, "social-preview.svg header changed; update rasterise.py"
tmp = os.path.join(scratch, "social-square.svg")
open(tmp, "w", encoding="utf-8").write(sq)
subprocess.run(["/usr/bin/qlmanage", "-t", "-s", "1280", "-o", scratch, tmp], check=True, capture_output=True)
subprocess.run(["magick", tmp + ".png", "-crop", "1280x640+0+0", "+repage", "-strip",
                f"{assets}/social-preview.png"], check=True)
print(subprocess.run(["magick", "identify", f"{assets}/social-preview.png"],
                     check=True, capture_output=True, text=True).stdout.strip())
