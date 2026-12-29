"""Turns a copy of the app's static files into the instant copy: adds recorded.js before the
app's own scripts and, where the app links its files from the server root, makes those links
relative so they work under the GitHub Pages path.

Usage: python inject.py <index.html> <live-url> <label>
       [--banner SELECTOR TEXT] [--strip PREFIX ...]
"""

import hashlib
import html
import sys
import time
from pathlib import Path

args = sys.argv[1:]
index, live, label = Path(args[0]), args[1], args[2]
banner, strip = None, []
rest = args[3:]
while rest:
    if rest[0] == "--banner":
        banner, rest = (rest[1], rest[2]), rest[3:]
    elif rest[0] == "--strip":
        strip, rest = rest[1:], []
    else:
        sys.exit(f"unknown option {rest[0]}")

for f in [index, *index.parent.rglob("*.css")]:
    text = f.read_text()
    for prefix in strip:
        text = text.replace(f'"{prefix}', '"').replace(f"'{prefix}", "'")
        text = text.replace(f"url({prefix}", "url(")
    f.write_text(text)

# A version on the script's address, so a browser that cached an older copy of it loads the new one.
shim = index.parent / "recorded.js"
if shim.exists():
    ver = hashlib.sha256(shim.read_bytes()).hexdigest()[:8]
else:
    ver = str(int(time.time()))
attrs = (
    f'src="recorded.js?v={ver}" data-live="{html.escape(live)}" '
    f'data-label="{html.escape(label)}"'
)
if banner:
    attrs += (
        f' data-banner="{html.escape(banner[0])}"'
        f' data-banner-text="{html.escape(banner[1])}"'
    )
text = index.read_text()
at = text.index("<script")
index.write_text(text[:at] + f"<script {attrs}></script>\n" + text[at:])
print(f"instant copy: {index}")
