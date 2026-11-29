#!/bin/sh
# Installs the omo ui (the native desktop app) on Debian-based Linux from the
# latest release's .deb package, after verifying its checksum.

set -eu

REPOSITORY="scolastico-dev/one-man-office"
PACKAGE="omo-ui"
API_URL="https://api.github.com/repos/$REPOSITORY/releases/latest"

download_stdout() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$1"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO- "$1"
    else
        echo "error: curl or wget is required" >&2
        exit 1
    fi
}

download_file() {
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$1" -o "$2"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$2" "$1"
    else
        echo "error: curl or wget is required" >&2
        exit 1
    fi
}

if [ "$(uname -s)" != "Linux" ]; then
    echo "error: this installer only supports Linux; use install-ui.ps1 on Windows" >&2
    exit 1
fi

case "$(uname -m)" in
    x86_64 | amd64) arch="amd64" ;;
    arm64 | aarch64) arch="arm64" ;;
    *)
        echo "error: unsupported architecture: $(uname -m)" >&2
        exit 1
        ;;
esac

if ! command -v dpkg >/dev/null 2>&1; then
    echo "error: the omo ui is released as a .deb package and needs a Debian-based system (apt/dpkg)" >&2
    exit 1
fi

if [ "$(id -u)" -eq 0 ]; then
    as_root=""
elif command -v sudo >/dev/null 2>&1; then
    as_root="sudo"
else
    echo "error: root rights are needed to install the package; run as root or install sudo" >&2
    exit 1
fi

release_json="$(download_stdout "$API_URL")"
tag="$(printf '%s\n' "$release_json" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
if [ -z "$tag" ]; then
    echo "error: could not determine the latest release" >&2
    exit 1
fi

version="${tag#v}"
asset="$PACKAGE-$version-linux-$arch.deb"
release_url="https://github.com/$REPOSITORY/releases/download/$tag"
tmp_dir="$(mktemp -d 2>/dev/null || mktemp -d -t omo-ui-install)"
trap 'rm -rf "$tmp_dir"' EXIT HUP INT TERM

package="$tmp_dir/$asset"
checksums="$tmp_dir/SHA256SUMS"
if ! download_file "$release_url/$asset" "$package"; then
    echo "error: release $tag has no $asset" >&2
    exit 1
fi
download_file "$release_url/SHA256SUMS" "$checksums"

expected="$(awk -v name="$asset" '$2 == name || $2 == "./" name || $2 == "*" name { print $1 }' "$checksums")"
if [ -z "$expected" ]; then
    echo "error: release checksum for $asset was not found" >&2
    exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$package" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$package" | awk '{ print $1 }')"
else
    echo "error: sha256sum or shasum is required" >&2
    exit 1
fi

if [ "$actual" != "$expected" ]; then
    echo "error: checksum verification failed for $asset" >&2
    exit 1
fi

installed_version="$(dpkg-query -W -f='${Version}' "$PACKAGE" 2>/dev/null || true)"
if [ "$installed_version" = "$version" ]; then
    echo "$PACKAGE $tag is already installed"
    exit 0
fi

# apt resolves the package's dependencies; dpkg alone would not.
if command -v apt-get >/dev/null 2>&1; then
    $as_root apt-get install -y "$package"
else
    $as_root dpkg -i "$package"
fi

if [ -n "$installed_version" ]; then
    echo "updated $PACKAGE from $installed_version to $version"
else
    echo "installed $PACKAGE $version"
fi
