#!/usr/bin/env bash
# Unit tests for scripts/validate-docker-tag.sh

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
VALIDATOR="${SCRIPT_DIR}/validate-docker-tag.sh"

pass() { printf '[PASS] %s\n' "$1"; }
fail() { printf '[FAIL] %s\n' "$1" >&2; exit 1; }

assert_valid() {
  local input="$1"
  local out
  if ! out="$(bash "$VALIDATOR" "$input" 2>&1)"; then
    fail "expected valid tag '${input}', got error: ${out}"
  fi
  if [ "$out" != "$input" ]; then
    fail "expected output '${input}', got '${out}'"
  fi
  pass "accepts valid tag (${#input} chars)"
}

assert_invalid() {
  local label="$1"
  local input="$2"
  if bash "$VALIDATOR" "$input" >/dev/null 2>&1; then
    fail "expected invalid tag (${label}) to be rejected"
  fi
  pass "rejects invalid tag (${label})"
}

assert_valid "nas-v1.19.35"
assert_valid "v1.0.0_rc-1.2"
assert_valid "_leading_underscore"
assert_valid "A"
assert_valid "$(printf 'a%.0s' {1..128})"

assert_invalid "empty" ""
assert_invalid "leading dot" ".nas-v1.19.35"
assert_invalid "leading dash" "-nas-v1.19.35"
assert_invalid "129 chars" "$(printf 'a%.0s' {1..129})"
assert_invalid "shell semicolon injection" 'nas-v1;id'
assert_invalid "command substitution" 'nas-$(whoami)'
assert_invalid "backtick injection" 'nas-`id`'
assert_invalid "double quote" 'nas-"test"'
assert_invalid "space" "nas v1.19.35"
assert_invalid "slash" "nas/v1.19.35"
assert_invalid "colon" "nas:v1.19.35"
assert_invalid "newline injection" $'nas-v1\nsha=evil'

echo "All docker tag validator tests passed."
