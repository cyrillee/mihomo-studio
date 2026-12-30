import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeEach, describe, expect, it } from 'vitest';
import { MihomoYAMLImporter } from '../../core/importers';
import { MihomoExporter } from '../../core/exporters';
import {
  clearAllLocalDrafts,
  irKeyFor,
  metaKeyFor,
  newDocumentSlot,
} from '../draftKeys';

class MemoryStorage implements Storage {
  private map = new Map<string, string>();
  get length(): number {
    return this.map.size;
  }
  clear(): void {
    this.map.clear();
  }
  getItem(key: string): string | null {
    return this.map.has(key) ? this.map.get(key)! : null;
  }
  key(index: number): string | null {
    return [...this.map.keys()][index] ?? null;
  }
  removeItem(key: string): void {
    this.map.delete(key);
  }
  setItem(key: string, value: string): void {
    this.map.set(key, value);
  }
}

describe('NAS local security hardening', () => {
  beforeEach(() => {
    const ls = new MemoryStorage();
    const ss = new MemoryStorage();
    Object.defineProperty(globalThis, 'window', {
      value: { localStorage: ls, sessionStorage: ss },
      configurable: true,
      writable: true,
    });
  });

  it('index.html has zero third-party CDN links and zero inline scripts', () => {
    const html = readFileSync(resolve(process.cwd(), 'index.html'), 'utf-8');
    expect(html).not.toMatch(/cdn\.jsdelivr\.net/i);
    expect(html).not.toMatch(/https?:\/\//i);
    expect(html).toContain('<script src="/theme-init.js"></script>');
    // Every <script> tag in index.html must use a src attribute (no inline script body).
    const scriptTags = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)];
    expect(scriptTags.length).toBeGreaterThanOrEqual(2);
    for (const [, attrs, body] of scriptTags) {
      expect(attrs).toMatch(/\bsrc=/i);
      expect(body.trim()).toBe('');
    }
  });

  it('clearAllLocalDrafts removes client/server drafts without deleting UI preferences', () => {
    const slot = newDocumentSlot();
    window.localStorage.setItem(irKeyFor(slot), JSON.stringify({ state: { proxies: [] } }));
    window.localStorage.setItem(metaKeyFor(slot), JSON.stringify({ state: { dirty: true } }));
    window.localStorage.setItem('mihomo-server-draft', '{"state":{"listeners":[]}}');
    window.localStorage.setItem('mihomo-ui-storage', '{"state":{"theme":"dark"}}');

    clearAllLocalDrafts();

    expect(window.localStorage.getItem(irKeyFor(slot))).toBeNull();
    expect(window.localStorage.getItem(metaKeyFor(slot))).toBeNull();
    expect(window.localStorage.getItem('mihomo-server-draft')).toBeNull();
    expect(window.localStorage.getItem('mihomo-ui-storage')).toBe('{"state":{"theme":"dark"}}');
  });

  it('round-trips a full Mihomo config with proxies, providers, groups, GEOIP, and GEOSITE rules', async () => {
    const inputYaml = `mixed-port: 7890
mode: rule
allow-lan: false
log-level: info
proxies:
  - name: Node-HK
    type: trojan
    server: hk.example.test
    port: 443
    password: SYNTHETIC_TROJAN_PASS
    sni: hk.example.test
proxy-providers:
  upstream_sub:
    type: http
    url: https://provider.example.test/sub?token=SYNTHETIC_PROVIDER_TOKEN
    path: ./providers/upstream.yaml
    interval: 3600
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - Node-HK
      - DIRECT
    use:
      - upstream_sub
rules:
  - GEOSITE,cn,DIRECT
  - GEOIP,CN,DIRECT,no-resolve
  - IP-ASN,13335,DIRECT,no-resolve
  - MATCH,PROXY
`;

    const importer = new MihomoYAMLImporter();
    const imported = await importer.import(inputYaml);
    expect(imported.success).toBe(true);
    expect(imported.ir).toBeDefined();

    const exporter = new MihomoExporter();
    const exported = exporter.export(imported.ir!);
    expect(exported).toContain('Node-HK');
    expect(exported).toContain('https://provider.example.test/sub?token=SYNTHETIC_PROVIDER_TOKEN');
    expect(exported).toContain('GEOSITE,cn,DIRECT');
    expect(exported).toContain('GEOIP,CN,DIRECT,no-resolve');
    expect(exported).toContain('IP-ASN,13335,DIRECT,no-resolve');
  });
});
