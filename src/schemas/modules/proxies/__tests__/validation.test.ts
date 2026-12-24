import { describe, expect, it } from 'vitest';
import { createDefaultIR, type ProxyNode } from '../../../../core/ir';
import { MihomoYAMLImporter } from '../../../../core/importers/mihomo';
import { MihomoExporter } from '../../../../core/exporters/mihomo';
import { evaluateShowIf } from '../../../../hooks/useConditionalField';
import en from '../../../../locales/en.json';
import zh from '../../../../locales/zh.json';
import { useIRStore } from '../../../../store/irStore';
import { applyRegionFlag } from '../../../../utils/regionFlags';
import { getProtocolSchema } from '../index';
import { validateProxyDraft } from '../validation';

function lookupKey(obj: Record<string, any>, key: string): string {
  const parts = key.split('.');
  let current: any = obj;
  for (const part of parts) {
    if (current && typeof current === 'object' && part in current) {
      current = current[part];
    } else {
      return key;
    }
  }
  return typeof current === 'string' ? current : key;
}

function makeTranslator(locale: Record<string, any>) {
  return (key: string, options?: Record<string, string | number>): string => {
    let text = lookupKey(locale, key);
    if (options) {
      for (const [k, v] of Object.entries(options)) {
        text = text.replace(new RegExp(`\\{\\{${k}\\}\\}`, 'g'), String(v));
      }
    }
    return text;
  };
}

const tEn = makeTranslator(en);
const tZh = makeTranslator(zh);

describe('evaluateShowIf', () => {
  it('returns true when showIf is absent and enforces AND semantics for arrays', () => {
    expect(evaluateShowIf(undefined, {})).toBe(true);
    expect(
      evaluateShowIf(
        [
          { field: 'config.plugin', operator: 'eq', value: 'v2ray-plugin' },
          { field: 'config.plugin-opts.tls', operator: 'eq', value: true },
        ],
        { config: { plugin: 'v2ray-plugin', 'plugin-opts': { tls: false } } }
      )
    ).toBe(false);
    expect(
      evaluateShowIf(
        [
          { field: 'config.plugin', operator: 'eq', value: 'v2ray-plugin' },
          { field: 'config.plugin-opts.tls', operator: 'eq', value: true },
        ],
        { config: { plugin: 'v2ray-plugin', 'plugin-opts': { tls: true } } }
      )
    ).toBe(true);
  });
});

describe('validateProxyDraft & edit/save flow', () => {
  const plainSSYaml = `
proxies:
  - name: "Plain-SS"
    type: ss
    server: ss.example.com
    port: 8388
    cipher: aes-256-gcm
    password: secret-password-123
    udp: true
    dialer-proxy: "Relay"
    x-custom-field: preserve-me
proxy-groups:
  - name: "Auto"
    type: select
    proxies:
      - "Plain-SS"
`;

  const importer = new MihomoYAMLImporter();
  const exporter = new MihomoExporter();

  it('allows no-op save of a valid imported plain Shadowsocks node and preserves untouched YAML fields', async () => {
    const parsed = await importer.import(plainSSYaml);
    expect(parsed.ir?.proxies).toHaveLength(1);
    const node = parsed.ir!.proxies[0];
    const schema = getProtocolSchema('ss');

    expect(validateProxyDraft(schema, node, tZh)).toBeNull();
    expect(validateProxyDraft(schema, node, tEn)).toBeNull();

    useIRStore.setState({ ir: parsed.ir! });
    const result = useIRStore.getState().saveProxy(node.id, structuredClone(node));
    expect(result.ok).toBe(true);

    const out = exporter.export(useIRStore.getState().ir);
    expect(out).toContain('name: Plain-SS');
    expect(out).toContain('cipher: aes-256-gcm');
    expect(out).toContain('password: secret-password-123');
    expect(out).toContain('dialer-proxy: Relay');
    expect(out).toContain('x-custom-field: preserve-me');
    expect(out).not.toContain('plugin:');
    expect(out).not.toContain('plugin-opts:');
  });

  it('allows adding a region flag prefix to a valid plain SS node and updates group references atomically', async () => {
    const parsed = await importer.import(plainSSYaml);
    const node = parsed.ir!.proxies[0];
    const draft = structuredClone(node);
    draft.name = applyRegionFlag(draft.name, 'HK');
    expect(draft.name).toBe('🇭🇰 Plain-SS');

    const schema = getProtocolSchema('ss');
    expect(validateProxyDraft(schema, draft, tZh)).toBeNull();

    useIRStore.setState({ ir: parsed.ir! });
    const result = useIRStore.getState().saveProxy(node.id, draft);
    expect(result.ok).toBe(true);

    const updated = useIRStore.getState().ir;
    expect(updated.proxies[0].name).toBe('🇭🇰 Plain-SS');
    expect(updated.proxies[0].config.password).toBe('secret-password-123');
    expect(updated.proxies[0].config['x-custom-field']).toBe('preserve-me');
    expect(updated.proxyGroups[0].config.proxies).toEqual(['🇭🇰 Plain-SS']);
  });

  it('ignores inactive SS plugin required and range fields when no plugin is selected', () => {
    const node: ProxyNode = {
      id: 'ss-plain',
      name: 'SS-Plain',
      type: 'ss',
      server: 'ss.example.com',
      port: 443,
      config: {
        cipher: 'aes-128-gcm',
        password: 'pw',
        // Stale inactive plugin-opts must not trigger validation when plugin is unset
        'plugin-opts': {
          mtu: -10,
        },
      },
    };
    const schema = getProtocolSchema('ss');
    expect(validateProxyDraft(schema, node, tEn)).toBeNull();
    expect(validateProxyDraft(schema, node, tZh)).toBeNull();
  });

  it('enforces required fields when a Shadowsocks plugin is selected', () => {
    const schema = getProtocolSchema('ss');

    const shadowTls: ProxyNode = {
      id: 'ss-stls',
      name: 'SS-STLS',
      type: 'ss',
      server: 'ss.example.com',
      port: 443,
      config: {
        cipher: 'aes-128-gcm',
        password: 'pw',
        plugin: 'shadow-tls',
        'plugin-opts': {},
      },
    };
    expect(validateProxyDraft(schema, shadowTls, tEn)).toBe(
      `${tEn('proxy.commonTls.host.label')} is required.`
    );
    expect(validateProxyDraft(schema, shadowTls, tZh)).toBe(
      `请填写「${tZh('proxy.commonTls.host.label')}」。`
    );

    const restls: ProxyNode = {
      ...shadowTls,
      config: { ...shadowTls.config, plugin: 'restls', 'plugin-opts': {} },
    };
    expect(validateProxyDraft(schema, restls, tEn)).toContain(tEn('proxy.commonTls.host.label'));

    const jlsMissingUser: ProxyNode = {
      ...shadowTls,
      config: {
        ...shadowTls.config,
        plugin: 'jls',
        'plugin-opts': { host: 'example.com' },
      },
    };
    expect(validateProxyDraft(schema, jlsMissingUser, tEn)).toBe(
      `${tEn('proxy.jls.username.label')} is required.`
    );

    const jlsMissingPassword: ProxyNode = {
      ...shadowTls,
      config: {
        ...shadowTls.config,
        plugin: 'jls',
        'plugin-opts': { host: 'example.com', username: 'alice' },
      },
    };
    expect(validateProxyDraft(schema, jlsMissingPassword, tEn)).toBe(
      `${tEn('proxy.jls.password.label')} is required.`
    );
  });

  it('still rejects actually missing cipher or password on plain Shadowsocks', () => {
    const schema = getProtocolSchema('ss');

    const missingCipher: ProxyNode = {
      id: 'ss-no-cipher',
      name: 'NoCipher',
      type: 'ss',
      server: 'ss.example.com',
      port: 443,
      config: { password: 'pw' },
    };
    expect(validateProxyDraft(schema, missingCipher, tEn)).toBe(
      `${tEn('proxy.ss.cipher.label')} is required.`
    );
    expect(validateProxyDraft(schema, missingCipher, tZh)).toBe(
      `请填写「${tZh('proxy.ss.cipher.label')}」。`
    );

    const missingPassword: ProxyNode = {
      id: 'ss-no-pw',
      name: 'NoPassword',
      type: 'ss',
      server: 'ss.example.com',
      port: 443,
      config: { cipher: 'aes-256-gcm', password: '' },
    };
    expect(validateProxyDraft(schema, missingPassword, tEn)).toBe(
      `${tEn('proxy.common.password.label')} is required.`
    );
    expect(validateProxyDraft(schema, missingPassword, tZh)).toBe(
      `请填写「${tZh('proxy.common.password.label')}」。`
    );
  });

  it('validates active advanced/collapsed conditional fields (smux brutal) and skips when inactive', () => {
    const schema = getProtocolSchema('ss');

    // smux disabled -> invalid nested brutal-opts.up is ignored
    const smuxOff: ProxyNode = {
      id: 'ss-smux-off',
      name: 'SS-Smux-Off',
      type: 'ss',
      server: 'ss.example.com',
      port: 443,
      config: {
        cipher: 'aes-128-gcm',
        password: 'pw',
        smux: { enabled: false, 'brutal-opts': { enabled: true, up: -5 } },
      },
    };
    expect(validateProxyDraft(schema, smuxOff, tEn)).toBeNull();

    // smux enabled + brutal enabled -> active even if advanced section is collapsed
    const smuxOn: ProxyNode = {
      ...smuxOff,
      config: {
        cipher: 'aes-128-gcm',
        password: 'pw',
        smux: { enabled: true, 'brutal-opts': { enabled: true, up: -5 } },
      },
    };
    expect(validateProxyDraft(schema, smuxOn, tEn)).toBe(
      `${tEn('proxy.smux.brutalUp.label')} must be at least 0.`
    );
    expect(validateProxyDraft(schema, smuxOn, tZh)).toBe(
      `「${tZh('proxy.smux.brutalUp.label')}」不能小于 0。`
    );
  });

  it('handles conditional fields across snell, vmess, anytls, and tuic schemas', () => {
    // Snell without obfs enabled passes; with jls enabled requires host & username
    const snellSchema = getProtocolSchema('snell');
    const snellPlain: ProxyNode = {
      id: 'snell-1',
      name: 'Snell-Plain',
      type: 'snell',
      server: 'snell.example.com',
      port: 443,
      config: { psk: 'psk-value', version: 4, obfsEnabled: false },
    };
    expect(validateProxyDraft(snellSchema, snellPlain, tEn)).toBeNull();

    const snellJls: ProxyNode = {
      ...snellPlain,
      config: {
        psk: 'psk-value',
        version: 4,
        obfsEnabled: true,
        'obfs-opts': { mode: 'jls', host: 'example.com' },
      },
    };
    expect(validateProxyDraft(snellSchema, snellJls, tEn)).toBe(
      `${tEn('proxy.jls.username.label')} is required.`
    );

    // VMess without mekya passes; with mekya enabled requires url
    const vmessSchema = getProtocolSchema('vmess');
    const vmessTcp: ProxyNode = {
      id: 'vmess-1',
      name: 'VMess-TCP',
      type: 'vmess',
      server: 'vmess.example.com',
      port: 443,
      config: {
        uuid: '11111111-1111-1111-1111-111111111111',
        alterId: 0,
        cipher: 'auto',
        network: 'tcp',
        'mekya-opts': { 'max-write-delay': -1 },
      },
    };
    expect(validateProxyDraft(vmessSchema, vmessTcp, tEn)).toBeNull();

    const vmessMekya: ProxyNode = {
      ...vmessTcp,
      config: { ...vmessTcp.config, network: 'mekya', 'mekya-opts': {} },
    };
    expect(validateProxyDraft(vmessSchema, vmessMekya, tEn)).toBe(
      `${tEn('proxy.mekya.url.label')} is required.`
    );

    // AnyTLS without shadow-tls passes; with shadow-tls requires password
    const anytlsSchema = getProtocolSchema('anytls');
    const anytlsPlain: ProxyNode = {
      id: 'anytls-1',
      name: 'AnyTLS-Plain',
      type: 'anytls',
      server: 'anytls.example.com',
      port: 443,
      config: { password: 'pw' },
    };
    expect(validateProxyDraft(anytlsSchema, anytlsPlain, tEn)).toBeNull();

    const anytlsStls: ProxyNode = {
      ...anytlsPlain,
      config: { password: 'pw', anytlsSecurityLayer: 'shadow-tls', 'shadow-tls-opts': {} },
    };
    expect(validateProxyDraft(anytlsSchema, anytlsStls, tEn)).toContain(
      tEn('proxy.shadowTls.password.label')
    );

    // TUIC invalid UUID pattern produces localized fieldPattern message
    const tuicSchema = getProtocolSchema('tuic');
    const tuicBadUuid: ProxyNode = {
      id: 'tuic-1',
      name: 'TUIC-Bad',
      type: 'tuic',
      server: 'tuic.example.com',
      port: 443,
      config: { uuid: 'not-a-uuid', password: 'pw' },
    };
    expect(validateProxyDraft(tuicSchema, tuicBadUuid, tEn)).toBe(
      `${tEn('proxy.tuic.uuid.label')} has an invalid format.`
    );
    expect(validateProxyDraft(tuicSchema, tuicBadUuid, tZh)).toBe(
      `「${tZh('proxy.tuic.uuid.label')}」格式不正确。`
    );

    // Port out of range produces localized fieldRange message
    const badPort: ProxyNode = {
      ...anytlsPlain,
      port: 70000,
    };
    expect(validateProxyDraft(anytlsSchema, badPort, tEn)).toBe(
      `${tEn('proxy.port.label')} must be between 1 and 65535.`
    );
    expect(validateProxyDraft(anytlsSchema, badPort, tZh)).toBe(
      `「${tZh('proxy.port.label')}」必须在 1 到 65535 之间。`
    );

    // Reset global store
    useIRStore.setState({ ir: createDefaultIR() });
  });

  it('defines all proxy.validation message keys in both zh and en locales', () => {
    const keys = [
      'fieldRequired',
      'fieldNumber',
      'fieldRange',
      'fieldMin',
      'fieldMax',
      'fieldPattern',
    ] as const;
    for (const key of keys) {
      expect((en.proxy.validation as Record<string, string>)[key]).toContain('{{label}}');
      expect((zh.proxy.validation as Record<string, string>)[key]).toContain('{{label}}');
    }
  });
});
