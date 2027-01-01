#!/usr/bin/env bash
# dist.sh [os/arch...]: the archives of a release, in dist/, and their
# checksums. Without arguments for every system there is one for.
#
# An archive has both programs and what they look for beside them: the
# example configurations, the words of the chat filter, the checksums of the
# maps, the instruments; and the licences and a list of what is in the
# programs (sbom.spdx.json). The game's content is not in it: README.md, "From
# a release", says how to get it. tools/dist-check.sh does what it says.
set -euo pipefail
cd "$(dirname "$0")/.."

version=${IMAGE_TAG:-$(tools/version.sh)}
targets=("$@")
if [ ${#targets[@]} = 0 ]; then
	targets=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 freebsd/amd64)
fi

rm -rf dist
mkdir dist
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
(
	IFS=,
	go run ./tools/notices -targets "${targets[*]}" -o "$stage/THIRD_PARTY_NOTICES" ./cmd/goscape ./cmd/goscape-cli
)

for target in "${targets[@]}"; do
	os=${target%/*}
	name="goscape-$version-$os-${target#*/}"
	dir="$stage/$name"
	echo "$name"
	mkdir -p "$dir/data" "$dir/public"
	GOOS=$os GOARCH=${target#*/} make -s goscape goscape-cli BIN_DIR="$dir" IMAGE_TAG="$version"
	cp LICENSE NOTICE README.md content.lock "$stage/THIRD_PARTY_NOTICES" "$dir/"
	cp -R examples "$dir/"
	cp -R data/raw "$dir/data/"
	cp public/SCC1_Florestan.sf2 "$dir/public/"
	SYFT_CHECK_FOR_APP_UPDATE=false SYFT_GOLANG_SEARCH_LOCAL_MOD_CACHE_LICENSES=true tools/tool.sh syft scan "dir:$dir" \
		--source-name goscape --source-version "$version" -q -o "spdx-json=$dir/sbom.spdx.json"
	if [ "$os" = windows ]; then
		(cd "$stage" && zip -qrX "$OLDPWD/dist/$name.zip" "$name")
	else
		tar -C "$stage" --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$(git log -1 --format=%ct)" \
			-cf - "$name" | gzip -9n >"dist/$name.tar.gz"
	fi
	rm -rf "$dir"
done

cd dist
sha256sum goscape-* | tee SHA256SUMS
