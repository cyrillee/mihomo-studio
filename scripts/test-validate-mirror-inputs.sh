#!/usr/bin/env bash
# Unit tests for scripts/validate-mirror-inputs.sh

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
VALIDATOR="${SCRIPT_DIR}/validate-mirror-inputs.sh"

pass() { printf '[PASS] %s\n' "$1"; }
fail() { printf '[FAIL] %s\n' "$1" >&2; exit 1; }

assert_valid_echo() {
  local mode="$1"
  local input="$2"
  local out
  if ! out="$(bash "$VALIDATOR" "$mode" "$input" 2>&1)"; then
    fail "expected valid ${mode} '${input}', got: ${out}"
  fi
  if [ "$out" != "$input" ]; then
    fail "expected exact output '${input}', got '${out}'"
  fi
  pass "accepts valid ${mode}"
}

assert_valid_silent() {
  local mode="$1"
  local input="$2"
  local out
  if ! out="$(bash "$VALIDATOR" "$mode" "$input" 2>&1)"; then
    fail "expected valid ${mode}, got: ${out}"
  fi
  if [ -n "$out" ]; then
    fail "expected silent stdout for ${mode}, got unexpected output"
  fi
  pass "accepts valid ${mode} silently"
}

assert_invalid() {
  local mode="$1"
  local label="$2"
  local input="$3"
  local err
  if err="$(bash "$VALIDATOR" "$mode" "$input" 2>&1)"; then
    fail "expected invalid ${mode} (${label}) to be rejected"
  fi
  if [ "$mode" = "--registry-host" ] && [ -n "$input" ] && printf '%s' "$err" | grep -Fq -- "$input"; then
    fail "registry-host validator echoed secret value in error message (${label})"
  fi
  pass "rejects invalid ${mode} (${label})"
}

# --run-id
assert_valid_echo --run-id "51509129119"
assert_valid_echo --run-id "1"
assert_valid_echo --run-id "9999999999999999999"
assert_invalid --run-id "empty" ""
assert_invalid --run-id "leading zero" "012345"
assert_invalid --run-id "negative" "-51509129119"
assert_invalid --run-id "non-numeric" "51509abc"
assert_invalid --run-id "shell injection" '51509;id'
assert_invalid --run-id "20 digits" "12345678901234567890"
assert_invalid --run-id "newline" $'51509\n123'

# --commit
assert_valid_echo --commit "6614bcc90d5807b3763eb002a8dba43c2785d5ad"
assert_invalid --commit "empty" ""
assert_invalid --commit "short sha" "6614bcc90d58"
assert_invalid --commit "uppercase" "6614BCC90D5807B3763EB002A8DBA43C2785D5AD"
assert_invalid --commit "non-hex" "zzzzbcc90d5807b3763eb002a8dba43c2785d5ad"
assert_invalid --commit "shell injection" '6614bcc90d5807b3763eb002a8dba43c2785d5ad;id'

# --registry-host (dummy test values only; never echoed on error)
assert_valid_silent --registry-host "registry.example.test"
assert_valid_silent --registry-host "registry.example.test:5000"
assert_valid_silent --registry-host "192.0.2.10:8443"
assert_valid_silent --registry-host "localhost:5000"
assert_invalid --registry-host "empty" ""
assert_invalid --registry-host "https scheme" "https://registry.example.test"
assert_invalid --registry-host "trailing slash" "registry.example.test/"
assert_invalid --registry-host "path segment" "registry.example.test/namespace"
assert_invalid --registry-host "space" "registry.example.test 5000"
assert_invalid --registry-host "port zero" "registry.example.test:0"
assert_invalid --registry-host "port overflow" "registry.example.test:70000"
assert_invalid --registry-host "leading dash" "-bad.example.test"
assert_invalid --registry-host "empty label" "bad..example.test"
assert_invalid --registry-host "shell injection" 'secret-host.example.test;id'
assert_invalid --registry-host "newline" $'secret-host.example.test\nother'

echo "All mirror input validator tests passed."
