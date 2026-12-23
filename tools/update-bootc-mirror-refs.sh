#!/usr/bin/env bash
# Bump pinned quay.io mirror refs (:YYYYMMDD) for rhel-bootc (tools/mirrors.json).

set -euo pipefail

destination=$(jq -r '.images[] | select(.name == "rhel-bootc") | .destination' tools/mirrors.json)

if [[ -n "${QUAY_TOKEN:-}" && -n "${QUAY_USER:-}" ]]; then
    echo "$QUAY_TOKEN" | skopeo login quay.io -u "$QUAY_USER" --password-stdin
fi

# Mirror tags are UTC dates YYYYMMDD
if [[ $# -ge 1 ]]; then
    pin=$1
else
    # get list of tags, filter out only YYYYMMDD tags and get the latest one
    pin=$(skopeo list-tags "docker://${destination}" \
        | jq -r '.Tags[]' \
        | sort -n \
        | tail -1)
fi

if [[ ! "$pin" =~ ^[0-9]{8}$ ]]; then
    echo "expected YYYYMMDD pin, got: '$pin'" >&2
    exit 1
fi

mirror_ref="${destination}:${pin}"
echo "using mirror ref: ${mirror_ref}"
skopeo inspect "docker://${mirror_ref}" >/dev/null

# RHEL bootc tests read the image ref from this bootcref (see imgtestlib/bootcsource.py).
bootcref=test/data/bootcrefs/rhel-10.json
tmp=$(mktemp)
jq --arg ref "$mirror_ref" '.x86_64.ref = $ref' "$bootcref" >"$tmp"
mv "$tmp" "$bootcref"
echo "  updated ${bootcref}"

cat >github_pr_body.txt <<EOF
Bump \`rhel-bootc\` bootc test refs to mirror snapshot \`${mirror_ref}\`.

Follows immutable date tags from [Mirror external images](.github/workflows/mirror.yml).
EOF
