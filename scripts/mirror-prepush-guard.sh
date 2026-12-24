#!/usr/bin/env bash
# Fail-closed pre-push guard for .github/workflows/nas-mirror.yml.
# Inspects BOTH destination tags BEFORE pushing either tag:
#   - Existing tag whose config digest == EXPECTED_IMAGE_ID -> SKIP
#   - Genuinely absent tag (unambiguous not-found)          -> PUSH
#   - Existing tag with different config digest             -> ABORT (exit 1)
#   - Any ambiguous / auth / network / 5xx / parse error    -> ABORT (exit 1)
#
# Never echoes REGISTRY_HOST or raw stderr containing registry endpoints.

set -euo pipefail

: "${REGISTRY_HOST:?REGISTRY_HOST is required}"
: "${REPO_LOWER:?REPO_LOWER is required}"
: "${VERSION_TAG:?VERSION_TAG is required}"
: "${SHA_TAG:?SHA_TAG is required}"
: "${EXPECTED_IMAGE_ID:?EXPECTED_IMAGE_ID is required}"

if [[ ! "${EXPECTED_IMAGE_ID}" =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "ERROR: EXPECTED_IMAGE_ID must be a sha256 digest" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
cleanup() { rm -rf "${TMP_DIR}"; }
trap cleanup EXIT

run_inspect() {
  local ref="$1"
  local out_file="$2"
  local err_file="$3"
  if [ -n "${INSPECT_CMD:-}" ]; then
    "${INSPECT_CMD}" "${ref}" >"${out_file}" 2>"${err_file}"
  else
    docker buildx imagetools inspect --raw "${ref}" >"${out_file}" 2>"${err_file}"
  fi
}

check_tag() {
  local tag="$1"
  local ref="${REGISTRY_HOST}/${REPO_LOWER}:${tag}"
  local out_file="${TMP_DIR}/out-${tag}.json"
  local err_file="${TMP_DIR}/err-${tag}.txt"

  if run_inspect "${ref}" "${out_file}" "${err_file}"; then
    if ! jq -e 'type == "object"' "${out_file}" >/dev/null 2>&1; then
      echo "ERROR: destination tag '${tag}' returned non-object manifest; aborting fail-closed" >&2
      return 1
    fi

    local config_digest
    config_digest="$(jq -r '.config.digest // empty' "${out_file}")"
    if [ -n "${config_digest}" ]; then
      if [ "${config_digest}" = "${EXPECTED_IMAGE_ID}" ]; then
        echo "PRE-PUSH: <REGISTRY_HOST>/${REPO_LOWER}:${tag} already exists with matching config digest (${config_digest}); will SKIP push" >&2
        printf 'SKIP\n'
        return 0
      fi
      echo "ERROR: destination tag '${tag}' already exists with DIFFERENT config digest (remote=${config_digest}, expected=${EXPECTED_IMAGE_ID}); aborting before pushing either tag" >&2
      return 1
    fi

    # Handle OCI image index / Docker manifest list
    if jq -e '(.manifests | type) == "array"' "${out_file}" >/dev/null 2>&1; then
      local total_non_att amd64_count amd64_digest
      total_non_att="$(jq -r '[.manifests[] | select((.annotations["vnd.docker.reference.type"] // "") != "attestation-manifest")] | length' "${out_file}")"
      amd64_count="$(jq -r '[.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64" and (.annotations["vnd.docker.reference.type"] // "") != "attestation-manifest")] | length' "${out_file}")"
      amd64_digest="$(jq -r '[.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64" and (.annotations["vnd.docker.reference.type"] // "") != "attestation-manifest") | .digest][0] // empty' "${out_file}")"

      if [ "${total_non_att}" = "1" ] && [ "${amd64_count}" = "1" ] && [[ "${amd64_digest}" =~ ^sha256:[0-9a-f]{64}$ ]]; then
        local child_out="${TMP_DIR}/child-${tag}.json"
        local child_err="${TMP_DIR}/child-err-${tag}.txt"
        if ! run_inspect "${REGISTRY_HOST}/${REPO_LOWER}@${amd64_digest}" "${child_out}" "${child_err}"; then
          echo "ERROR: failed to inspect child linux/amd64 manifest for destination tag '${tag}'; aborting fail-closed" >&2
          return 1
        fi
        local child_cfg
        child_cfg="$(jq -r '.config.digest // empty' "${child_out}" 2>/dev/null || true)"
        if [ "${child_cfg}" = "${EXPECTED_IMAGE_ID}" ]; then
          echo "PRE-PUSH: <REGISTRY_HOST>/${REPO_LOWER}:${tag} (index -> linux/amd64) already matches config digest (${child_cfg}); will SKIP push" >&2
          printf 'SKIP\n'
          return 0
        fi
        echo "ERROR: destination tag '${tag}' index resolves to DIFFERENT config digest (remote=${child_cfg:-unknown}, expected=${EXPECTED_IMAGE_ID}); aborting before pushing either tag" >&2
        return 1
      fi

      echo "ERROR: destination tag '${tag}' is an incompatible manifest list (non_attestation=${total_non_att}, linux_amd64=${amd64_count}); aborting before pushing either tag" >&2
      return 1
    fi

    echo "ERROR: destination tag '${tag}' manifest lacks config.digest and manifests array; aborting fail-closed" >&2
    return 1
  fi

  # Non-zero inspect exit: classify strictly fail-closed.
  local err_lower
  err_lower="$(tr '[:upper:]' '[:lower:]' < "${err_file}")"

  # Reject any auth, permission, server, rate-limit, TLS, or network error even if text also mentions not found.
  if printf '%s' "${err_lower}" | grep -Eq '(unauthorized|denied|forbidden|authentication required|\b401\b|\b403\b|\b429\b|\b500\b|\b502\b|\b503\b|\b504\b|too many requests|timeout|timed out|connection refused|no such host|x509|tls|certificate|unexpected eof)'; then
    echo "ERROR: pre-push inspection for tag '${tag}' failed with auth/network/registry error (non-not-found); aborting fail-closed before pushing either tag" >&2
    return 1
  fi

  # Accept ONLY unambiguous not-found responses.
  if printf '%s' "${err_lower}" | grep -Eq '(manifest[ _]unknown|name[ _]unknown|not found|404 not found)'; then
    echo "PRE-PUSH: <REGISTRY_HOST>/${REPO_LOWER}:${tag} is genuinely absent; will PUSH" >&2
    printf 'PUSH\n'
    return 0
  fi

  echo "ERROR: pre-push inspection for tag '${tag}' failed with ambiguous unrecognized error; aborting fail-closed before pushing either tag" >&2
  return 1
}

# Check BOTH destination tags before allowing any push.
VERSION_ACTION="$(check_tag "${VERSION_TAG}")"
SHA_ACTION="$(check_tag "${SHA_TAG}")"

printf 'version_action=%s\n' "${VERSION_ACTION}"
printf 'sha_action=%s\n' "${SHA_ACTION}"
