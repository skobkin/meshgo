#!/bin/sh
# Converts SVG strokes to filled outlines in place. Requires Inkscape.
# Fyne doesn't scale stroke-width with the viewBox, so a stroked icon turns into
# hairlines at large sizes.
#
# Usage: sh outline-icons.sh <folder or SVG file>...
set -eu

if [ "$#" -eq 0 ]; then
    echo "usage: $0 <folder or SVG file>..." >&2
    exit 2
fi

tmp=$(mktemp -d)
out=
trap 'rm -rf "$tmp"; if [ -n "$out" ]; then rm -f "$out"; fi' EXIT

# Inkscape writes editor attributes and lowercase colours in style attributes.
# Keep the files plain, with fill="#RRGGBB" as in the hand-written ones.
tidy() {
    tr '\r\n' '  ' < "$1" | awk '
    {
        s = $0
        gsub(/<\?xml[^>]*>/, "", s)
        gsub(/<defs[^>]*\/>/, "", s)
        gsub(/ +(id|version|xmlns:svg)="[^"]*"/, "", s)
        done = ""
        while (match(s, / style="[^"]*"/)) {
            style = substr(s, RSTART + 8, RLENGTH - 9)
            done = done substr(s, 1, RSTART - 1)
            s = substr(s, RSTART + RLENGTH)
            n = split(style, decls, ";")
            for (i = 1; i <= n; i++) {
                if (split(decls[i], kv, ":") != 2) continue
                if (kv[1] == "stroke" && kv[2] != "none") exit 1
                if (kv[1] ~ /^stroke/) continue
                if (kv[2] ~ /^#/) kv[2] = toupper(kv[2])
                done = done " " kv[1] "=\"" kv[2] "\""
            }
        }
        s = done s
        if (s ~ / stroke="[^n]/) exit 1
        gsub(/ stroke(-[a-z]+)?="[^"]*"/, "", s)
        gsub(/[ \t]+/, " ", s)
        gsub(/ \/>/, "/>", s)
        gsub(/ >/, ">", s)
        gsub(/> *</, ">\n<", s)
        sub(/^ /, "", s)
        sub(/ $/, "", s)
        n = split(s, lines, "\n")
        for (i = 1; i <= n; i++) {
            indent = (lines[i] ~ /^<\/?svg/) ? "" : "  "
            print indent lines[i]
        }
    }'
}

convert() {
    # Nothing to do, so a second run leaves the file as it is.
    grep -q stroke "$1" || return 0

    rm -f "$tmp/out.svg"
    cp "$1" "$tmp/in.svg"
    # Relative names: the action list can't quote a path.
    (cd "$tmp" && inkscape \
        --actions="select-all:all;object-stroke-to-path;export-plain-svg;export-filename:out.svg;export-do" \
        in.svg)
    if ! grep -q '</svg>' "$tmp/out.svg" || ! tidy "$tmp/out.svg" > "$tmp/tidy.svg"; then
        echo "$1: strokes could not be converted, file left unchanged" >&2
        exit 1
    fi

    # Next to the target, so that the final rename is atomic. The copy keeps the
    # mode of the original.
    out="$1.tmp.$$"
    cp -p "$1" "$out"
    cat "$tmp/tidy.svg" > "$out"
    mv "$out" "$1"
    out=
    echo "converted $1"
}

for arg in "$@"
do
    if [ -d "$arg" ]; then
        for file in "$arg"/*.svg
        do
            convert "$file"
        done
    else
        convert "$arg"
    fi
done
