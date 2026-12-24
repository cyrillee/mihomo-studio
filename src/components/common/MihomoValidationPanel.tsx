import { useEffect, useState } from 'react';
import { motion } from 'motion/react';
import {
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  Loader2,
  ShieldAlert,
  ShieldCheck,
  X,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';
import * as anim from '../../animation/tokens';
import {
  fetchMihomoVersion,
  formatDurationSeconds,
  formatMihomoVersion,
  validateWithMihomo,
} from '../../api/mihomo';
import type { ValidateOutcome } from '../../api/mihomo';

export type KernelValidateState =
  | { phase: 'idle' }
  | { phase: 'running' }
  | { phase: 'done'; outcome: ValidateOutcome; validatedConfig: string };

export function useMihomoKernelValidation(enabled: boolean) {
  const [version, setVersion] = useState<string | null>(null);
  const [state, setState] = useState<KernelValidateState>({ phase: 'idle' });

  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    void fetchMihomoVersion().then((v) => {
      if (!cancelled) setVersion(v);
    });
    return () => {
      cancelled = true;
    };
  }, [enabled]);

  const run = async (config: string) => {
    if (!enabled || state.phase === 'running') return;
    setState({ phase: 'running' });
    const outcome = await validateWithMihomo(config);
    setState({ phase: 'done', outcome, validatedConfig: config });
    // Refresh version if we did not have it yet and validation succeeded.
    if (outcome.kind === 'ok' && !version) {
      void fetchMihomoVersion().then((v) => {
        if (v) setVersion(v);
      });
    }
  };

  const reset = () => setState({ phase: 'idle' });

  return { version, state, run, reset };
}

export function MihomoValidateButton({
  version,
  running,
  disabled,
  onClick,
}: {
  version: string | null;
  running: boolean;
  disabled?: boolean;
  onClick: () => void;
}) {
  const { t } = useTranslation();
  const shortVersion = version ? formatMihomoVersion(version) : null;
  const title = version
    ? t('editor.validate.titleWithVersion', { version })
    : t('editor.validate.title');

  return (
    <motion.button
      type="button"
      onClick={onClick}
      disabled={running || disabled}
      className="flex items-center gap-2 px-3 py-1.5 rounded text-sm font-medium disabled:opacity-50"
      style={{
        backgroundColor: 'var(--bg-tertiary)',
        color: 'var(--text-primary)',
      }}
      whileHover={running || disabled ? undefined : { scale: 1.04, opacity: 0.9 }}
      whileTap={running || disabled ? undefined : { scale: 0.96 }}
      transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
      title={title}
    >
      {running ? <Loader2 size={16} className="animate-spin" /> : <ShieldCheck size={16} />}
      <span>{running ? t('editor.validate.running') : t('editor.validate.button')}</span>
      {shortVersion && (
        <span
          className="px-1.5 py-0.5 rounded text-[11px] font-mono"
          style={{
            backgroundColor: 'var(--bg-primary)',
            color: 'var(--text-secondary)',
          }}
        >
          {shortVersion}
        </span>
      )}
    </motion.button>
  );
}

export function MihomoValidationPanel({
  state,
  currentConfig,
  version,
  onDismiss,
}: {
  state: KernelValidateState;
  currentConfig: string;
  version: string | null;
  onDismiss: () => void;
}) {
  const { t } = useTranslation();
  const [showRaw, setShowRaw] = useState(false);

  if (state.phase === 'idle') return null;

  if (state.phase === 'running') {
    return (
      <div
        className="px-4 py-2.5 border-b flex items-center justify-between gap-3 text-xs"
        style={{
          backgroundColor: 'var(--bg-primary)',
          borderColor: 'var(--border-color)',
          color: 'var(--text-secondary)',
        }}
        role="status"
      >
        <div className="flex items-center gap-2">
          <Loader2 size={14} className="animate-spin shrink-0" />
          <span className="font-medium" style={{ color: 'var(--text-primary)' }}>
            {t('editor.validate.kernelBadge')}
          </span>
          <span>{t('editor.validate.runningDetail')}</span>
          {version && <span className="font-mono opacity-80">({formatMihomoVersion(version)})</span>}
        </div>
      </div>
    );
  }

  const { outcome, validatedConfig } = state;
  const stale = validatedConfig !== currentConfig;
  const shortVersion = version ? formatMihomoVersion(version) : null;

  if (outcome.kind === 'unavailable') {
    return (
      <div
        className="px-4 py-2.5 border-b flex items-start justify-between gap-3 text-xs"
        style={{
          backgroundColor: 'rgba(245, 158, 11, 0.1)',
          borderColor: 'var(--border-color)',
        }}
        role="status"
      >
        <div className="flex items-start gap-2 min-w-0">
          <AlertTriangle size={14} className="shrink-0 mt-0.5" style={{ color: '#d97706' }} />
          <div className="min-w-0">
            <p className="font-medium" style={{ color: '#d97706' }}>
              {t('editor.validate.unavailable')}
            </p>
            <p className="mt-0.5" style={{ color: 'var(--text-secondary)' }}>
              {t('editor.validate.frontendOnlyNote')} ({outcome.reason})
            </p>
          </div>
        </div>
        <button
          type="button"
          onClick={onDismiss}
          className="p-1 rounded shrink-0"
          style={{ color: 'var(--text-secondary)' }}
          aria-label={t('common.cancel')}
        >
          <X size={14} />
        </button>
      </div>
    );
  }

  if (outcome.kind === 'error') {
    return (
      <div
        className="px-4 py-2.5 border-b flex items-start justify-between gap-3 text-xs"
        style={{
          backgroundColor: 'rgba(245, 158, 11, 0.1)',
          borderColor: 'var(--border-color)',
        }}
        role="alert"
      >
        <div className="flex items-start gap-2 min-w-0">
          <AlertTriangle size={14} className="shrink-0 mt-0.5" style={{ color: '#d97706' }} />
          <div className="min-w-0">
            <p className="font-medium" style={{ color: '#d97706' }}>
              {t('editor.validate.error', { message: outcome.message })}
            </p>
          </div>
        </div>
        <button
          type="button"
          onClick={onDismiss}
          className="p-1 rounded shrink-0"
          style={{ color: 'var(--text-secondary)' }}
          aria-label={t('common.cancel')}
        >
          <X size={14} />
        </button>
      </div>
    );
  }

  const { result } = outcome;
  const rawCombined = [result.stderr.trim(), result.stdout.trim()].filter(Boolean).join('\n');

  if (result.valid) {
    return (
      <div
        className="px-4 py-2.5 border-b flex items-center justify-between gap-3 text-xs"
        style={{
          backgroundColor: 'rgba(22, 163, 74, 0.1)',
          borderColor: 'var(--border-color)',
        }}
        role="status"
      >
        <div className="flex items-center gap-2 flex-wrap min-w-0">
          <ShieldCheck size={15} className="shrink-0" style={{ color: '#16a34a' }} />
          <span
            className="px-1.5 py-0.5 rounded font-semibold"
            style={{ backgroundColor: 'rgba(22, 163, 74, 0.18)', color: '#16a34a' }}
          >
            {t('editor.validate.kernelBadge')}
          </span>
          <span className="font-medium" style={{ color: '#16a34a' }}>
            {t('editor.validate.valid', { s: formatDurationSeconds(result.durationMs) })}
          </span>
          {shortVersion && (
            <span className="font-mono" style={{ color: 'var(--text-secondary)' }} title={version ?? ''}>
              {shortVersion}
            </span>
          )}
          {stale && (
            <span style={{ color: '#d97706' }}>· {t('editor.validate.stale')}</span>
          )}
        </div>
        <button
          type="button"
          onClick={onDismiss}
          className="p-1 rounded shrink-0"
          style={{ color: 'var(--text-secondary)' }}
          aria-label={t('common.cancel')}
        >
          <X size={14} />
        </button>
      </div>
    );
  }

  return (
    <div
      className="px-4 py-3 border-b text-xs space-y-2 max-h-56 overflow-y-auto"
      style={{
        backgroundColor: 'rgba(239, 68, 68, 0.08)',
        borderColor: 'var(--border-color)',
      }}
      role="alert"
    >
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-center gap-2 flex-wrap min-w-0">
          <ShieldAlert size={15} className="shrink-0" style={{ color: '#ef4444' }} />
          <span
            className="px-1.5 py-0.5 rounded font-semibold"
            style={{ backgroundColor: 'rgba(239, 68, 68, 0.16)', color: '#ef4444' }}
          >
            {t('editor.validate.kernelBadge')}
          </span>
          <span className="font-semibold" style={{ color: '#ef4444' }}>
            {t('editor.validate.invalid', { count: result.diagnostics.length || 1 })}
          </span>
          <span style={{ color: 'var(--text-secondary)' }}>
            · exit {result.exitCode} · {formatDurationSeconds(result.durationMs)}s
          </span>
          {shortVersion && (
            <span className="font-mono" style={{ color: 'var(--text-secondary)' }} title={version ?? ''}>
              · {shortVersion}
            </span>
          )}
          {stale && (
            <span style={{ color: '#d97706' }}>· {t('editor.validate.stale')}</span>
          )}
        </div>
        <button
          type="button"
          onClick={onDismiss}
          className="p-1 rounded shrink-0"
          style={{ color: 'var(--text-secondary)' }}
          aria-label={t('common.cancel')}
        >
          <X size={14} />
        </button>
      </div>

      {result.diagnostics.length > 0 && (
        <ul className="space-y-1 pl-1">
          {result.diagnostics.map((d, idx) => (
            <li
              key={`${d.line ?? 0}-${idx}`}
              className="flex items-start gap-2 font-mono break-words"
              style={{ color: 'var(--text-primary)' }}
            >
              <span
                className="shrink-0 px-1 rounded text-[11px]"
                style={{
                  backgroundColor:
                    d.severity === 'warning' ? 'rgba(245, 158, 11, 0.18)' : 'rgba(239, 68, 68, 0.18)',
                  color: d.severity === 'warning' ? '#d97706' : '#ef4444',
                }}
              >
                {d.line ? `L${d.line}` : d.severity.toUpperCase()}
              </span>
              <span className="min-w-0 flex-1">{d.message}</span>
            </li>
          ))}
        </ul>
      )}

      {rawCombined && (
        <div>
          <button
            type="button"
            onClick={() => setShowRaw((v) => !v)}
            className="inline-flex items-center gap-1 font-medium"
            style={{ color: 'var(--text-secondary)' }}
          >
            {showRaw ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
            {showRaw ? t('editor.validate.hideOutput') : t('editor.validate.showOutput')}
          </button>
          {showRaw && (
            <pre
              className="mt-1.5 p-2 rounded border font-mono text-[11px] whitespace-pre-wrap break-all overflow-x-auto"
              style={{
                backgroundColor: 'var(--bg-primary)',
                borderColor: 'var(--border-color)',
                color: 'var(--text-secondary)',
              }}
            >
              {rawCombined}
            </pre>
          )}
        </div>
      )}
    </div>
  );
}
