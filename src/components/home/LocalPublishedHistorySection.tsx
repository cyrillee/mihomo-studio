import { useCallback, useEffect, useState } from 'react';
import { motion } from 'motion/react';
import { Clock, ExternalLink, History, RotateCw, AlertTriangle } from 'lucide-react';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import * as anim from '../../animation/tokens';
import { fetchLocalSubHistory } from '../../api/localSub';
import type { LocalSubHistoryItem } from '../../api/localSub';

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1)} KiB`;
}

function formatTimestamp(iso?: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

/**
 * NAS-mode home-page section showing the latest 10 successful published
 * configuration snapshots (newest first) with custom metadata name, revision,
 * publication time, current active badge, and one-click Open/Edit into a fresh
 * editor draft (never auto-publishes or rotates tokens).
 */
export function LocalPublishedHistorySection() {
  const { t } = useTranslation();
  const navigate = useNavigate();

  const [items, setItems] = useState<LocalSubHistoryItem[]>([]);
  const [maxEntries, setMaxEntries] = useState(10);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const loadHistory = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const data = await fetchLocalSubHistory();
      setItems(data.items);
      setMaxEntries(data.maxEntries);
    } catch (err) {
      setError(err instanceof Error ? err.message : t('nas.history.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void loadHistory();
  }, [loadHistory]);

  return (
    <motion.section
      variants={anim.fadeUp}
      className="md:col-span-2 p-5 rounded-xl border space-y-4"
      style={{
        backgroundColor: 'var(--bg-primary)',
        borderColor: 'var(--border-color)',
      }}
      aria-labelledby="nas-published-history-heading"
    >
      <div className="flex items-center justify-between gap-3 flex-wrap">
        <div className="min-w-0">
          <div className="flex items-center gap-2 flex-wrap">
            <History size={18} style={{ color: 'var(--accent)' }} />
            <h2
              id="nas-published-history-heading"
              className="text-base font-semibold"
              style={{ color: 'var(--text-primary)' }}
            >
              {t('nas.history.title')}
            </h2>
            <span
              className="px-2 py-0.5 rounded-full text-xs"
              style={{
                backgroundColor: 'var(--bg-tertiary)',
                color: 'var(--text-secondary)',
              }}
            >
              {t('nas.history.retentionBadge', { max: maxEntries })}
            </span>
          </div>
          <p className="text-xs mt-1 leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {t('nas.history.subtitle')}
          </p>
        </div>

        <button
          type="button"
          onClick={() => void loadHistory()}
          disabled={loading}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium disabled:opacity-50"
          style={{
            backgroundColor: 'var(--bg-tertiary)',
            color: 'var(--text-primary)',
          }}
        >
          <RotateCw size={13} className={loading ? 'animate-spin' : ''} />
          {t('nas.history.refresh')}
        </button>
      </div>

      {error && (
        <div
          role="alert"
          className="p-3 rounded-lg border text-xs flex items-center gap-2"
          style={{
            backgroundColor: 'rgba(239, 68, 68, 0.08)',
            borderColor: 'rgba(239, 68, 68, 0.35)',
            color: '#ef4444',
          }}
        >
          <AlertTriangle size={14} className="shrink-0" />
          <span>{error}</span>
        </div>
      )}

      {loading && items.length === 0 ? (
        <p className="py-6 text-center text-sm" style={{ color: 'var(--text-secondary)' }}>
          {t('nas.history.loading')}
        </p>
      ) : items.length === 0 ? (
        <div
          className="p-6 rounded-lg border text-center space-y-1.5"
          style={{
            backgroundColor: 'var(--bg-secondary)',
            borderColor: 'var(--border-color)',
          }}
        >
          <p className="text-sm font-medium" style={{ color: 'var(--text-primary)' }}>
            {t('nas.history.emptyTitle')}
          </p>
          <p className="text-xs leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {t('nas.history.emptyHint')}
          </p>
        </div>
      ) : (
        <ul className="space-y-2">
          {items.map((item) => {
            const label = item.name?.trim() || t('editor.newConfigName');
            return (
              <li
                key={item.revision}
                className="flex items-center justify-between gap-3 p-3.5 rounded-lg border flex-wrap sm:flex-nowrap"
                style={{
                  backgroundColor: 'var(--bg-secondary)',
                  borderColor: item.current
                    ? 'rgba(22, 163, 74, 0.45)'
                    : 'var(--border-color)',
                }}
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span
                      className="font-medium text-sm truncate"
                      style={{ color: 'var(--text-primary)' }}
                      title={label}
                    >
                      {label}
                    </span>
                    <span
                      className="px-1.5 py-0.5 rounded text-xs font-mono shrink-0"
                      style={{
                        backgroundColor: 'var(--bg-tertiary)',
                        color: 'var(--text-secondary)',
                      }}
                    >
                      #{item.revision}
                    </span>
                    {item.current && (
                      <span
                        className="px-2 py-0.5 rounded-full text-xs font-medium shrink-0"
                        style={{
                          backgroundColor: 'rgba(22, 163, 74, 0.16)',
                          color: '#16a34a',
                        }}
                      >
                        {t('nas.history.activeBadge')}
                      </span>
                    )}
                  </div>
                  <div
                    className="flex items-center gap-3 text-xs flex-wrap"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    <span className="inline-flex items-center gap-1">
                      <Clock size={12} />
                      {formatTimestamp(item.publishedAt)}
                    </span>
                    <span className="font-mono">{formatBytes(item.sizeBytes)}</span>
                    <span className="font-mono">{item.sha256.slice(0, 12)}…</span>
                  </div>
                </div>

                <button
                  type="button"
                  onClick={() => navigate(`/client-config-editor?loadRev=${item.revision}`)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium shrink-0 text-white"
                  style={{ backgroundColor: 'var(--accent)' }}
                >
                  <ExternalLink size={13} />
                  {t('nas.history.openEdit')}
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </motion.section>
  );
}
