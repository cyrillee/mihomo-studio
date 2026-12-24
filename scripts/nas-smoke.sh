#!/usr/bin/env bash
set -euo pipefail

# Real-container smoke test for Mihomo Studio NAS single-container image
# (Phase 1: auth + real mihomo v1.19.35 validation; Phase 2: direct publish + isolated subscription port + persistence).
# Usage: bash scripts/nas-smoke.sh <docker-image-ref>

IMAGE="${1:-mihomo-studio-nas:smoke}"
CONTAINER="mihomo-studio-nas-smoke-$$"
HOST_PORT="${SMOKE_PORT:-18089}"
SUB_HOST_PORT="${SMOKE_SUB_PORT:-18090}"
TEST_PW="Smoke-Test-Pass-$(date +%s)-$$"
SUB_BASE_URL="https://sub.example.test:8443"
COOKIE_JAR="$(mktemp)"
DATA_DIR="$(mktemp -d)"
# Allow distroless nonroot (uid 65532) to write inside temporary test mount.
chmod 0777 "$DATA_DIR"
LOG_CAPTURE="$(mktemp)"

cleanup() {
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  rm -rf "$DATA_DIR"
  rm -f "$COOKIE_JAR" "$LOG_CAPTURE"
}
trap cleanup EXIT

start_container() {
  docker run -d \
    --name "$CONTAINER" \
    --platform linux/amd64 \
    --read-only \
    --security-opt no-new-privileges:true \
    --cap-drop ALL \
    --tmpfs /tmp:rw,noexec,nosuid,size=64m \
    -v "${DATA_DIR}:/data" \
    -p "127.0.0.1:${HOST_PORT}:8080" \
    -p "127.0.0.1:${SUB_HOST_PORT}:8081" \
    -e "NAS_AUTH_PASSWORD=${TEST_PW}" \
    -e "NAS_SUB_BASE_URL=${SUB_BASE_URL}" \
    "$IMAGE" >/dev/null

  for i in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:${HOST_PORT}/healthz" >/dev/null 2>&1; then
      return 0
    fi
    if [ "$i" -eq 30 ]; then
      echo "ERROR: container did not become healthy" >&2
      docker logs "$CONTAINER" >&2 || true
      exit 1
    fi
    sleep 1
  done
}

BASE="http://127.0.0.1:${HOST_PORT}"
SUB_BASE="http://127.0.0.1:${SUB_HOST_PORT}"

echo "==> [1/12] Verifying container refuses to start without NAS_AUTH_PASSWORD"
if docker run --rm --platform linux/amd64 "$IMAGE" >/dev/null 2>&1; then
  echo "ERROR: container started without NAS_AUTH_PASSWORD!" >&2
  exit 1
fi
echo "    OK: refused empty password"

echo "==> [2/12] Starting hardened dual-port container (read-only, cap-drop ALL, /data mount)"
start_container
docker exec "$CONTAINER" /usr/local/bin/nas-server -healthcheck
echo "    OK: /healthz and -healthcheck passed"

echo "==> [3/12] Verifying unauthenticated admin page & API protection"
page_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/")"
api_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/mihomo/version")"
sub_api_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/local-sub")"
sub_content_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/local-sub/content")"
sub_hist_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/local-sub/history")"
sub_hist_item_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/local-sub/history/1")"
if [ "$page_code" != "302" ] || [ "$api_code" != "401" ] || [ "$sub_api_code" != "401" ] || [ "$sub_content_code" != "401" ] || [ "$sub_hist_code" != "401" ] || [ "$sub_hist_item_code" != "401" ]; then
  echo "ERROR: expected unauth page=302 apis=401, got ${page_code}/${api_code}/${sub_api_code}/${sub_content_code}/${sub_hist_code}/${sub_hist_item_code}" >&2
  exit 1
fi
echo "    OK: unauthenticated admin routes blocked"

echo "==> [4/12] Verifying wrong password rejected & valid login succeeds"
bad_code="$(curl -s -o /dev/null -w '%{http_code}' -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d '{"password":"definitely-wrong"}' \
  "${BASE}/api/v1/local-auth/login")"
if [ "$bad_code" != "401" ]; then
  echo "ERROR: expected bad login 401, got ${bad_code}" >&2
  exit 1
fi

login_code="$(curl -s -c "$COOKIE_JAR" -o /dev/null -w '%{http_code}' -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "{\"password\":\"${TEST_PW}\"}" \
  "${BASE}/api/v1/local-auth/login")"
if [ "$login_code" != "200" ]; then
  echo "ERROR: expected valid login 200, got ${login_code}" >&2
  exit 1
fi

spa_html="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/")"
echo "$spa_html" | grep -qi "<!doctype html"
geosite_json="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/api/v1/geosite")"
echo "$geosite_json" | grep -q "category-ads-all"
echo "    OK: authenticated SPA and DB-free geosite catalog working"

echo "==> [5/12] Verifying real Mihomo version endpoint (pinned v1.19.35)"
version_json="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/api/v1/mihomo/version")"
echo "    Version response: ${version_json}"
echo "$version_json" | grep -q "v1.19.35"

VALID_YAML_V1="$(cat <<'YAML'
mixed-port: 7890
mode: rule
allow-lan: false
log-level: info
ipv6: false
tun:
  enable: true
  stack: mixed
  dns-hijack:
    - any:53
  auto-route: true
  auto-detect-interface: true
dns:
  enable: true
  ipv6: false
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  default-nameserver:
    - 223.5.5.5
  nameserver:
    - https://dns.alidns.com/dns-query
  fallback:
    - https://1.1.1.1/dns-query
  fallback-filter:
    geoip: true
    geoip-code: CN
proxies:
  - name: Relay-Entry
    type: ss
    server: entry.example.test
    port: 8388
    cipher: aes-128-gcm
    password: DUMMY_ENTRY_PASSWORD_SECRET
    udp: true
  - name: "🇭🇰 Exit-Node"
    type: trojan
    server: exit.example.test
    port: 443
    password: DUMMY_EXIT_PASSWORD_SECRET
    sni: exit.example.test
    dialer-proxy: Relay-Entry
proxy-providers:
  provider_alpha:
    type: http
    url: https://alpha.example.test/sub?token=DUMMY_ALPHA_TOKEN_999
    path: ./providers/alpha.yaml
    interval: 3600
    health-check:
      enable: true
      url: https://www.gstatic.com/generate_204
      interval: 300
    override:
      additional-prefix: "[A] "
      dialer-proxy: Relay-Entry
  provider_beta:
    type: http
    url: https://beta.example.test/sub?token=DUMMY_BETA_TOKEN_999
    path: ./providers/beta.yaml
    interval: 3600
    health-check:
      enable: true
      url: https://www.gstatic.com/generate_204
      interval: 300
  provider_gamma:
    type: http
    url: https://gamma.example.test/sub?token=DUMMY_GAMMA_TOKEN_999
    path: ./providers/gamma.yaml
    interval: 3600
    health-check:
      enable: true
      url: https://www.gstatic.com/generate_204
      interval: 300
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - Auto-HK
      - "🇭🇰 Exit-Node"
      - DIRECT
    use:
      - provider_alpha
      - provider_beta
      - provider_gamma
  - name: Auto-HK
    type: url-test
    url: https://www.gstatic.com/generate_204
    interval: 300
    use:
      - provider_alpha
      - provider_beta
    filter: "(?i)HK|SG|JP"
rules:
  - GEOSITE,cn,DIRECT
  - GEOIP,CN,DIRECT,no-resolve
  - IP-ASN,13335,DIRECT,no-resolve
  - MATCH,PROXY
YAML
)"

VALID_PAYLOAD="$(python3 -c 'import json,sys; print(json.dumps({"config": sys.stdin.read(), "name": "Smoke Profile V1"}))' <<< "$VALID_YAML_V1")"

echo "==> [6/12] Verifying valid multi-provider YAML (MMDB + ASN + geodata-mode) passes real mihomo -t"
valid_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$VALID_PAYLOAD" \
  "${BASE}/api/v1/mihomo/validate")"
python3 - "$valid_resp" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
assert data.get("valid") is True and data.get("exitCode") == 0, f"Unexpected validate result: {data}"
print(f"    OK: valid YAML (country.mmdb + geosite.dat + ASN.mmdb) passed real mihomo -t in {data.get('durationMs')}ms")
PY

GEODATA_MODE_YAML="$(printf 'geodata-mode: true\n%s\n' "$VALID_YAML_V1")"
GEODATA_PAYLOAD="$(python3 -c 'import json,sys; print(json.dumps({"config": sys.stdin.read()}))' <<< "$GEODATA_MODE_YAML")"
geodata_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$GEODATA_PAYLOAD" \
  "${BASE}/api/v1/mihomo/validate")"
python3 - "$geodata_resp" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
assert data.get("valid") is True and data.get("exitCode") == 0, f"Unexpected geodata-mode validate result: {data}"
print(f"    OK: geodata-mode YAML (geoip.dat + geosite.dat + ASN.mmdb) passed real mihomo -t in {data.get('durationMs')}ms")
PY

echo "==> [7/12] Verifying explicit Publish validates with real mihomo -t, admin load-content works, & subscription port serves exact YAML"
pub_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$VALID_PAYLOAD" \
  "${BASE}/api/v1/local-sub/publish")"

TOK1="$(python3 - "$pub_resp" "$SUB_BASE_URL" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
base_url = sys.argv[2]
assert data.get("published") is True, f"Expected published=True: {data}"
sub = data["subscription"]
assert sub["active"] is True and sub["baseUrlConfigured"] is True
assert sub["url"].startswith(base_url + "/sub/"), f"Unexpected URL: {sub['url']}"
tok = sub["path"].removeprefix("/sub/")
assert len(tok) >= 40, f"Token too short: {len(tok)}"
print(tok)
PY
)"

# Verify authenticated admin can load published YAML without knowing the token (second-browser workflow)
content_resp="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/api/v1/local-sub/content")"
python3 - "$VALID_YAML_V1" "$content_resp" <<'PY'
import json, sys
data = json.loads(sys.argv[2])
assert data.get("revision") == 1, f"Unexpected revision: {data}"
assert data.get("config", "").rstrip("\n") == sys.argv[1].rstrip("\n"), "Admin loaded YAML differs from published YAML!"
print("    OK: authenticated admin /api/v1/local-sub/content returned exact published YAML")
PY

# Download via isolated subscription port WITHOUT admin cookie; verify exact bytes match
dl_v1="$(curl -fsS "${SUB_BASE}/sub/${TOK1}")"
python3 - "$VALID_YAML_V1" "$dl_v1" <<'PY'
import sys
# curl preserves exact bytes; heredoc command substitution strips trailing newline, compare trimmed-end carefully
assert sys.argv[2].rstrip("\n") == sys.argv[1].rstrip("\n"), "Downloaded YAML differs from published YAML!"
print("    OK: subscription port served exact published YAML without admin login")
PY

echo "==> [8/12] Verifying invalid publish fails real mihomo -t (422), redacts secrets, and preserves previous published YAML"
INVALID_PAYLOAD="$(python3 - <<'PY'
import json
cfg = """mode: not-a-valid-mode
proxy-providers:
  broken_provider:
    type: http
    url: "://invalid-url?token=MUST_NOT_LEAK_TOKEN_XYZ"
proxies:
  - name: bad-node
    type: unknown-protocol-xyz
    server: 1.2.3.4
    port: 443
    password: MUST_NOT_LEAK_PASS_XYZ
"""
print(json.dumps({"config": cfg}))
PY
)"

inv_body_file="$(mktemp)"
inv_code="$(curl -s -b "$COOKIE_JAR" -o "$inv_body_file" -w '%{http_code}' -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$INVALID_PAYLOAD" \
  "${BASE}/api/v1/local-sub/publish")"
inv_body="$(cat "$inv_body_file")"
rm -f "$inv_body_file"

if [ "$inv_code" != "422" ]; then
  echo "ERROR: expected invalid publish HTTP 422, got ${inv_code}: ${inv_body}" >&2
  exit 1
fi
python3 - "$inv_body" <<'PY'
import json, sys
raw = sys.argv[1]
data = json.loads(raw)
assert data.get("published") is False and data.get("preservedPrevious") is True, f"Unexpected 422 payload: {data}"
assert len(data.get("validation", {}).get("diagnostics") or []) >= 1, f"Missing diagnostics: {data}"
for secret in ("MUST_NOT_LEAK_TOKEN_XYZ", "MUST_NOT_LEAK_PASS_XYZ"):
    assert secret not in raw, f"Secret leaked in error response: {secret}"
print("    OK: invalid publish rejected with 422, diagnostics present, secrets redacted")
PY

dl_after_fail="$(curl -fsS "${SUB_BASE}/sub/${TOK1}")"
python3 - "$VALID_YAML_V1" "$dl_after_fail" <<'PY'
import sys
assert sys.argv[2].rstrip("\n") == sys.argv[1].rstrip("\n"), "Previous published YAML was altered after invalid publish!"
print("    OK: previous published YAML preserved untouched")
PY

echo "==> [9/12] Verifying re-publish stability, history retention, & persistence across container restart"
VALID_YAML_V2="${VALID_YAML_V1}
# updated-revision-marker"
VALID_PAYLOAD_V2="$(python3 -c 'import json,sys; print(json.dumps({"config": sys.stdin.read(), "name": "Smoke Profile V2"}))' <<< "$VALID_YAML_V2")"
pub_v2_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$VALID_PAYLOAD_V2" \
  "${BASE}/api/v1/local-sub/publish")"
python3 - "$pub_v2_resp" "$TOK1" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
assert data["subscription"]["path"] == "/sub/" + sys.argv[2], "Token changed on re-publish!"
assert data["subscription"]["revision"] == 2
assert data["subscription"].get("name") == "Smoke Profile V2"
PY

# Verify history lists newest-first (rev 2 active, rev 1 historical) without tokens/YAML/paths
hist_resp="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/api/v1/local-sub/history")"
python3 - "$hist_resp" "$TOK1" <<'PY'
import json, sys
raw = sys.argv[1]
tok = sys.argv[2]
assert tok not in raw and "DUMMY_ALPHA_TOKEN_999" not in raw and "gen-" not in raw
data = json.loads(raw)
items = data.get("items") or []
assert len(items) == 2 and data.get("activeRevision") == 2 and data.get("maxEntries") == 10
assert items[0]["revision"] == 2 and items[0]["current"] is True and items[0].get("name") == "Smoke Profile V2"
assert items[1]["revision"] == 1 and items[1]["current"] is False and items[1].get("name") == "Smoke Profile V1"
print("    OK: history metadata lists rev 2 (active) and rev 1 without leaking tokens/YAML")
PY

# Capture logs before restart, recreate container on same /data mount
docker logs "$CONTAINER" >> "$LOG_CAPTURE" 2>&1
docker rm -f "$CONTAINER" >/dev/null
start_container

dl_after_restart="$(curl -fsS "${SUB_BASE}/sub/${TOK1}")"
echo "$dl_after_restart" | grep -q "updated-revision-marker"
echo "    OK: stable subscription URL & updated YAML survived container restart"

echo "==> [10/12] Verifying subscription port rejects missing/wrong tokens AND all admin UI/API/history paths"
for p in "/sub" "/sub/" "/sub/wrong-token" "/" "/login" "/client-config-editor" "/healthz" "/api/v1/local-sub" "/api/v1/local-sub/content" "/api/v1/local-sub/history" "/api/v1/local-sub/history/1" "/api/v1/mihomo/validate" "/api/v1/mihomo/version"; do
  code="$(curl -s -o /dev/null -w '%{http_code}' "${SUB_BASE}${p}")"
  if [ "$code" != "404" ]; then
    echo "ERROR: subscription port ${p} returned ${code}, want 404" >&2
    exit 1
  fi
done
echo "    OK: subscription port strictly isolated (all admin/history/invalid paths 404)"

echo "==> [11/12] Verifying history read after restart preserves active version/token, plus rotation & revocation"
# Re-authenticate after container restart (session secret was ephemeral)
curl -fsS -c "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "{\"password\":\"${TEST_PW}\"}" \
  "${BASE}/api/v1/local-auth/login" >/dev/null

# Read historical revision 1 via admin API and confirm active rev 2 & TOK1 remain untouched
hist1_resp="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/api/v1/local-sub/history/1")"
python3 - "$VALID_YAML_V1" "$hist1_resp" "$TOK1" <<'PY'
import json, sys
raw = sys.argv[2]
assert sys.argv[3] not in raw, "Token leaked in history/1 response!"
data = json.loads(raw)
assert data.get("revision") == 1 and data.get("current") is False and data.get("name") == "Smoke Profile V1"
assert data.get("config", "").rstrip("\n") == sys.argv[1].rstrip("\n")
print("    OK: admin history/1 returned exact rev 1 YAML & metadata after restart")
PY
curl -fsS "${SUB_BASE}/sub/${TOK1}" | grep -q "updated-revision-marker"

rot_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Origin: ${BASE}" \
  "${BASE}/api/v1/local-sub/rotate")"
TOK2="$(python3 - "$rot_resp" "$TOK1" <<'PY'
import json, sys
st = json.loads(sys.argv[1])
tok2 = st["path"].removeprefix("/sub/")
assert tok2 and tok2 != sys.argv[2], "Rotate did not change token"
print(tok2)
PY
)"

test "$(curl -s -o /dev/null -w '%{http_code}' "${SUB_BASE}/sub/${TOK1}")" = "404"
curl -fsS "${SUB_BASE}/sub/${TOK2}" | grep -q "updated-revision-marker"

curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Origin: ${BASE}" \
  "${BASE}/api/v1/local-sub/revoke" >/dev/null
test "$(curl -s -o /dev/null -w '%{http_code}' "${SUB_BASE}/sub/${TOK2}")" = "404"
echo "    OK: rotation invalidated old token & revocation disabled active token"

echo "==> [12/12] Verifying container logs contain no passwords, tokens, config names, or YAML secrets"
docker logs "$CONTAINER" >> "$LOG_CAPTURE" 2>&1
for secret in "$TEST_PW" "$TOK1" "$TOK2" "Smoke Profile V1" "Smoke Profile V2" "DUMMY_ALPHA_TOKEN_999" "DUMMY_ENTRY_PASSWORD_SECRET" "MUST_NOT_LEAK_TOKEN_XYZ" "MUST_NOT_LEAK_PASS_XYZ"; do
  if grep -Fq "$secret" "$LOG_CAPTURE"; then
    echo "ERROR: container logs leaked secret: ${secret}" >&2
    exit 1
  fi
done
echo "    OK: zero secrets, config names, or subscription tokens leaked in container logs"
echo "==> ALL NAS CONTAINER SMOKE CHECKS PASSED!"
