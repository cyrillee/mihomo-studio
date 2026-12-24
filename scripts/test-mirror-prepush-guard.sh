#!/usr/bin/env bash
# Unit tests for scripts/mirror-prepush-guard.sh (offline with stub INSPECT_CMD)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
GUARD="${SCRIPT_DIR}/mirror-prepush-guard.sh"

TMP_DIR="$(mktemp -d)"
cleanup() { rm -rf "${TMP_DIR}"; }
trap cleanup EXIT

pass() { printf '[PASS] %s\n' "$1"; }
fail() { printf '[FAIL] %s\n' "$1" >&2; exit 1; }

IMG_ID="sha256:1111111111111111111111111111111111111111111111111111111111111111"
OTHER_ID="sha256:2222222222222222222222222222222222222222222222222222222222222222"
CHILD_DIGEST="sha256:3333333333333333333333333333333333333333333333333333333333333333"
SECRET_HOST="private-secret-reg.example.test:5000"

STUB="${TMP_DIR}/stub-inspect.sh"
cat > "${STUB}" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
ref="$1"
case "${SCENARIO}" in
  both_absent)
    echo "ERROR: ${ref}: not found" >&2
    exit 1
    ;;
  name_and_manifest_unknown)
    if [[ "$ref" == *":nas-v1.19.35" ]]; then
      echo "ERROR: NAME_UNKNOWN: repository name not known to registry" >&2
    else
      echo "ERROR: MANIFEST_UNKNOWN: manifest unknown" >&2
    fi
    exit 1
    ;;
  version_matches_sha_absent)
    if [[ "$ref" == *":nas-v1.19.35" ]]; then
      printf '{"schemaVersion":2,"config":{"digest":"%s"}}\n' "${IMG_ID}"
      exit 0
    fi
    echo "ERROR: ${ref}: not found" >&2
    exit 1
    ;;
  both_match)
    printf '{"schemaVersion":2,"config":{"digest":"%s"}}\n' "${IMG_ID}"
    exit 0
    ;;
  index_matches)
    if [[ "$ref" == *"@${CHILD_DIGEST}" ]]; then
      printf '{"schemaVersion":2,"config":{"digest":"%s"}}\n' "${IMG_ID}"
      exit 0
    fi
    printf '{"schemaVersion":2,"manifests":[{"digest":"%s","platform":{"os":"linux","architecture":"amd64"}}]}\n' "${CHILD_DIGEST}"
    exit 0
    ;;
  version_absent_sha_conflict)
    if [[ "$ref" == *":nas-v1.19.35" ]]; then
      echo "ERROR: ${ref}: not found" >&2
      exit 1
    fi
    printf '{"schemaVersion":2,"config":{"digest":"%s"}}\n' "${OTHER_ID}"
    exit 0
    ;;
  version_conflict_sha_absent)
    if [[ "$ref" == *":nas-v1.19.35" ]]; then
      printf '{"schemaVersion":2,"config":{"digest":"%s"}}\n' "${OTHER_ID}"
      exit 0
    fi
    echo "ERROR: ${ref}: not found" >&2
    exit 1
    ;;
  auth_error_401)
    echo "ERROR: unexpected status from HEAD request to https://${ref}: 401 Unauthorized" >&2
    exit 1
    ;;
  ambiguous_not_found_with_403)
    echo "ERROR: 403 Forbidden (manifest not found)" >&2
    exit 1
    ;;
  network_timeout)
    echo "ERROR: dial tcp: i/o timeout" >&2
    exit 1
    ;;
  unrecognized_error)
    echo "ERROR: something unexpected happened on ${ref}" >&2
    exit 1
    ;;
  multiarch_index_conflict)
    printf '{"schemaVersion":2,"manifests":[{"digest":"%s","platform":{"os":"linux","architecture":"amd64"}},{"digest":"%s","platform":{"os":"linux","architecture":"arm64"}}]}\n' "${CHILD_DIGEST}" "${OTHER_ID}"
    exit 0
    ;;
  *)
    echo "unknown scenario" >&2
    exit 2
    ;;
esac
EOF
chmod +x "${STUB}"

run_case() {
  local scenario="$1"
  SCENARIO="${scenario}" \
    IMG_ID="${IMG_ID}" \
    OTHER_ID="${OTHER_ID}" \
    CHILD_DIGEST="${CHILD_DIGEST}" \
    REGISTRY_HOST="${SECRET_HOST}" \
    REPO_LOWER="cyrillee/mihomo-studio" \
    VERSION_TAG="nas-v1.19.35" \
    SHA_TAG="sha-6614bcc90d58" \
    EXPECTED_IMAGE_ID="${IMG_ID}" \
    INSPECT_CMD="${STUB}" \
    bash "${GUARD}"
}

assert_no_secret_leak() {
  local text="$1"
  local label="$2"
  if printf '%s' "$text" | grep -Fq -- "${SECRET_HOST}"; then
    fail "SECRET REGISTRY_HOST leaked in output for ${label}"
  fi
}

assert_pass_actions() {
  local scenario="$1"
  local want_v="$2"
  local want_s="$3"
  local out_file="${TMP_DIR}/case.out"
  local err_file="${TMP_DIR}/case.err"
  if ! run_case "${scenario}" >"${out_file}" 2>"${err_file}"; then
    fail "expected scenario '${scenario}' to succeed, stderr: $(cat "${err_file}")"
  fi
  assert_no_secret_leak "$(cat "${out_file}")$(cat "${err_file}")" "${scenario}"
  local expected
  expected="$(printf 'version_action=%s\nsha_action=%s' "${want_v}" "${want_s}")"
  local actual
  actual="$(cat "${out_file}")"
  if [ "${actual}" != "${expected}" ]; then
    fail "scenario '${scenario}': expected '${expected}', got '${actual}'"
  fi
  pass "${scenario} -> version=${want_v}, sha=${want_s}"
}

assert_abort() {
  local scenario="$1"
  local out_file="${TMP_DIR}/case.out"
  local err_file="${TMP_DIR}/case.err"
  if run_case "${scenario}" >"${out_file}" 2>"${err_file}"; then
    fail "expected scenario '${scenario}' to abort fail-closed, but succeeded with: $(cat "${out_file}")"
  fi
  assert_no_secret_leak "$(cat "${out_file}")$(cat "${err_file}")" "${scenario}"
  pass "${scenario} -> aborted fail-closed (no host leak)"
}

assert_pass_actions "both_absent" "PUSH" "PUSH"
assert_pass_actions "name_and_manifest_unknown" "PUSH" "PUSH"
assert_pass_actions "version_matches_sha_absent" "SKIP" "PUSH"
assert_pass_actions "both_match" "SKIP" "SKIP"
assert_pass_actions "index_matches" "SKIP" "SKIP"

assert_abort "version_absent_sha_conflict"
assert_abort "version_conflict_sha_absent"
assert_abort "auth_error_401"
assert_abort "ambiguous_not_found_with_403"
assert_abort "network_timeout"
assert_abort "unrecognized_error"
assert_abort "multiarch_index_conflict"

echo "All mirror pre-push guard tests passed."
