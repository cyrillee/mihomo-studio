import { describe, expect, it, vi, afterEach } from 'vitest';
import {
  fetchLocalSubContent,
  fetchLocalSubHistory,
  fetchLocalSubRevision,
  fetchLocalSubStatus,
  publishLocalSub,
  rotateLocalSub,
  revokeLocalSub,
} from '../localSub';

afterEach(() => {
  vi.unstubAllGlobals();
});

function mockFetch(body: unknown, ok = true, status = ok ? 200 : 500) {
  const fn = vi.fn(async () => ({ ok, status, json: async () => body }) as Response);
  vi.stubGlobal('fetch', fn);
  return fn;
}

describe('localSub API client', () => {
  it('returns published outcome on 200, sends optional metadata name, and normalizes diagnostics', async () => {
    const fetchSpy = mockFetch({
      published: true,
      validation: { valid: true, exitCode: 0, stdout: '', stderr: '', durationMs: 42, diagnostics: null },
      subscription: {
        published: true,
        active: true,
        name: '家庭主力配置',
        url: 'https://sub.example.test:8443/sub/abc123',
        path: '/sub/abc123',
        baseUrlConfigured: true,
        revision: 1,
        sizeBytes: 120,
        sha256: 'deadbeef',
      },
    });
    const outcome = await publishLocalSub('mode: rule\n', '  家庭主力配置  ');
    expect(outcome.kind).toBe('published');
    if (outcome.kind !== 'published') return;
    expect(outcome.subscription.url).toBe('https://sub.example.test:8443/sub/abc123');
    expect(outcome.subscription.name).toBe('家庭主力配置');
    expect(outcome.validation.diagnostics).toEqual([]);
    const sentBody = JSON.parse(String((fetchSpy.mock.calls[0] as unknown as [string, RequestInit])[1].body));
    expect(sentBody).toEqual({ config: 'mode: rule\n', name: '家庭主力配置' });
  });

  it('returns validation_failed with preservedPrevious on 422', async () => {
    mockFetch(
      {
        published: false,
        preservedPrevious: true,
        validation: {
          valid: false,
          exitCode: 1,
          stdout: 'level=error msg="bad mode"',
          stderr: '',
          durationMs: 18,
          diagnostics: [{ line: 1, severity: 'error', message: 'bad mode' }],
        },
        error: { code: 'validation_failed', message: 'mihomo -t validation failed' },
      },
      false,
      422,
    );
    const outcome = await publishLocalSub('mode: broken\n');
    expect(outcome.kind).toBe('validation_failed');
    if (outcome.kind !== 'validation_failed') return;
    expect(outcome.preservedPrevious).toBe(true);
    expect(outcome.validation.diagnostics).toHaveLength(1);
  });

  it('handles status, rotate, and revoke responses', async () => {
    mockFetch({ published: false, active: false, baseUrlConfigured: false, revision: 0, sizeBytes: 0 });
    expect((await fetchLocalSubStatus())?.published).toBe(false);

    mockFetch({
      published: true,
      active: true,
      url: '/sub/newtok',
      path: '/sub/newtok',
      baseUrlConfigured: false,
      revision: 1,
      sizeBytes: 120,
    });
    expect((await rotateLocalSub()).path).toBe('/sub/newtok');

    mockFetch({ published: true, active: false, baseUrlConfigured: false, revision: 1, sizeBytes: 120 });
    expect((await revokeLocalSub()).active).toBe(false);
  });

  it('fetches published YAML content and retained history revisions for authenticated admin editing', async () => {
    mockFetch({
      config: 'mode: rule\nproxies: []\n',
      name: '主力配置',
      revision: 3,
      sizeBytes: 23,
      sha256: 'abc123',
      updatedAt: '2026-12-24T00:00:00Z',
      current: true,
    });
    const content = await fetchLocalSubContent();
    expect(content.config).toBe('mode: rule\nproxies: []\n');
    expect(content.name).toBe('主力配置');
    expect(content.revision).toBe(3);

    mockFetch({
      items: [
        { revision: 3, name: '主力配置', publishedAt: '2026-12-24T00:00:00Z', sizeBytes: 23, sha256: 'abc123', current: true },
        { revision: 2, name: '旧版配置', publishedAt: '2026-12-23T00:00:00Z', sizeBytes: 20, sha256: 'def456', current: false },
      ],
      activeRevision: 3,
      maxEntries: 10,
    });
    const history = await fetchLocalSubHistory();
    expect(history.items).toHaveLength(2);
    expect(history.activeRevision).toBe(3);
    expect(history.maxEntries).toBe(10);

    mockFetch({
      config: 'mode: rule\n# rev2\n',
      name: '旧版配置',
      revision: 2,
      sizeBytes: 18,
      sha256: 'def456',
      current: false,
    });
    const rev2 = await fetchLocalSubRevision(2);
    expect(rev2.revision).toBe(2);
    expect(rev2.name).toBe('旧版配置');
    expect(rev2.current).toBe(false);

    await expect(fetchLocalSubRevision(0)).rejects.toThrow('invalid revision');
    await expect(fetchLocalSubRevision(-5)).rejects.toThrow('invalid revision');

    mockFetch({ error: { code: 'unauthorized', message: 'authentication required' } }, false, 401);
    await expect(fetchLocalSubContent()).rejects.toThrow('authentication required');
  });
});
