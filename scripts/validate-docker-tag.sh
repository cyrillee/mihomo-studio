#!/usr/bin/env bash
# Strict OCI/Docker tag validator.
# Allows only [A-Za-z0-9_][A-Za-z0-9._-]{0,127} (max 128 bytes, no leading '.' or '-',
# no whitespace, newlines, slashes, colons, or shell metacharacters).

set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <docker-tag>" >&2
  exit 1
fi

tag="$1"

if [ -z "$tag" ]; then
  echo "error: docker tag must not be empty" >&2
  exit 1
fi

# Reject embedded newlines explicitly because bash regex anchoring can behave subtly with newlines.
case "$tag" in
  *$'\n'*|*$'\r'*)
    echo "error: docker tag must not contain newlines" >&2
    exit 1
    ;;
esac

if [ "${#tag}" -gt 128 ]; then
  echo "error: docker tag exceeds 128 characters (got ${#tag})" >&2
  exit 1
fi

if [[ ! "$tag" =~ ^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$ ]]; then
  echo "error: docker tag must match ^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$ (no leading '.' or '-')" >&2
  exit 1
fi

printf '%s\n' "$tag"
