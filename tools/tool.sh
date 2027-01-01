#!/usr/bin/env bash
# tool.sh <name> [argument...]: run a program of tools.lock.
#
# On Linux on amd64, where CI runs, that is the binary its own project has
# released, held to the checksum in tools.lock and kept in .cache/tools.
# Elsewhere Go builds it from its module, as it does with TOOLS_FROM_SOURCE=1;
# the two that are not written in Go have to be installed there.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
name=${1:?usage: tool.sh <name> [argument...]}
shift
version=
read -r _ version module sum url < <(grep -E "^$name " "$root/tools/tools.lock" || true) || true
if [ -z "$version" ]; then
	echo "tool.sh: no $name in tools/tools.lock" >&2
	exit 2
fi

if [ "$url" = - ] || [ "${TOOLS_FROM_SOURCE:-}" = 1 ] || [ "$(uname -sm)" != "Linux x86_64" ]; then
	if [ "$module" != - ]; then
		exec go run "$module@$version" "$@"
	fi
	if command -v "$name" >/dev/null; then
		exec "$name" "$@"
	fi
	echo "tool.sh: install $name $version first; its project releases no Go module" >&2
	exit 2
fi

bin="$root/.cache/tools/$name-$version"
if [ ! -x "$bin" ]; then
	url=${url//'{version}'/$version}
	url=${url//'{number}'/${version#v}}
	mkdir -p "$root/.cache/tools"
	tmp=$(mktemp -d "$root/.cache/tools/tmp.XXXXXX")
	trap 'rm -rf "$tmp"' EXIT
	curl -fsSL --retry 3 -o "$tmp/download" "$url"
	echo "$sum  $tmp/download" | sha256sum --check --strict --quiet >&2
	case $url in
	*.tar.gz)
		mkdir "$tmp/files"
		tar -xzf "$tmp/download" -C "$tmp/files"
		find "$tmp/files" -type f -name "$name" -exec mv {} "$tmp/$name" \;
		;;
	*) mv "$tmp/download" "$tmp/$name" ;;
	esac
	chmod +x "$tmp/$name"
	mv "$tmp/$name" "$bin"
	rm -rf "$tmp"
	trap - EXIT
fi
exec "$bin" "$@"
