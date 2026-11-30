#!/bin/bash
# Regenerate the demo images and the social-preview PNG from synthetic golden files.
# Usage: regen.sh <repo-root>   (the directory that holds internal/ and assets/)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="${1:?usage: regen.sh <repo-root>}"
td="$root/internal/tui/testdata"

python3 -I "$here/golden2svg.py" "$td/live_via_100x30.golden" "$root/assets/onair-demo.svg" "Sensors" "onair"
python3 -I "$here/golden2svg.py" "$td/network_after_tls_100x30.golden" "$root/assets/onair-network.svg" "Network" "onair"

for f in "$root"/assets/*.svg; do xmllint --noout "$f" && echo "valid: $(basename "$f")"; done

# PNG for the social preview: QuickLook renders, ImageMagick crops (macOS only).
scratch="$(mktemp -d)"
python3 -I "$here/rasterise.py" "$root/assets" "$scratch"
