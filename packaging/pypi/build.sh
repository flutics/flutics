#!/usr/bin/env bash
# Build one platform wheel per binary from an already-built set of release
# binaries. Nothing is compiled here: the Go binary is copied into the wheel and
# a small Python launcher execs it, so `pip install flutics` needs no toolchain.
#
#   packaging/pypi/build.sh <version> <binaries-dir> [out-dir]
#
# <binaries-dir> holds flutics_<version>_<goos>_<goarch> (+ .exe on Windows) as
# .github/workflows/release.yml builds them. Platforms without a binary are
# skipped so a partial build can still be tested locally. FLUTICS_PYPI_PACKAGES
# (space separated, default "flutics flutics-server") limits the build to some
# of the packages: the release publishes flutics and flutics-server from
# separate PyPI jobs, each with its own trusted-publishing environment.
set -euo pipefail

version=${1:?usage: packaging/pypi/build.sh <version> <binaries-dir> [out-dir]}
binaries=${2:?usage: packaging/pypi/build.sh <version> <binaries-dir> [out-dir]}
out=${3:-$PWD/pypi-dist}
python=${PYTHON:-python3}

root=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"
out=$(cd "$out" && pwd)

# npm-style key : goos : goarch : wheel platform tags (the Linux binary is
# static, so it is published for glibc and musl alike)
targets="linux-x64:linux:amd64:manylinux2014_x86_64|musllinux_1_1_x86_64
linux-arm64:linux:arm64:manylinux2014_aarch64|musllinux_1_1_aarch64
darwin-x64:darwin:amd64:macosx_11_0_x86_64
darwin-arm64:darwin:arm64:macosx_11_0_arm64
win32-x64:windows:amd64:win_amd64
win32-arm64:windows:arm64:win_arm64"

# Namespaced so a shell that defines PACKAGES cannot silently narrow the build,
# and validated so a typo fails here instead of producing an empty upload.
packages=${FLUTICS_PYPI_PACKAGES:-flutics flutics-server}
# shellcheck disable=SC2086 # a deliberate word list
for bin in $packages; do
  case "$bin" in
    flutics | flutics-server) ;;
    *)
      echo "unknown package: ${bin} (expected flutics or flutics-server)" >&2
      exit 1
      ;;
  esac
done

# shellcheck disable=SC2086 # a deliberate word list
for bin in $packages; do
  # flutics -> flutics_cli, flutics-server -> flutics_server_cli
  dist=${bin//-/_}
  module=${dist}_cli
  case "$bin" in
    flutics) summary="Flutics command-line interface" ;;
    *) summary="Flutics server" ;;
  esac

  for target in $targets; do
    key=$(echo "$target" | cut -d: -f1)
    goos=$(echo "$target" | cut -d: -f2)
    goarch=$(echo "$target" | cut -d: -f3)
    tags=$(echo "$target" | cut -d: -f4 | tr '|' ' ')
    src="$binaries/${bin}_${version}_${goos}_${goarch}"
    file=$bin
    if [ "$goos" = windows ]; then
      src="$src.exe"
      file="$bin.exe"
    fi
    if [ ! -f "$src" ]; then
      echo "skip $bin $key (no $src)"
      continue
    fi

    dir="$work/$dist-$key"
    info="$dir/$dist-$version.dist-info"
    mkdir -p "$dir/$module/bin"
    touch "$dir/$module/__init__.py"
    sed "s/@BIN@/$bin/" "$root/launcher.py.in" > "$dir/$module/launcher.py"
    cp "$src" "$dir/$module/bin/$file"
    chmod 755 "$dir/$module/bin/$file"

    # METADATA and the entry point do not depend on the platform tag; WHEEL does,
    # so it is rewritten and packed once per tag.
    mkdir -p "$info"
    cat > "$info/METADATA" <<EOF
Metadata-Version: 2.1
Name: $bin
Version: $version
Summary: $summary
Home-page: https://github.com/flutics/flutics
License: Elastic-2.0
Requires-Python: >=3.8
Description-Content-Type: text/markdown

$summary ($goos $goarch). The platform binary is bundled in this wheel; the
\`$bin\` console script runs it.
EOF

    cat > "$info/entry_points.txt" <<EOF
[console_scripts]
$bin = $module.launcher:main
EOF

    for tag in $tags; do
      cat > "$info/WHEEL" <<EOF
Wheel-Version: 1.0
Generator: flutics-packaging
Root-Is-Purelib: false
Tag: py3-none-$tag
EOF
      "$python" -m wheel pack "$dir" -d "$out"
    done
  done
done
