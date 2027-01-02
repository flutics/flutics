#!/usr/bin/env bash
# Pack the npm packages for an already-built set of release binaries.
#
#   packaging/npm/build.sh <version> <binaries-dir> [out-dir]
#
# <binaries-dir> holds the release binaries named
# flutics_<version>_<goos>_<goarch> (and flutics-server_..., with .exe on
# Windows), exactly as .github/workflows/release.yml builds them. Platforms
# without a binary are skipped so a partial build can still be tested locally.
#
# Tarballs land in <out-dir> (default ./npm-dist) together with npm-packages.txt,
# a "<name> <tarball>" line per package, platform packages first so the shims
# that depend on them can be published in file order.
set -euo pipefail

version=${1:?usage: packaging/npm/build.sh <version> <binaries-dir> [out-dir]}
binaries=${2:?usage: packaging/npm/build.sh <version> <binaries-dir> [out-dir]}
out=${3:-$PWD/npm-dist}

root=$(cd "$(dirname "$0")" && pwd)
license=$(cd "$root/../.." && pwd)/LICENSE
[ -f "$license" ] || { echo "missing $license" >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"
out=$(cd "$out" && pwd)
list="$out/npm-packages.txt"
: > "$list"

# npm platform suffix (process.platform-process.arch) to Go target.
targets="linux-x64:linux:amd64 linux-arm64:linux:arm64 darwin-x64:darwin:amd64 darwin-arm64:darwin:arm64 win32-x64:windows:amd64 win32-arm64:windows:arm64"

pack() {
  local name
  name=$(node -p "require('./package.json').name" 2>/dev/null || true)
  local tgz
  tgz=$(npm pack --pack-destination "$out" 2>/dev/null | tail -n 1)
  echo "$name $out/$tgz" >> "$list"
  echo "packed $name $out/$tgz"
}

for bin in flutics flutics-server; do
  for target in $targets; do
    key=${target%%:*}
    rest=${target#*:}
    goos=${rest%%:*}
    goarch=${rest#*:}
    src="$binaries/${bin}_${version}_${goos}_${goarch}"
    file=$bin
    if [ "$goos" = windows ]; then
      src="$src.exe"
      file="$bin.exe"
    fi
    if [ -f "$src" ]; then
      dir="$work/$bin-$key"
      mkdir -p "$dir/bin"
      cp "$src" "$dir/bin/$file"
      chmod 755 "$dir/bin/$file"
      cp "$license" "$dir/LICENSE"
      sed -e "s/@NAME@/$bin-$key/" \
          -e "s/@BIN@/$bin/" \
          -e "s/@OS@/${key%-*}/" \
          -e "s/@CPU@/${key#*-}/" \
          -e "s/\"0.0.0\"/\"$version\"/" \
          "$root/platform/package.json" > "$dir/package.json"
      (cd "$dir" && pack)
    else
      echo "skip @flutics/$bin-$key (no $src)"
    fi
  done

  dir="$work/$bin"
  mkdir -p "$dir/bin"
  cp "$root/$bin/bin/"*.js "$dir/bin/"
  cp "$license" "$dir/LICENSE"
  if [ -f "$root/$bin/README.md" ]; then
    cp "$root/$bin/README.md" "$dir/README.md"
  fi
  sed "s/\"0.0.0\"/\"$version\"/" "$root/$bin/package.json" > "$dir/package.json"
  (cd "$dir" && pack)
done

# @flutics/sdk types-only package (packed last for first-time npm publish ordering).
dir="$work/sdk"
mkdir -p "$dir"
cp "$root/../../internal/scaffold/sdk.d.ts" "$dir/index.d.ts"
cp "$root/sdk/index.js" "$root/sdk/README.md" "$dir/"
cp "$license" "$dir/LICENSE"
sed "s/\"0.0.0\"/\"$version\"/" "$root/sdk/package.json" > "$dir/package.json"
(cd "$dir" && pack)
