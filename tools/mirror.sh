#!/usr/bin/env bash
# Mirror external container images into the org registry under immutable
# date tags. Image list: tools/mirrors.json.

set -euo pipefail

mirrors_config=tools/mirrors.json

echo "$QUAY_TOKEN" | skopeo login quay.io -u "$QUAY_USER" --password-stdin

tag="$(date -u +%Y%m%d)"

while read -r image; do
    name=$(jq -r '.name' <<<"$image")
    upstream=$(jq -r '.upstream' <<<"$image")
    destination=$(jq -r '.destination' <<<"$image")

    dest="docker://${destination}:${tag}"
    echo "mirroring ${name} from ${upstream} to ${destination}:${tag}"

    if ! skopeo inspect "$dest" >/dev/null 2>&1; then
        skopeo copy --all "docker://${upstream}" "$dest"
    fi

    echo "    digest: $(skopeo inspect "docker://${upstream}" | jq -r .Digest)"
done < <(jq -c '.images[]' "$mirrors_config")
