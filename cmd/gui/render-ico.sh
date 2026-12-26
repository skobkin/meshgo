#!/bin/sh
# Renders icon_windows.ico next to this script. Requires Inkscape and ImageMagick 7.
set -eu
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
art="$here/../../internal/resources/ui/app_icons/receiver"
tmp=$(mktemp -d)
# Next to the target, so that the final rename is atomic.
out="$here/.icon_windows.ico.$$"
trap 'rm -rf "$tmp" "$out"' EXIT
# Use the small optical size at 16–32 px, in the launcher's theme-independent colour.
sed 's/#53E4B2/#0BAB7D/g' "$art/tray-dark.svg" > "$tmp/small.svg"
set --
for size in 16 20 24 32 40 48 64 96 128 256
do
    src="$art/launcher.svg"
    if [ "$size" -le 32 ]; then src="$tmp/small.svg"; fi
    inkscape "$src" --export-background-opacity=0 --export-width="$size" --export-filename="$tmp/$size.png"
    set -- "$@" "$tmp/$size.png"
done
magick "$@" -alpha on -type TrueColorAlpha -depth 8 -strip "$tmp/icon_windows.ico"
cp "$tmp/icon_windows.ico" "$out"
mv "$out" "$here/icon_windows.ico"
