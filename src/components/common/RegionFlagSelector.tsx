import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, ChevronDown, Globe, Search, X } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import {
  applyRegionFlag,
  findRegionByCode,
  parseLeadingFlag,
  searchRegions,
} from '../../utils/regionFlags';

interface RegionFlagSelectorProps {
  /** Current draft node name (may already contain a leading regional-indicator flag). */
  nodeName: string;
  /** Invoked ONLY when the user explicitly chooses a region or clears the flag. */
  onChangeName: (nextName: string) => void;
}

/**
 * Searchable country/region flag prefix picker for client proxy node names.
 *
 * - Adds, replaces, or clears a deterministic Unicode regional-indicator emoji
 *   prefix directly on `name` (never invents extra YAML keys).
 * - Always displays a crisp ISO 3166-1 alpha-2 code badge alongside the flag
 *   emoji so Windows systems without color flag glyphs stay readable.
 */
export function RegionFlagSelector({ nodeName, onChangeName }: RegionFlagSelectorProps) {
  const { t, i18n } = useTranslation();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const containerRef = useRef<HTMLDivElement>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);

  const isZh = (i18n.language || '').toLowerCase().startsWith('zh');
  const parsed = useMemo(() => parseLeadingFlag(nodeName), [nodeName]);
  const activeRegion = useMemo(() => findRegionByCode(parsed.code), [parsed.code]);
  const results = useMemo(() => searchRegions(query), [query]);

  useEffect(() => {
    if (!open) return;
    searchInputRef.current?.focus();

    const handlePointerDown = (event: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.stopPropagation();
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  const handleSelect = (isoCode: string | null) => {
    onChangeName(applyRegionFlag(nodeName, isoCode));
    setOpen(false);
    setQuery('');
  };

  const activeLabel = activeRegion
    ? isZh
      ? `${activeRegion.zh} · ${activeRegion.en}`
      : `${activeRegion.en} · ${activeRegion.zh}`
    : parsed.code
      ? parsed.code
      : t('proxy.regionFlag.none');

  return (
    <div ref={containerRef} className="mb-4 relative">
      <div className="flex items-center justify-between gap-2 mb-1">
        <label
          className="block text-sm font-medium"
          style={{ color: 'var(--text-primary)' }}
        >
          {t('proxy.regionFlag.label')}
        </label>
        {parsed.code && (
          <button
            type="button"
            onClick={() => handleSelect(null)}
            className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs hover:opacity-85"
            style={{
              backgroundColor: 'var(--bg-tertiary)',
              color: 'var(--text-secondary)',
            }}
          >
            <X size={12} />
            {t('proxy.regionFlag.clear')}
          </button>
        )}
      </div>

      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
        aria-haspopup="listbox"
        className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-md border text-sm text-left"
        style={{
          backgroundColor: 'var(--bg-secondary)',
          borderColor: 'var(--border-color)',
          color: 'var(--text-primary)',
        }}
      >
        <span className="flex items-center gap-2 min-w-0">
          {parsed.code && parsed.flag ? (
            <>
              <span aria-hidden="true" className="text-base leading-none shrink-0">
                {parsed.flag}
              </span>
              <span
                className="px-1.5 py-0.5 rounded text-[11px] font-mono font-semibold shrink-0"
                style={{
                  backgroundColor: 'var(--bg-tertiary)',
                  color: 'var(--text-primary)',
                }}
              >
                {parsed.code}
              </span>
              <span className="truncate">{activeLabel}</span>
            </>
          ) : (
            <>
              <Globe size={15} className="shrink-0" style={{ color: 'var(--text-secondary)' }} />
              <span style={{ color: 'var(--text-secondary)' }}>{t('proxy.regionFlag.none')}</span>
            </>
          )}
        </span>
        <ChevronDown
          size={16}
          className="shrink-0"
          style={{ color: 'var(--text-secondary)' }}
        />
      </button>

      {/* Live node-name preview (with readable ISO badge for Windows clarity) */}
      <div
        className="mt-1.5 flex items-center gap-2 text-xs flex-wrap"
        style={{ color: 'var(--text-secondary)' }}
      >
        <span>{t('proxy.regionFlag.preview')}:</span>
        <code
          className="px-2 py-0.5 rounded font-mono text-xs break-all"
          style={{
            backgroundColor: 'var(--bg-tertiary)',
            color: 'var(--text-primary)',
          }}
        >
          {nodeName.trim() || t('proxy.regionFlag.emptyPreview')}
        </code>
        {parsed.code && (
          <span
            className="px-1.5 py-0.5 rounded text-[11px] font-mono"
            style={{
              backgroundColor: 'var(--bg-secondary)',
              border: '1px solid var(--border-color)',
              color: 'var(--text-secondary)',
            }}
            title={t('proxy.regionFlag.isoBadgeTitle')}
          >
            ISO: {parsed.code}
          </span>
        )}
      </div>

      <p className="text-xs mt-1 leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
        {t('proxy.regionFlag.description')}
      </p>

      {/* Searchable dropdown */}
      {open && (
        <div
          className="absolute left-0 right-0 mt-1 z-30 rounded-lg border shadow-lg overflow-hidden"
          style={{
            backgroundColor: 'var(--bg-primary)',
            borderColor: 'var(--border-color)',
          }}
        >
          <div
            className="flex items-center gap-2 px-3 py-2 border-b"
            style={{ borderColor: 'var(--border-color)' }}
          >
            <Search size={14} className="shrink-0" style={{ color: 'var(--text-secondary)' }} />
            <input
              ref={searchInputRef}
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t('proxy.regionFlag.searchPlaceholder')}
              className="w-full bg-transparent text-sm outline-none"
              style={{ color: 'var(--text-primary)' }}
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                className="p-0.5 rounded"
                style={{ color: 'var(--text-secondary)' }}
                aria-label={t('proxy.regionFlag.clearSearch')}
              >
                <X size={13} />
              </button>
            )}
          </div>

          <div role="listbox" className="max-h-56 overflow-y-auto py-1">
            {/* Explicit No-Flag / Clear option */}
            <button
              type="button"
              role="option"
              aria-selected={parsed.code === null}
              onClick={() => handleSelect(null)}
              className="w-full flex items-center justify-between gap-2 px-3 py-2 text-sm text-left hover:opacity-90"
              style={{
                backgroundColor:
                  parsed.code === null ? 'var(--bg-tertiary)' : 'transparent',
                color: 'var(--text-primary)',
              }}
            >
              <span className="flex items-center gap-2 min-w-0">
                <Globe size={15} className="shrink-0" style={{ color: 'var(--text-secondary)' }} />
                <span>{t('proxy.regionFlag.noneOption')}</span>
              </span>
              {parsed.code === null && <Check size={14} style={{ color: 'var(--accent)' }} />}
            </button>

            {results.length === 0 ? (
              <p
                className="px-3 py-4 text-xs text-center"
                style={{ color: 'var(--text-secondary)' }}
              >
                {t('proxy.regionFlag.noResults')}
              </p>
            ) : (
              results.map((region) => {
                const selected = parsed.code === region.code;
                return (
                  <button
                    key={region.code}
                    type="button"
                    role="option"
                    aria-selected={selected}
                    onClick={() => handleSelect(region.code)}
                    className="w-full flex items-center justify-between gap-2 px-3 py-1.5 text-sm text-left hover:opacity-90"
                    style={{
                      backgroundColor: selected ? 'var(--bg-tertiary)' : 'transparent',
                      color: 'var(--text-primary)',
                    }}
                  >
                    <span className="flex items-center gap-2 min-w-0">
                      <span aria-hidden="true" className="text-base leading-none shrink-0 w-5 text-center">
                        {region.flag}
                      </span>
                      <span
                        className="px-1.5 py-0.5 rounded text-[11px] font-mono font-semibold shrink-0"
                        style={{
                          backgroundColor: 'var(--bg-secondary)',
                          border: '1px solid var(--border-color)',
                          color: 'var(--text-primary)',
                        }}
                      >
                        {region.code}
                      </span>
                      <span className="truncate">
                        {isZh ? region.zh : region.en}
                      </span>
                      <span
                        className="text-xs truncate"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        {isZh ? region.en : region.zh}
                      </span>
                    </span>
                    {selected && (
                      <Check size={14} className="shrink-0" style={{ color: 'var(--accent)' }} />
                    )}
                  </button>
                );
              })
            )}
          </div>
        </div>
      )}
    </div>
  );
}
