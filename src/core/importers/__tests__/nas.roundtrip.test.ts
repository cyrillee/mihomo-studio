import { describe, it, expect } from 'vitest';
import yaml from 'js-yaml';
import { MihomoYAMLImporter } from '../mihomo';
import { MihomoExporter } from '../../exporters/mihomo';

const importer = new MihomoYAMLImporter();
const exporter = new MihomoExporter();

const MULTI_PROVIDER_YAML = `
mixed-port: 7890
mode: rule
allow-lan: true
log-level: info
ipv6: false
unified-delay: true
tcp-concurrent: true
tun:
  enable: true
  stack: mixed
  dns-hijack:
    - any:53
  auto-route: true
  auto-detect-interface: true
  inet4-address:
    - 198.18.0.1/30
  disable-icmp-forwarding: true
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
    ipcidr:
      - 240.0.0.0/4
  proxy-server-nameserver-policy:
    '+.example.com': https://223.5.5.5/dns-query
proxies:
  - name: Relay-Entry
    type: ss
    server: entry.example.com
    port: 8388
    cipher: aes-128-gcm
    password: dummy-entry-password
    udp: true
  - name: Landing-Exit
    type: trojan
    server: exit.example.com
    port: 443
    password: dummy-exit-password
    sni: exit.example.com
    dialer-proxy: Relay-Entry
    smux:
      enabled: true
proxy-providers:
  provider_alpha:
    type: http
    url: https://sub-alpha.example.test/api/v1/client/subscribe?token=DUMMY_ALPHA_TOKEN
    path: ./providers/alpha.yaml
    interval: 3600
    health-check:
      enable: true
      url: https://www.gstatic.com/generate_204
      interval: 300
      expected-status: 204
    override:
      additional-prefix: "[A] "
      udp: true
      dialer-proxy: Relay-Entry
    filter: "(?i)HK|SG|JP"
    exclude-filter: "(?i)expire|traffic"
    override-expr: "name = name"
  provider_beta:
    type: http
    url: https://sub-beta.example.test/sub?token=DUMMY_BETA_TOKEN
    path: ./providers/beta.yaml
    interval: 7200
    health-check:
      enable: true
      url: https://www.gstatic.com/generate_204
      interval: 600
    override:
      additional-prefix: "[B] "
      skip-cert-verify: false
    dialer-proxy: Relay-Entry
  provider_gamma:
    type: http
    url: https://sub-gamma.example.test/clash?token=DUMMY_GAMMA_TOKEN
    path: ./providers/gamma.yaml
    interval: 1800
    health-check:
      enable: true
      url: https://www.gstatic.com/generate_204
      interval: 300
    filter: "(?i)US|UK|DE"
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - Auto-HK-JP
      - Auto-US-EU
      - Landing-Exit
      - DIRECT
    use:
      - provider_alpha
      - provider_beta
      - provider_gamma
  - name: Auto-HK-JP
    type: url-test
    url: https://www.gstatic.com/generate_204
    interval: 300
    tolerance: 50
    use:
      - provider_alpha
      - provider_beta
    filter: "(?i)HK|JP|SG"
    exclude-filter: "(?i)倍|到期"
    dialer-proxy: Relay-Entry
    interface-name: eth0
  - name: Auto-US-EU
    type: fallback
    url: https://www.gstatic.com/generate_204
    interval: 300
    use:
      - provider_gamma
    filter: "(?i)US|UK|DE"
    include-all: false
rule-providers:
  direct_domains:
    type: http
    behavior: domain
    format: mrs
    url: https://rules.example.test/direct.mrs
    path: ./rules/direct.mrs
    interval: 86400
    custom-rule-opt: keep-me
rules:
  - RULE-SET,direct_domains,DIRECT
  - GEOSITE,cn,DIRECT
  - GEOIP,CN,DIRECT,no-resolve
  - DOMAIN-SUFFIX,openai.com,Auto-US-EU
  - MATCH,PROXY
sub-rules:
  custom-sub:
    - DOMAIN,example.org,DIRECT
`;

describe('NAS multi-provider & advanced field roundtrip', () => {
  it('imports 3 HTTP proxy-providers, use/filter groups, DNS/TUN, edits them, and preserves unknown advanced fields such as dialer-proxy', async () => {
    const imported = await importer.import(MULTI_PROVIDER_YAML);
    expect(imported.success).toBe(true);
    expect(imported.errors).toBeUndefined();
    const ir = imported.ir!;

    // Verify 3 HTTP proxy-providers were imported intact
    expect(Object.keys(ir.proxyProviders)).toEqual([
      'provider_alpha',
      'provider_beta',
      'provider_gamma',
    ]);
    expect(ir.proxyProviders.provider_alpha.type).toBe('http');
    expect(ir.proxyProviders.provider_beta.type).toBe('http');
    expect(ir.proxyProviders.provider_gamma.type).toBe('http');

    // Simulate typical UI edits: change provider_gamma interval, update group filter & add rule
    ir.proxyProviders.provider_gamma = {
      ...ir.proxyProviders.provider_gamma,
      interval: 3600,
    };
    const hkGroup = ir.proxyGroups.find((g) => g.name === 'Auto-HK-JP')!;
    hkGroup.config.filter = '(?i)HK|JP|SG|TW';
    ir.rules.unshift({
      id: 'edited-rule-1',
      type: 'DOMAIN-SUFFIX',
      payload: 'synology.com',
      policy: 'DIRECT',
    });

    const exportedYaml = exporter.export(ir);
    const parsed = yaml.load(exportedYaml) as Record<string, any>;

    // 1. All 3 HTTP proxy-providers survive with edits & unmodelled fields intact
    expect(Object.keys(parsed['proxy-providers'])).toEqual([
      'provider_alpha',
      'provider_beta',
      'provider_gamma',
    ]);
    expect(parsed['proxy-providers'].provider_gamma.interval).toBe(3600);
    expect(parsed['proxy-providers'].provider_alpha.override['dialer-proxy']).toBe('Relay-Entry');
    expect(parsed['proxy-providers'].provider_alpha['health-check']['expected-status']).toBe(204);
    expect(parsed['proxy-providers'].provider_alpha['override-expr']).toBe('name = name');
    expect(parsed['proxy-providers'].provider_beta['dialer-proxy']).toBe('Relay-Entry');

    // 2. Strategy groups preserve use, updated filter, exclude-filter, and advanced fields
    const outHkGroup = parsed['proxy-groups'].find((g: any) => g.name === 'Auto-HK-JP');
    expect(outHkGroup.use).toEqual(['provider_alpha', 'provider_beta']);
    expect(outHkGroup.filter).toBe('(?i)HK|JP|SG|TW');
    expect(outHkGroup['exclude-filter']).toBe('(?i)倍|到期');
    expect(outHkGroup['dialer-proxy']).toBe('Relay-Entry');
    expect(outHkGroup['interface-name']).toBe('eth0');

    const outUsGroup = parsed['proxy-groups'].find((g: any) => g.name === 'Auto-US-EU');
    expect(outUsGroup.use).toEqual(['provider_gamma']);
    expect(outUsGroup['include-all']).toBe(false);

    // 3. Proxy node dialer-proxy & nested unknown options preserved
    const exitProxy = parsed.proxies.find((p: any) => p.name === 'Landing-Exit');
    expect(exitProxy['dialer-proxy']).toBe('Relay-Entry');
    expect(exitProxy.smux).toEqual({ enabled: true });

    // 4. TUN & DNS unknown advanced fields preserved
    expect(parsed.tun['inet4-address']).toEqual(['198.18.0.1/30']);
    expect(parsed.tun['disable-icmp-forwarding']).toBe(true);
    expect(parsed.dns['proxy-server-nameserver-policy']).toEqual({
      '+.example.com': 'https://223.5.5.5/dns-query',
    });

    // 5. Rule-provider custom fields, rules, and top-level extensions preserved
    expect(parsed['rule-providers'].direct_domains['custom-rule-opt']).toBe('keep-me');
    expect(parsed.rules[0]).toBe('DOMAIN-SUFFIX,synology.com,DIRECT');
    expect(parsed['sub-rules']).toEqual({
      'custom-sub': ['DOMAIN,example.org,DIRECT'],
    });

    // 6. Second roundtrip import->export stays stable
    const reimported = await importer.import(exportedYaml);
    expect(reimported.success).toBe(true);
    const reexportedYaml = exporter.export(reimported.ir!);
    expect(yaml.load(reexportedYaml)).toEqual(parsed);
  });
});
