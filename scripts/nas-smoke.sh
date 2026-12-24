#!/usr/bin/env bash
set -euo pipefail

# Real-container smoke test for Mihomo Studio NAS single-container image.
# Usage: bash scripts/nas-smoke.sh <docker-image-ref>

IMAGE="${1:-mihomo-studio-nas:smoke}"
CONTAINER="mihomo-studio-nas-smoke-$$"
HOST_PORT="${SMOKE_PORT:-18089}"
TEST_PW="Smoke-Test-Pass-$(date +%s)-$$"
COOKIE_JAR="$(mktemp)"

cleanup() {
  docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
  rm -f "$COOKIE_JAR"
}
trap cleanup EXIT

echo "==> [1/8] Verifying container refuses to start without NAS_AUTH_PASSWORD"
if docker run --rm --platform linux/amd64 "$IMAGE" >/dev/null 2>&1; then
  echo "ERROR: container started without NAS_AUTH_PASSWORD!" >&2
  exit 1
fi
echo "    OK: refused empty password"

echo "==> [2/8] Starting hardened container (read-only, cap-drop ALL, no-new-privileges, tmpfs /tmp)"
docker run -d \
  --name "$CONTAINER" \
  --platform linux/amd64 \
  --read-only \
  --security-opt no-new-privileges:true \
  --cap-drop ALL \
  --tmpfs /tmp:rw,noexec,nosuid,size=64m \
  -p "127.0.0.1:${HOST_PORT}:8080" \
  -e "NAS_AUTH_PASSWORD=${TEST_PW}" \
  "$IMAGE" >/dev/null

BASE="http://127.0.0.1:${HOST_PORT}"

for i in $(seq 1 30); do
  if curl -fsS "${BASE}/healthz" >/dev/null 2>&1; then
    break
  fi
  if [ "$i" -eq 30 ]; then
    echo "ERROR: container did not become healthy" >&2
    docker logs "$CONTAINER" >&2 || true
    exit 1
  fi
  sleep 1
done

docker exec "$CONTAINER" /usr/local/bin/nas-server -healthcheck
echo "    OK: /healthz and -healthcheck passed"

echo "==> [3/8] Verifying unauthenticated page & API protection"
page_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/")"
api_code="$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/api/v1/mihomo/version")"
if [ "$page_code" != "302" ] || [ "$api_code" != "401" ]; then
  echo "ERROR: expected unauth page=302 api=401, got page=${page_code} api=${api_code}" >&2
  exit 1
fi
echo "    OK: page=302 (/login), api=401"

echo "==> [4/8] Verifying wrong password rejected & valid login succeeds"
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

echo "==> [5/8] Verifying real Mihomo version endpoint (pinned v1.19.35)"
version_json="$(curl -fsS -b "$COOKIE_JAR" "${BASE}/api/v1/mihomo/version")"
echo "    Version response: ${version_json}"
echo "$version_json" | grep -q "v1.19.35"

echo "==> [6/8] Verifying valid multi-provider YAML (3 HTTP providers + use/filter + dialer-proxy + DNS/TUN + GEOSITE/GEOIP) passes real mihomo -t"
VALID_PAYLOAD="$(python3 - <<'PY'
import json
cfg = """mixed-port: 7890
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
  - name: Exit-Node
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
      - Exit-Node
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
  - MATCH,PROXY
"""
print(json.dumps({"config": cfg}))
PY
)"

valid_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$VALID_PAYLOAD" \
  "${BASE}/api/v1/mihomo/validate")"

python3 - "$valid_resp" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
assert data.get("valid") is True, f"Expected valid=True, got: {data}"
assert data.get("exitCode") == 0, f"Expected exitCode=0, got: {data}"
print(f"    OK: valid YAML passed real mihomo -t in {data.get('durationMs')}ms")
PY

echo "==> [7/8] Verifying invalid YAML fails real mihomo -t with clear diagnostics and secret redaction"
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

invalid_resp="$(curl -fsS -b "$COOKIE_JAR" -X POST \
  -H "Content-Type: application/json" \
  -H "Origin: ${BASE}" \
  -d "$INVALID_PAYLOAD" \
  "${BASE}/api/v1/mihomo/validate")"

python3 - "$invalid_resp" <<'PY'
import json, sys
raw = sys.argv[1]
data = json.loads(raw)
assert data.get("valid") is False, f"Expected valid=False, got: {data}"
assert data.get("exitCode", 0) != 0, f"Expected non-zero exitCode, got: {data}"
assert len(data.get("diagnostics") or []) >= 1, f"Expected diagnostics, got: {data}"
for secret in ("MUST_NOT_LEAK_TOKEN_XYZ", "MUST_NOT_LEAK_PASS_XYZ"):
    assert secret not in raw, f"Secret leaked in validation response: {secret}"
print(f"    OK: invalid YAML rejected with {len(data['diagnostics'])} diagnostic(s): {data['diagnostics'][0]['message']}")
PY

echo "==> [8/8] Verifying container logs contain no passwords or YAML secrets"
logs="$(docker logs "$CONTAINER" 2>&1)"
for secret in "$TEST_PW" "DUMMY_ALPHA_TOKEN_999" "DUMMY_ENTRY_PASSWORD_SECRET" "MUST_NOT_LEAK_TOKEN_XYZ" "MUST_NOT_LEAK_PASS_XYZ"; do
  if echo "$logs" | grep -Fq "$secret"; then
    echo "ERROR: container logs leaked secret: ${secret}" >&2
    exit 1
  fi
done
echo "    OK: zero secrets leaked in container logs"
echo "==> ALL NAS CONTAINER SMOKE CHECKS PASSED!"
