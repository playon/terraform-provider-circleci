#!/usr/bin/env bash
# Publishes a goreleaser build to a JFrog Artifactory Terraform provider repository, using
# the Provider Registry Protocol layout:
#   <repo>/<namespace>/<type>/<version>/terraform-provider-<type>_<version>_<os>_<arch>.zip
#   <repo>/<namespace>/<type>/<version>/terraform-provider-<type>_<version>_SHA256SUMS
#   <repo>/<namespace>/<type>/<version>/terraform-provider-<type>_<version>_SHA256SUMS.sig
#
# Usage: scripts/publish-to-artifactory.sh <version> [dist-dir]
#   <version>  version without the leading v, for example 1.2.0
#   dist-dir   goreleaser output directory (default: dist)
#
# Environment:
#   ARTIFACTORY_ACCESS_TOKEN  token with write access to the repository (required unless DRY_RUN=1)
#   ARTIFACTORY_URL           default https://playon.jfrog.io
#   ARTIFACTORY_REPO          default cloudeng-terraform-providers
#   PROVIDER_NAMESPACE        default playon
#   PROVIDER_TYPE             default circleci
#   DRY_RUN=1                 print what would be uploaded and send nothing
#
# The signature must verify against the key pair JFrog holds for the repository, so the
# script checks that every file exists and that the .sig verifies with gpg before it uploads.
set -euo pipefail

version="${1:?usage: $0 <version> [dist-dir]}"
dist="${2:-dist}"
url="${ARTIFACTORY_URL:-https://playon.jfrog.io}"
repo="${ARTIFACTORY_REPO:-cloudeng-terraform-providers}"
namespace="${PROVIDER_NAMESPACE:-playon}"
type="${PROVIDER_TYPE:-circleci}"
dry_run="${DRY_RUN:-0}"

prefix="terraform-provider-${type}_${version}"
sums="${dist}/${prefix}_SHA256SUMS"
sig="${sums}.sig"
base="${url}/artifactory/${repo}/${namespace}/${type}/${version}"

[[ -f "$sums" ]] || { echo "missing $sums" >&2; exit 1; }
[[ -f "$sig" ]] || { echo "missing $sig" >&2; exit 1; }

shopt -s nullglob
zips=("${dist}/${prefix}"_*.zip)
(( ${#zips[@]} > 0 )) || { echo "no ${prefix}_*.zip in ${dist}" >&2; exit 1; }

# goreleaser lists terraform-registry-manifest.json in SHA256SUMS but leaves it out of dist/.
# Put it there so the check below can be strict: every file SHA256SUMS names must exist and
# match, and every zip in dist must be named in SHA256SUMS.
manifest="${dist}/${prefix}_manifest.json"
if [[ ! -f "$manifest" ]]; then
  cp "$(dirname "${BASH_SOURCE[0]}")/../terraform-registry-manifest.json" "$manifest"
fi
(cd "$dist" && sha256sum --check --strict "$(basename "$sums")" >/dev/null) \
  || { echo "checksum mismatch or missing file in ${dist}" >&2; exit 1; }
for zip in "${zips[@]}"; do
  grep -qF "  $(basename "$zip")" "$sums" || { echo "$(basename "$zip") is not listed in $(basename "$sums")" >&2; exit 1; }
done
gpg --batch --verify "$sig" "$sums" 2>/dev/null \
  || { echo "signature does not verify for $sums" >&2; exit 1; }

if [[ "$dry_run" != 1 && -z "${ARTIFACTORY_ACCESS_TOKEN:-}" ]]; then
  echo "ARTIFACTORY_ACCESS_TOKEN is required" >&2
  exit 1
fi

upload() {
  local file="$1" target="${base}/$(basename "$1")"
  if [[ "$dry_run" == 1 ]]; then
    echo "PUT ${target}"
    return
  fi
  # Never overwrite: the token has no delete permission, and a published version must not change.
  local status
  status=$(curl --silent --show-error --output /dev/stderr --write-out '%{http_code}' \
    --request PUT --header "Authorization: Bearer ${ARTIFACTORY_ACCESS_TOKEN}" \
    --upload-file "$file" "$target")
  [[ "$status" == 201 || "$status" == 200 ]] || { echo "upload of $file failed: HTTP $status" >&2; exit 1; }
  echo "uploaded $(basename "$file")"
}

for zip in "${zips[@]}"; do upload "$zip"; done
upload "$manifest"
upload "$sums"
upload "$sig"
