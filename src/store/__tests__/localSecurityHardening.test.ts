import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MihomoYAMLImporter } from '../../core/importers';
import { MihomoExporter } from '../../core/exporters';
import { logoutLocalSession } from '../../api/mihomo';
import { executeLocalLogout } from '../../components/common/LocalLogoutButton';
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
  let replaceSpy: ReturnType<typeof vi.fn>;
  const origFetch = globalThis.fetch;

  beforeEach(() => {
    const ls = new MemoryStorage();
    const ss = new MemoryStorage();
    replaceSpy = vi.fn();
    Object.defineProperty(globalThis, 'window', {
      value: {
        localStorage: ls,
        sessionStorage: ss,
        location: { replace: replaceSpy },
      },
      configurable: true,
      writable: true,
    });
  });

  afterEach(() => {
    globalThis.fetch = origFetch;
    vi.restoreAllMocks();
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

  it('logoutLocalSession reports 200, 403, 500, and network errors without blindly redirecting', async () => {
    globalThis.fetch = vi.fn().mockResolvedValueOnce(
      new Response(JSON.stringify({ ok: true }), { status: 200 }),
    );
    expect(await logoutLocalSession()).toEqual({ ok: true });
    expect(replaceSpy).not.toHaveBeenCalled();

    globalThis.fetch = vi.fn().mockResolvedValueOnce(
      new Response(JSON.stringify({ error: { message: 'Cross-origin request rejected' } }), {
        status: 403,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    expect(await logoutLocalSession()).toEqual({
      ok: false,
      status: 403,
      message: 'Cross-origin request rejected',
    });
    expect(replaceSpy).not.toHaveBeenCalled();

    globalThis.fetch = vi.fn().mockResolvedValueOnce(
      new Response('internal error', { status: 500 }),
    );
    expect(await logoutLocalSession()).toEqual({
      ok: false,
      status: 500,
      message: 'HTTP 500',
    });
    expect(replaceSpy).not.toHaveBeenCalled();

    globalThis.fetch = vi.fn().mockRejectedValueOnce(new TypeError('Failed to fetch'));
    expect(await logoutLocalSession()).toEqual({
      ok: false,
      message: 'network',
    });
    expect(replaceSpy).not.toHaveBeenCalled();
  });

  it('executeLocalLogout preserves drafts and stays on page on failure, and only clears drafts when checked and confirmed on success', async () => {
    const slot = newDocumentSlot();
    const seedDrafts = () => {
      window.localStorage.setItem(irKeyFor(slot), '{"state":{"proxies":[]}}');
      window.localStorage.setItem(metaKeyFor(slot), '{"state":{"dirty":true}}');
      window.localStorage.setItem('mihomo-ui-storage', '{"state":{"theme":"dark"}}');
    };

    // 1. Failure (403/500/network) even with clearDrafts=true MUST NOT clear drafts or redirect.
    seedDrafts();
    const failOutcome = await executeLocalLogout({
      clearDrafts: true,
      logout: async () => ({ ok: false, status: 403, message: 'Cross-origin request rejected' }),
    });
    expect(failOutcome).toEqual({
      ok: false,
      status: 403,
      message: 'Cross-origin request rejected',
    });
    expect(window.localStorage.getItem(irKeyFor(slot))).not.toBeNull();
    expect(replaceSpy).not.toHaveBeenCalled();

    // 2. Success with clearDrafts=false redirects to /login and keeps drafts untouched.
    const keepOutcome = await executeLocalLogout({
      clearDrafts: false,
      logout: async () => ({ ok: true }),
    });
    expect(keepOutcome).toEqual({ ok: true });
    expect(window.localStorage.getItem(irKeyFor(slot))).not.toBeNull();
    expect(replaceSpy).toHaveBeenCalledTimes(1);
    expect(replaceSpy).toHaveBeenCalledWith('/login');

    // 3. Success with clearDrafts=true clears drafts (keeping UI prefs) and redirects to /login.
    replaceSpy.mockClear();
    const clearOutcome = await executeLocalLogout({
      clearDrafts: true,
      logout: async () => ({ ok: true }),
    });
    expect(clearOutcome).toEqual({ ok: true });
    expect(window.localStorage.getItem(irKeyFor(slot))).toBeNull();
    expect(window.localStorage.getItem(metaKeyFor(slot))).toBeNull();
    expect(window.localStorage.getItem('mihomo-ui-storage')).toBe('{"state":{"theme":"dark"}}');
    expect(replaceSpy).toHaveBeenCalledTimes(1);
    expect(replaceSpy).toHaveBeenCalledWith('/login');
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
