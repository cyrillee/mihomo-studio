#!/usr/bin/env bash
# Strict input validator for .github/workflows/nas-mirror.yml.
# Never echoes secret values (such as REGISTRY_HOST) in error messages.

set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <--run-id|--commit|--registry-host> <value>" >&2
  exit 1
fi

mode="$1"
val="$2"

# Reject embedded CR/LF explicitly before regex matching.
case "$val" in
  *$'\n'*|*$'\r'*)
    echo "error: ${mode} value must not contain newlines" >&2
    exit 1
    ;;
esac

case "$mode" in
  --run-id)
    if [[ ! "$val" =~ ^[1-9][0-9]{0,18}$ ]]; then
      echo "error: source_run_id must be a positive decimal integer (1-19 digits, no leading zero)" >&2
      exit 1
    fi
    printf '%s\n' "$val"
    ;;

  --commit)
    if [[ ! "$val" =~ ^[0-9a-f]{40}$ ]]; then
      echo "error: expected_commit must be a 40-character lowercase hexadecimal Git SHA" >&2
      exit 1
    fi
    printf '%s\n' "$val"
    ;;

  --registry-host)
    if [ -z "$val" ] || [ "${#val}" -gt 259 ]; then
      echo "error: REGISTRY_HOST must be non-empty host or host:port (max 259 chars)" >&2
      exit 1
    fi
    case "$val" in
      *"://"*|*"/"*|*" "*|*$'\t'*)
        echo "error: REGISTRY_HOST must be host or host:port without scheme, path, or whitespace" >&2
        exit 1
        ;;
    esac
    host="$val"
    port=""
    if [[ "$val" == *:* ]]; then
      # Reject multiple colons (e.g. bare IPv6 without brackets or malformed authority)
      host="${val%%:*}"
      port="${val#*:}"
      if [[ "$port" == *:* ]]; then
        echo "error: REGISTRY_HOST contains invalid port syntax" >&2
        exit 1
      fi
      if [[ ! "$port" =~ ^[1-9][0-9]{0,4}$ ]] || [ "$port" -gt 65535 ]; then
        echo "error: REGISTRY_HOST port must be an integer between 1 and 65535" >&2
        exit 1
      fi
    fi
    # Host must be dot-separated DNS/IPv4 labels (1..63 chars each, no leading/trailing dash or empty label)
    if [ -z "$host" ] || [ "${#host}" -gt 253 ]; then
      echo "error: REGISTRY_HOST hostname is empty or exceeds 253 characters" >&2
      exit 1
    fi
    if [[ ! "$host" =~ ^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$ ]]; then
      echo "error: REGISTRY_HOST must be a valid hostname or IPv4 address (optionally with :port)" >&2
      exit 1
    fi
    # Do not echo REGISTRY_HOST to stdout so secret values cannot leak into logs.
    ;;

  *)
    echo "error: unknown validation mode '${mode}'" >&2
    exit 1
    ;;
esac
