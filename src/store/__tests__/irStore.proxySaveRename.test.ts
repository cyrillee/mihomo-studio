import { beforeEach, describe, expect, it } from 'vitest';
import yaml from 'js-yaml';
import { createDefaultIR } from '../../core/ir';
import type { MihomoIR, ProxyNode } from '../../core/ir';
import { MihomoYAMLImporter } from '../../core/importers/mihomo';
import { MihomoExporter } from '../../core/exporters/mihomo';
import { applyRegionFlag } from '../../utils/regionFlags';
import { useIRStore } from '../irStore';

function buildSyntheticIR(): MihomoIR {
  const ir = createDefaultIR();
  ir.proxies = [
    {
      id: 'p-relay',
      name: 'Relay-Entry',
      type: 'ss',
      server: 'relay.example.test',
      port: 8388,
      config: {
        cipher: 'aes-128-gcm',
        password: 'DUMMY_PASSWORD_RELAY',
        udp: true,
        'custom-extra-flag': 'keep-me',
      },
    },
    {
      id: 'p-exit',
      name: '🇭🇰HK-Exit',
      type: 'trojan',
      server: 'exit.example.test',
      port: 443,
      config: {
        password: 'DUMMY_PASSWORD_EXIT',
        sni: 'exit.example.test',
        'dialer-proxy': 'Relay-Entry',
      },
    },
    {
      id: 'p-similar',
      name: 'Relay-Entry-2',
      type: 'ss',
      server: 'relay2.example.test',
      port: 8388,
      config: {
        cipher: 'aes-128-gcm',
        password: 'DUMMY_PASSWORD_RELAY2',
      },
    },
  ];
  ir.proxyGroups = [
    {
      id: 'g-main',
      name: 'PROXY',
      type: 'select',
      config: {
        proxies: ['Relay-Entry', '🇭🇰HK-Exit', 'Relay-Entry-2', 'DIRECT'],
        'default-selected': 'Relay-Entry',
        'empty-fallback': 'Relay-Entry',
        ...({ 'dialer-proxy': 'Relay-Entry' } as Record<string, unknown>),
      },
    },
    {
      id: 'g-regex',
      name: 'Auto-Regex',
      type: 'url-test',
      config: {
        proxies: ['DIRECT'],
        'include-all-proxies': true,
        filter: 'Relay-Entry|HK',
      },
    },
  ];
  ir.proxyProviders = {
    provider_alpha: {
      type: 'http',
      url: 'https://alpha.example.test/sub?token=DUMMY_TOKEN',
      path: './providers/alpha.yaml',
      proxy: 'Relay-Entry',
      filter: 'Relay-Entry',
      override: {
        'additional-prefix': '[A] ',
        ...({ 'dialer-proxy': 'Relay-Entry' } as Record<string, unknown>),
      },
      ...({ 'dialer-proxy': 'Relay-Entry' } as Record<string, unknown>),
    } as MihomoIR['proxyProviders'][string],
    provider_inline: {
      type: 'inline',
      payload: [
        {
          name: 'Inline-Child',
          type: 'ss',
          server: 'inline.example.test',
          port: 443,
          cipher: 'aes-128-gcm',
          password: 'DUMMY_INLINE_PASSWORD',
          'dialer-proxy': 'Relay-Entry',
        },
      ],
    },
  };
  ir.ruleProviders = {
    rp_alpha: {
      type: 'http',
      behavior: 'domain',
      url: 'https://rules.example.test/list.yaml',
      proxy: 'Relay-Entry',
      ...({ 'dialer-proxy': 'Relay-Entry' } as Record<string, unknown>),
    } as MihomoIR['ruleProviders'][string],
    rp_inline: {
      type: 'inline',
      behavior: 'classical',
      payload: ['DOMAIN,inline.example.test,Relay-Entry'],
    },
  };
  ir.rules = [
    { id: 'r1', type: 'DOMAIN', payload: 'exact.example.test', policy: 'Relay-Entry' },
    { id: 'r2', type: 'DOMAIN', payload: 'other.example.test', policy: 'Relay-Entry-2' },
    { id: 'r3', type: 'SUB-RULE', payload: '(DOMAIN,sub.example.test)', policy: 'Relay-Entry' },
    { id: 'r4', type: 'MATCH', payload: '', policy: 'PROXY' },
  ];
  ir.ntp = {
    enable: true,
    server: 'time.example.test',
    'dialer-proxy': 'Relay-Entry',
  };
  ir.dns = {
    ...ir.dns,
    nameserver: ['https://dns.example.test/dns-query#Relay-Entry'],
  };
  ir.extensions = {
    listeners: [{ name: 'in-1', type: 'mixed', port: 7899, proxy: 'Relay-Entry' }],
  };
  return ir;
}

describe('irStore atomic proxy create/save/rename & Unicode flag roundtrip', () => {
  beforeEach(() => {
    useIRStore.getState().importIR(buildSyntheticIR());
  });

  it('creates a new proxy with an explicit flag prefix and rejects blank/reserved/duplicate names', () => {
    const store = useIRStore.getState();

    const blank: ProxyNode = {
      id: 'p-new-1',
      name: '   ',
      type: 'ss',
      server: 'new.example.test',
      port: 8388,
      config: { cipher: 'aes-128-gcm', password: 'DUMMY' },
    };
    expect(store.createProxy(blank)).toEqual({ ok: false, reason: 'empty' });
    expect(store.createProxy({ ...blank, name: 'DIRECT' })).toEqual({ ok: false, reason: 'reserved' });
    expect(store.createProxy({ ...blank, name: 'GLOBAL' })).toEqual({ ok: false, reason: 'reserved' });
    expect(store.createProxy({ ...blank, name: 'Relay-Entry' })).toEqual({ ok: false, reason: 'duplicate' });
    expect(store.createProxy({ ...blank, name: 'PROXY' })).toEqual({ ok: false, reason: 'duplicate' });
    expect(useIRStore.getState().ir.proxies).toHaveLength(3);

    const okRes = store.createProxy({
      ...blank,
      name: applyRegionFlag('Tokyo-01', 'JP'),
    });
    expect(okRes).toEqual({ ok: true, renamed: false, warnings: [] });
    expect(useIRStore.getState().ir.proxies.map((p) => p.name)).toContain('🇯🇵 Tokyo-01');
  });

  it('preserves untouched names (including compact leading flags) and unknown fields on non-rename edits', () => {
    const before = useIRStore.getState().ir;
    const exitNode = before.proxies.find((p) => p.id === 'p-exit')!;
    const res = useIRStore.getState().saveProxy('p-exit', {
      ...structuredClone(exitNode),
      port: 8443,
    });
    expect(res).toEqual({ ok: true, renamed: false, warnings: [] });

    const after = useIRStore.getState().ir;
    const updatedExit = after.proxies.find((p) => p.id === 'p-exit')!;
    expect(updatedExit.name).toBe('🇭🇰HK-Exit'); // exact original spacing untouched
    expect(updatedExit.port).toBe(8443);
    expect(updatedExit.config['dialer-proxy']).toBe('Relay-Entry');
    // Unrelated collections keep exact references / contents
    expect(after.proxyGroups).toBe(before.proxyGroups);
    expect(after.rules).toBe(before.rules);
  });

  it('atomically updates all exact modeled references on rename and warns without blindly rewriting ambiguous/regex refs', () => {
    const before = useIRStore.getState().ir;
    const relayNode = structuredClone(before.proxies.find((p) => p.id === 'p-relay')!);
    relayNode.port = 9443;
    relayNode.name = applyRegionFlag(relayNode.name, 'JP'); // "🇯🇵 Relay-Entry"

    const res = useIRStore.getState().saveProxy('p-relay', relayNode);
    expect(res.ok).toBe(true);
    if (!res.ok) return;
    expect(res.renamed).toBe(true);

    const after = useIRStore.getState().ir;
    const renamedRelay = after.proxies.find((p) => p.id === 'p-relay')!;
    expect(renamedRelay.name).toBe('🇯🇵 Relay-Entry');
    expect(renamedRelay.port).toBe(9443);
    expect(renamedRelay.config['custom-extra-flag']).toBe('keep-me');

    // Exact modeled references updated:
    const exitNode = after.proxies.find((p) => p.id === 'p-exit')!;
    expect(exitNode.config['dialer-proxy']).toBe('🇯🇵 Relay-Entry');

    const mainGroup = after.proxyGroups.find((g) => g.id === 'g-main')!;
    expect(mainGroup.config.proxies).toEqual(['🇯🇵 Relay-Entry', '🇭🇰HK-Exit', 'Relay-Entry-2', 'DIRECT']);
    expect(mainGroup.config['default-selected']).toBe('🇯🇵 Relay-Entry');
    expect(mainGroup.config['empty-fallback']).toBe('🇯🇵 Relay-Entry');
    expect((mainGroup.config as Record<string, unknown>)['dialer-proxy']).toBe('🇯🇵 Relay-Entry');

    const alphaProvider = after.proxyProviders.provider_alpha as unknown as Record<string, any>;
    expect(alphaProvider.proxy).toBe('🇯🇵 Relay-Entry');
    expect(alphaProvider['dialer-proxy']).toBe('🇯🇵 Relay-Entry');
    expect(alphaProvider.override['dialer-proxy']).toBe('🇯🇵 Relay-Entry');
    expect(after.proxyProviders.provider_inline.payload?.[0]['dialer-proxy']).toBe('🇯🇵 Relay-Entry');

    const alphaRuleProvider = after.ruleProviders.rp_alpha as unknown as Record<string, any>;
    expect(alphaRuleProvider.proxy).toBe('🇯🇵 Relay-Entry');
    expect(alphaRuleProvider['dialer-proxy']).toBe('🇯🇵 Relay-Entry');

    expect(after.rules.find((r) => r.id === 'r1')?.policy).toBe('🇯🇵 Relay-Entry');
    expect(after.ntp?.['dialer-proxy']).toBe('🇯🇵 Relay-Entry');

    // No blind substring/regex rewriting:
    expect(after.proxies.find((p) => p.id === 'p-similar')?.name).toBe('Relay-Entry-2');
    expect(after.rules.find((r) => r.id === 'r2')?.policy).toBe('Relay-Entry-2');
    expect(after.rules.find((r) => r.id === 'r3')?.policy).toBe('Relay-Entry'); // SUB-RULE untouched
    expect(after.proxyGroups.find((g) => g.id === 'g-regex')?.config.filter).toBe('Relay-Entry|HK');
    expect(after.proxyProviders.provider_alpha.filter).toBe('Relay-Entry');
    expect(after.dns.nameserver).toEqual(['https://dns.example.test/dns-query#Relay-Entry']);
    expect(after.extensions?.listeners).toEqual([
      { name: 'in-1', type: 'mixed', port: 7899, proxy: 'Relay-Entry' },
    ]);

    // Ambiguous/unsupported references warned clearly:
    const kinds = res.warnings.map((w) => w.kind);
    expect(kinds).toContain('group-filter');
    expect(kinds).toContain('provider-filter');
    expect(kinds).toContain('dns-proxy-fragment');
    expect(kinds).toContain('inline-rule-provider');
    expect(kinds).toContain('sub-rule-policy');
    expect(kinds).toContain('extension');
  });

  it('rejects colliding, blank, and reserved renames atomically with ZERO partial changes', () => {
    const beforeSnapshot = JSON.stringify(useIRStore.getState().ir);
    const relayNode = structuredClone(useIRStore.getState().ir.proxies.find((p) => p.id === 'p-relay')!);

    // Mutate BOTH a field (port) and name to a duplicate / reserved / blank name
    const dupRes = useIRStore.getState().saveProxy('p-relay', {
      ...relayNode,
      port: 19999,
      name: 'Relay-Entry-2',
    });
    expect(dupRes).toEqual({ ok: false, reason: 'duplicate' });
    expect(JSON.stringify(useIRStore.getState().ir)).toBe(beforeSnapshot);

    const groupConflict = useIRStore.getState().saveProxy('p-relay', {
      ...relayNode,
      port: 19999,
      name: 'PROXY',
    });
    expect(groupConflict).toEqual({ ok: false, reason: 'duplicate' });
    expect(JSON.stringify(useIRStore.getState().ir)).toBe(beforeSnapshot);

    const reservedRes = useIRStore.getState().saveProxy('p-relay', {
      ...relayNode,
      port: 19999,
      name: 'REJECT',
    });
    expect(reservedRes).toEqual({ ok: false, reason: 'reserved' });
    expect(JSON.stringify(useIRStore.getState().ir)).toBe(beforeSnapshot);

    const blankRes = useIRStore.getState().saveProxy('p-relay', {
      ...relayNode,
      port: 19999,
      name: '   ',
    });
    expect(blankRes).toEqual({ ok: false, reason: 'empty' });
    expect(JSON.stringify(useIRStore.getState().ir)).toBe(beforeSnapshot);
  });

  it('round-trips Unicode flag names through YAML export/import without inventing country or icon fields', async () => {
    // Replace existing compact flag 🇭🇰HK-Exit with 🇸🇬 HK-Exit, and add 🇯🇵 to Relay-Entry
    const exitNode = structuredClone(useIRStore.getState().ir.proxies.find((p) => p.id === 'p-exit')!);
    exitNode.name = applyRegionFlag(exitNode.name, 'SG');
    expect(useIRStore.getState().saveProxy('p-exit', exitNode).ok).toBe(true);

    const exporter = new MihomoExporter();
    const yamlText = exporter.export(useIRStore.getState().ir);
    const parsed = yaml.load(yamlText) as Record<string, any>;

    const exportedExit = parsed.proxies.find((p: any) => p.name === '🇸🇬 HK-Exit');
    expect(exportedExit).toBeDefined();
    expect(exportedExit.country).toBeUndefined();
    expect(exportedExit.icon).toBeUndefined();
    expect(exportedExit['dialer-proxy']).toBe('Relay-Entry');

    const exportedRelay = parsed.proxies.find((p: any) => p.name === 'Relay-Entry');
    expect(exportedRelay['custom-extra-flag']).toBe('keep-me');

    const mainGroup = parsed['proxy-groups'].find((g: any) => g.name === 'PROXY');
    expect(mainGroup.proxies).toContain('🇸🇬 HK-Exit');

    const importer = new MihomoYAMLImporter();
    const reimported = await importer.import(yamlText);
    expect(reimported.success).toBe(true);
    expect(reimported.ir?.proxies.map((p) => p.name)).toContain('🇸🇬 HK-Exit');
  });
});
