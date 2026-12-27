#!/usr/bin/env bash
# Copyright 2026 The Kubernetes Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.
#
# One-shot check that every NFD release artifact for a given version is
# available and holds what it should: container images on registry.k8s.io and
# the binaries in them, the OCI Helm chart, the gh-pages classic Helm repo
# index entry, and the GitHub release assets (chart .tgz and .tgz.prov).
# Written after v0.19.0 shipped with the container images promoted but the
# Helm chart digest missed, because the release checklist only mentioned
# images (see .github/ISSUE_TEMPLATE).
#
# A check that cannot run counts as failed.

set -euo pipefail

this="$(basename "$0")"
repo_root="$(cd "$(dirname "$0")/.." && pwd)"

usage() {
  cat <<EOF
Usage: $this [-h] [-c] [-f CHART] VERSION

  VERSION   release version, with or without a leading "v" (e.g. 0.19.0 or
            v0.19.0). With -c, a tag in the staging registry, used as it is.

Options:
  -h        show this help and exit
  -c        check a release candidate, or a release before its promotion: only
            the staging images and CHART. Needs -f. Staging images have no
            signature, because the promotion adds it.
  -f CHART  check the signature of this chart file, with its .prov file next to
            it, instead of 4 and 5, which need a published GitHub release

Runs these checks for VERSION and exits non-zero if any of them fail:
  1. container images on registry.k8s.io (default, minimal, full), with the
     same digests as in the staging registry, and signed by the Kubernetes
     image promoter
  2. the binaries in those images, on every platform: Go version, version
     stamp, and modules with a known vulnerability that has a fix
  3. the OCI Helm chart on registry.k8s.io
  4. the gh-pages classic Helm repo index entry
  5. the GitHub release assets (chart .tgz and .tgz.prov), signed by a key in
     hack/release-keyring.gpg
EOF
}

candidate=
chart=
while getopts "hcf:" opt; do
  case $opt in
    h)
      usage
      exit 0
      ;;
    c) candidate=y ;;
    f) chart="$OPTARG" ;;
    *)
      usage
      exit 1
      ;;
  esac
done
shift "$((OPTIND - 1))"

if [[ $# -ne 1 ]] || [[ -n "$candidate" && -z "$chart" ]]; then
  usage
  exit 1
fi

if [[ -n "$candidate" ]]; then
  version="$1"
  tag="$1"
else
  version="${1#v}"
  tag="v${version}"
fi

missing_tools=""
for tool in cosign crane curl go govulncheck helm jq tar; do
  command -v "$tool" >/dev/null 2>&1 || missing_tools+=" ${tool}"
done
if [[ -n "$missing_tools" ]]; then
  cat >&2 <<EOF
ERROR: missing tools:${missing_tools}
Three of the tools come from Go modules:
  go install github.com/sigstore/cosign/v3/cmd/cosign@latest
  go install github.com/google/go-containerregistry/cmd/crane@latest
  go install golang.org/x/vuln/cmd/govulncheck@latest
EOF
  exit 1
fi

registry="registry.k8s.io/nfd"
staging_registry="gcr.io/k8s-staging-nfd"
# Sorted. The same platforms as in scripts/test-infra/push-image.sh.
platforms="linux/amd64 linux/arm64 linux/ppc64le linux/s390x"
chart_oci_ref="oci://registry.k8s.io/nfd/charts/node-feature-discovery"
gh_pages_index_url="https://kubernetes-sigs.github.io/node-feature-discovery/charts/index.yaml"
gh_release_download_url="https://github.com/kubernetes-sigs/node-feature-discovery/releases/download/${tag}"
keyring="${repo_root}/hack/release-keyring.gpg"
# https://kubernetes.io/docs/tasks/administer-cluster/verify-signed-artifacts/
promoter="krel-trust@k8s-releng-prod.iam.gserviceaccount.com"
promoter_issuer="https://accounts.google.com"
# A go.mod without a toolchain line stands for the version in its go line.
min_go_version="$(go mod edit -json "${repo_root}/go.mod" | jq -r '.Toolchain // "go\(.Go)"')"

workdir="$(mktemp -d)"
trap 'rm -rf "$workdir"' EXIT

check_names=()
check_statuses=()
check_details=()

record() {
  check_names+=("$1")
  check_statuses+=("$2")
  check_details+=("${3:-}")
}

# record_unless NAME PROBLEM
# Records a FAIL with PROBLEM as the detail, or a PASS when PROBLEM is empty.
record_unless() {
  if [[ -n "$2" ]]; then
    record "$1" "FAIL" "$2"
  else
    record "$1" "PASS"
  fi
}

# go_at_least VERSION MINIMUM
# Compares releases such as go1.27.5. Anything else, for example a pre-release
# or a development build, counts as too old.
go_at_least() {
  local release='^go[0-9]+(\.[0-9]+)+$'
  [[ "$1" =~ $release && "$2" =~ $release ]] || return 1
  [[ "$(printf '%s\n' "$1" "$2" | sort -V | head -n 1)" == "$2" ]]
}

# check_binaries SUBJECT REF VERSION_SYMBOL BINARY...
# Checks each BINARY in REF, an image for a single platform.
check_binaries() {
  local subject="$1" ref="$2" version_symbol="$3"
  shift 3
  local rootfs="${workdir}/rootfs" scans="${workdir}/scans" findings="${workdir}/findings"
  local binary name info go_version ldflags fixable unfixable
  local old_go="" bad_stamp="" unscanned=""

  echo "Checking the binaries in ${subject}" >&2
  rm -rf "$rootfs"
  mkdir "$rootfs"
  if ! crane export "$ref" - | tar -xf - -C "$rootfs" "$@"; then
    record "binaries ${subject}" "FAIL" "could not extract $* from ${ref}"
    return
  fi

  : >"$scans"
  for binary in "$@"; do
    name="${binary##*/}"
    info="$(go version -m -json "${rootfs}/${binary}")" || info="{}"
    go_version="$(jq -r '.GoVersion // "unknown"' <<<"$info")"
    ldflags="$(jq -r '[.Settings[]? | select(.Key == "-ldflags") | .Value] | join(" ")' <<<"$info")"
    go_at_least "$go_version" "$min_go_version" || old_go+=" ${name}(${go_version})"
    [[ " ${ldflags} " == *" -X ${version_symbol}=${tag} "* ]] || bad_stamp+=" ${name}"
    # The binaries are stripped, so a deeper scan than -scan module finds the
    # same vulnerabilities, but sometimes names the wrong module.
    govulncheck -mode=binary -scan module -format json "${rootfs}/${binary}" >>"$scans" || unscanned+=" ${name}"
  done
  record_unless "Go version ${subject}" "${old_go:+want ${min_go_version} or later:${old_go}}"
  record_unless "version stamp ${subject}" "${bad_stamp:+want ${tag}:${bad_stamp}}"

  if [[ -n "$unscanned" ]]; then
    record "vulnerabilities ${subject}" "FAIL" "govulncheck failed:${unscanned}"
    return
  fi
  jq -c '.finding // empty | {id: .osv, module: .trace[0].module, version: .trace[0].version, fix: .fixed_version}' "$scans" >"$findings"
  cat "$findings" >>"${workdir}/all-findings"
  fixable="$(jq -s 'map(select(.fix).id) | unique | length' "$findings")"
  unfixable="$(jq -s 'map(select(.fix | not).id) | unique | length' "$findings")"
  if [[ "$fixable" -eq 0 ]]; then
    record "vulnerabilities ${subject}" "PASS" "${unfixable} without a fix"
  else
    record "vulnerabilities ${subject}" "FAIL" "${fixable} with a fix, ${unfixable} without"
  fi
}

# build_inputs REPO INDEX
# Prints the builder and base images that the build recorded in the image index
# INDEX (JSON), as IMAGE:TAG@DIGEST. Fails if a part of the record is missing.
build_inputs() {
  local repo="$1" index="$2" attestations attestation layer
  attestations="$(jq -er '.manifests[] | select(.annotations["vnd.docker.reference.type"] == "attestation-manifest") | .digest' <<<"$index")" || return 1
  for attestation in $attestations; do
    layer="$(crane manifest "${repo}@${attestation}" |
      jq -er '.layers[] | select(.annotations["in-toto.io/predicate-type"] == "https://slsa.dev/provenance/v1") | .digest')" || return 1
    crane blob "${repo}@${layer}" | jq -er '.predicate.buildDefinition.resolvedDependencies[]
      | select(.uri | startswith("pkg:docker/"))
      | (.uri | ltrimstr("pkg:docker/") | split("?")[0] | sub("@"; ":")) + "@sha256:" + .digest.sha256' || return 1
  done
}

# check_promoter_signature SUBJECT REF
# Checks that the Kubernetes image promoter signed REF, an image with its digest.
check_promoter_signature() {
  local name="promoter signature $1" output
  local args=(--certificate-identity "$promoter" --certificate-oidc-issuer "$promoter_issuer" "$2")
  # The promoter signs in the older of cosign's two formats. cosign 3 needs
  # --new-bundle-format=false to check it, because the image also has records in
  # the newer format. The second call is for cosign 2.2 to 2.4, which do not
  # know that option, and for signatures in the newer format.
  # cosign 2.6.3 to 2.6.6 check the promoter's signed record of the promotion
  # instead, and 3.0 to 3.1.5 fall back to it. It names the same digest.
  if output="$(cosign verify --new-bundle-format=false "${args[@]}" 2>&1 || cosign verify "${args[@]}" 2>&1)"; then
    record "$name" "PASS" "by ${promoter}"
  else
    echo "${name}: ${output}" >&2
    record "$name" "FAIL" "could not verify a signature by ${promoter}, see the cosign errors above"
  fi
}

# check_image_repo NAME TAGS VERSION_SYMBOL BINARY...
# Checks the images NAME:TAG for each of the space-separated TAGS. BINARY is a
# path in the image, and VERSION_SYMBOL is the Go variable that the build sets
# to the version. To cover another image repository, add another call.
check_image_repo() {
  local name="$1" tags="$2" version_symbol="$3"
  shift 3
  local image_tag subject repo digest staging_digest index found entry checked=""
  for image_tag in $tags; do
    subject="${name}:${image_tag}"
    staging_digest="$(crane digest "${staging_registry}/${subject}")" || staging_digest=""
    if [[ -n "$candidate" ]]; then
      repo="${staging_registry}/${name}"
      digest="$staging_digest"
    else
      repo="${registry}/${name}"
      digest="$(crane digest "${registry}/${subject}")" || digest=""
    fi

    if [[ -z "$digest" ]]; then
      record "image ${subject}" "FAIL" "manifest not resolvable for ${repo}:${image_tag}"
      continue
    fi
    if [[ "$digest" == "$staging_digest" ]]; then
      record "image ${subject}" "PASS" "$digest"
    else
      record "image ${subject}" "FAIL" "${digest} in ${registry}, ${staging_digest:-not resolvable} in ${staging_registry}"
    fi
    echo "${repo}:${image_tag}@${digest}" >>"${workdir}/digests"

    # The default and the minimal tag name the same image.
    [[ " ${checked} " != *" ${digest} "* ]] || continue
    checked+=" ${digest}"

    if [[ -z "$candidate" ]]; then
      check_promoter_signature "$subject" "${repo}@${digest}"
    fi
    index="$(crane manifest "${repo}@${digest}")" || index="{}"
    if build_inputs "$repo" "$index" >>"${workdir}/inputs"; then
      record "build inputs ${subject}" "PASS"
    else
      record "build inputs ${subject}" "FAIL" "could not read the recorded builder and base images"
    fi
    found="$(jq -r '[.manifests[]?.platform | select(.os != "unknown") | "\(.os)/\(.architecture)"] | sort | join(" ")' <<<"$index")"
    if [[ "$found" == "$platforms" ]]; then
      record "platforms ${subject}" "PASS"
    else
      record "platforms ${subject}" "FAIL" "want ${platforms}, found ${found:-none}"
    fi
    for entry in $(jq -r '.manifests[]? | select(.platform.os != "unknown") | "\(.platform.os)/\(.platform.architecture)@\(.digest)"' <<<"$index"); do
      check_binaries "${subject} ${entry%%@*}" "${repo}@${entry#*@}" "$version_symbol" "$@"
    done
  done
}

check_oci_chart() {
  local name="OCI chart ${version}"
  local dir
  dir="$(mktemp -d)"
  if helm pull "$chart_oci_ref" --version "$version" -d "$dir" >/dev/null 2>&1; then
    record "$name" "PASS"
  else
    record "$name" "FAIL" "helm pull ${chart_oci_ref} --version ${version} did not resolve"
  fi
  rm -rf "$dir"
}

check_gh_pages_index() {
  local name="gh-pages Helm index ${version}"
  local index
  if ! index="$(curl -sfL "$gh_pages_index_url")"; then
    record "$name" "FAIL" "could not fetch ${gh_pages_index_url}"
    return
  fi
  local escaped_version="${version//./\\.}"
  if grep -qE "^[[:space:]]*version:[[:space:]]*${escaped_version}[[:space:]]*$" <<<"$index"; then
    record "$name" "PASS"
  else
    record "$name" "FAIL" "no entry with version: ${version} in ${gh_pages_index_url}"
  fi
}

# check_chart_signature CHART
check_chart_signature() {
  local name="chart signature ${1##*/}" output
  if output="$(helm verify --keyring "$keyring" "$1" 2>&1)"; then
    record "$name" "PASS" "key $(sed -n 's/^Using Key With Fingerprint: //p' <<<"$output")"
  else
    record "$name" "FAIL" "$(tail -n 1 <<<"$output")"
  fi
}

check_gh_release_assets() {
  local name="GitHub release assets ${tag}"
  local chart_tgz="node-feature-discovery-chart-${version}.tgz"
  local asset
  for asset in "$chart_tgz" "${chart_tgz}.prov"; do
    if ! curl -sfL -o "${workdir}/${asset}" "${gh_release_download_url}/${asset}"; then
      record "$name" "FAIL" "could not fetch ${gh_release_download_url}/${asset}"
      return
    fi
  done
  record "$name" "PASS"
  check_chart_signature "${workdir}/${chart_tgz}"
}

check_image_repo node-feature-discovery "${tag} ${tag}-minimal ${tag}-full" \
  sigs.k8s.io/node-feature-discovery/pkg/version.version \
  usr/bin/nfd usr/bin/nfd-master usr/bin/nfd-worker usr/bin/nfd-topology-updater usr/bin/nfd-gc usr/bin/kubectl-nfd
if [[ -z "$candidate" ]]; then
  check_oci_chart
fi
if [[ -n "$chart" ]]; then
  check_chart_signature "$chart"
else
  check_gh_pages_index
  check_gh_release_assets
fi

width=0
for name in "${check_names[@]}"; do
  if [[ ${#name} -gt $width ]]; then
    width=${#name}
  fi
done

echo
echo "Release artifact verification for version ${version} (${tag})"
echo "-------------------------------------------------------------"
failed=0
for i in "${!check_names[@]}"; do
  status="${check_statuses[$i]}"
  detail="${check_details[$i]}"
  printf "%-${width}s %s\n" "${check_names[$i]}" "${status}${detail:+ ${detail}}"
  [[ "$status" == "FAIL" ]] && failed=1
done
echo "-------------------------------------------------------------"

if [[ -s "${workdir}/all-findings" ]]; then
  echo "Known vulnerabilities in the binaries (only those with a fix fail the check):"
  jq -rs 'unique_by([.id, .module, .version])[] | "  \(.id) \(.module) \(.version): " + if .fix then "fixed in \(.fix)" else "no fix" end' "${workdir}/all-findings"
  echo
fi
if [[ -s "${workdir}/digests" ]]; then
  echo "Digests for the release issue (release images, then builder and base images):"
  sed 's/^/  /' "${workdir}/digests"
  sort -u "${workdir}/inputs" | sed 's/^/  /'
  echo
fi

if [[ -n "$candidate" ]]; then
  echo "Not checked (-c): image signatures, everything on registry.k8s.io, the gh-pages index and the GitHub release assets"
elif [[ -n "$chart" ]]; then
  echo "Not checked (-f): the gh-pages index and the GitHub release assets"
fi
if [[ "$failed" -eq 1 ]]; then
  echo "RESULT: FAIL - one or more release artifacts are missing or wrong for ${version}"
  exit 1
fi
echo "RESULT: PASS - all checked release artifacts are good for ${version}"
