import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  Eye,
  EyeOff,
  Loader2,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  UploadCloud,
  X,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';
import {
  fetchLocalSubContent,
  fetchLocalSubStatus,
  publishLocalSub,
  revokeLocalSub,
  rotateLocalSub,
} from '../../api/localSub';
import type { LocalPublishOutcome, LocalSubStatus } from '../../api/localSub';
import { formatDurationSeconds, formatMihomoVersion } from '../../api/mihomo';
import { MihomoYAMLImporter } from '../../core/importers';
import type { MihomoIR } from '../../core/ir';
import { useIRStore } from '../../store/irStore';
import { useCloudStore } from '../../store/cloudStore';
import { ConfirmDialog } from './ConfirmDialog';

interface LocalPublishModalProps {
  isOpen: boolean;
  onClose: () => void;
  currentConfig: string;
  kernelVersion: string | null;
  onStatusChange?: (status: LocalSubStatus | null) => void;
}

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

export function LocalPublishModal({
  isOpen,
  onClose,
  currentConfig,
  kernelVersion,
  onStatusChange,
}: LocalPublishModalProps) {
  const { t } = useTranslation();
  const importIR = useIRStore((state) => state.importIR);
  const currentName = useCloudStore((state) => state.currentName);
  const setLocalName = useCloudStore((state) => state.setLocalName);
  const markLocalSynced = useCloudStore((state) => state.markLocalSynced);

  const [status, setStatus] = useState<LocalSubStatus | null>(null);
  const [loadingStatus, setLoadingStatus] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [loadingPublished, setLoadingPublished] = useState(false);
  const [pendingLoad, setPendingLoad] = useState<{
    ir: MihomoIR;
    name: string;
    revision: number;
    warnings?: string[];
  } | null>(null);
  const [loadFeedback, setLoadFeedback] = useState<{
    revision: number;
    warnings?: string[];
  } | null>(null);
  const [mutating, setMutating] = useState<'rotate' | 'revoke' | null>(null);
  const [confirmAction, setConfirmAction] = useState<'rotate' | 'revoke' | null>(null);
  const [outcome, setOutcome] = useState<LocalPublishOutcome | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [revealUrl, setRevealUrl] = useState(false);
  const [showRawOutput, setShowRawOutput] = useState(false);

  useEffect(() => {
    if (!isOpen) return;
    let cancelled = false;
    setLoadingStatus(true);
    setActionError(null);
    setConfirmAction(null);
    setPendingLoad(null);
    setLoadFeedback(null);
    void fetchLocalSubStatus().then((next) => {
      if (cancelled) return;
      setStatus(next);
      onStatusChange?.(next);
      setLoadingStatus(false);
    });
    return () => {
      cancelled = true;
    };
  }, [isOpen, onStatusChange]);

  if (!isOpen) return null;

  const handlePublish = async () => {
    if (publishing) return;
    setPublishing(true);
    setOutcome(null);
    setActionError(null);
    setLoadFeedback(null);
    setConfirmAction(null);
    setShowRawOutput(false);

    const res = await publishLocalSub(currentConfig, currentName);
    setOutcome(res);
    if (res.kind === 'published') {
      setStatus(res.subscription);
      markLocalSynced(res.subscription.name ?? currentName);
      onStatusChange?.(res.subscription);
    }
    setPublishing(false);
  };

  const handleLoadPublished = async () => {
    if (loadingPublished) return;
    setLoadingPublished(true);
    setActionError(null);
    setLoadFeedback(null);
    setConfirmAction(null);
    try {
      const content = await fetchLocalSubContent();
      const importer = new MihomoYAMLImporter();
      const parsed = await importer.import(content.config);
      if (!parsed.success || !parsed.ir) {
        setActionError(
          t('nas.publish.loadParseFailed', {
            message: parsed.errors?.join(', ') || t('nas.publish.actionFailed'),
          }),
        );
        return;
      }
      const nextPayload = {
        ir: parsed.ir,
        name: content.name ?? '',
        revision: content.revision,
        warnings: parsed.warnings,
      };
      const hasDifferentDraft =
        currentConfig.trim().length > 0 && currentConfig.trim() !== content.config.trim();
      if (hasDifferentDraft) {
        setPendingLoad(nextPayload);
      } else {
        importIR(nextPayload.ir);
        markLocalSynced(nextPayload.name);
        setLoadFeedback({ revision: nextPayload.revision, warnings: nextPayload.warnings });
      }
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('nas.publish.actionFailed'));
    } finally {
      setLoadingPublished(false);
    }
  };

  const handleConfirmLoad = () => {
    if (!pendingLoad) return;
    importIR(pendingLoad.ir);
    markLocalSynced(pendingLoad.name);
    setLoadFeedback({ revision: pendingLoad.revision, warnings: pendingLoad.warnings });
    setPendingLoad(null);
  };

  const handleRotate = async () => {
    setMutating('rotate');
    setActionError(null);
    try {
      const next = await rotateLocalSub();
      setStatus(next);
      onStatusChange?.(next);
      setConfirmAction(null);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('nas.publish.actionFailed'));
    } finally {
      setMutating(null);
    }
  };

  const handleRevoke = async () => {
    setMutating('revoke');
    setActionError(null);
    try {
      const next = await revokeLocalSub();
      setStatus(next);
      onStatusChange?.(next);
      setConfirmAction(null);
      setRevealUrl(false);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('nas.publish.actionFailed'));
    } finally {
      setMutating(null);
    }
  };

  const handleCopyUrl = async () => {
    if (!status?.url) return;
    try {
      await navigator.clipboard.writeText(status.url);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  };

  const maskedUrl = status?.url
    ? status.url.replace(/\/sub\/[^/?#]+$/, '/sub/••••••••••••••••••••••••••••••••')
    : '';

  const shortVersion = kernelVersion ? formatMihomoVersion(kernelVersion) : null;

  return (
    <>
      {createPortal(
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4">
          <div
            className="w-full max-w-xl max-h-[90vh] rounded-xl border shadow-xl overflow-hidden flex flex-col"
            style={{
              backgroundColor: 'var(--bg-primary)',
              borderColor: 'var(--border-color)',
            }}
            role="dialog"
            aria-modal="true"
            aria-labelledby="nas-publish-title"
          >
            {/* Header */}
            <div
              className="flex items-center justify-between px-5 py-4 border-b shrink-0"
              style={{ borderColor: 'var(--border-color)' }}
            >
              <div className="flex items-center gap-2 min-w-0">
                <UploadCloud size={20} style={{ color: 'var(--accent)' }} />
                <h2
                  id="nas-publish-title"
                  className="text-lg font-semibold truncate"
                  style={{ color: 'var(--text-primary)' }}
                >
                  {t('nas.publish.title')}
                </h2>
                {shortVersion && (
                  <span
                    className="px-1.5 py-0.5 rounded text-xs font-mono shrink-0"
                    style={{
                      backgroundColor: 'var(--bg-tertiary)',
                      color: 'var(--text-secondary)',
                    }}
                  >
                    mihomo {shortVersion}
                  </span>
                )}
              </div>
              <button
                type="button"
                onClick={onClose}
                className="p-1.5 rounded"
                style={{ color: 'var(--text-secondary)' }}
                aria-label={t('common.cancel')}
              >
                <X size={18} />
              </button>
            </div>

            {/* Body */}
            <div className="p-5 overflow-y-auto flex-1 space-y-4 text-sm">
              <p className="text-xs leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
                {t('nas.publish.intro')}
              </p>

              {/* Optional metadata-only snapshot name (never added to YAML) */}
              <div className="space-y-1">
                <label
                  htmlFor="nas-publish-config-name"
                  className="block text-xs font-medium"
                  style={{ color: 'var(--text-primary)' }}
                >
                  {t('nas.publish.configNameLabel')}
                </label>
                <input
                  id="nas-publish-config-name"
                  type="text"
                  maxLength={80}
                  value={currentName}
                  onChange={(e) => setLocalName(e.target.value)}
                  placeholder={t('nas.title.placeholder')}
                  className="w-full px-3 py-1.5 rounded-md border text-xs"
                  style={{
                    backgroundColor: 'var(--bg-secondary)',
                    borderColor: 'var(--border-color)',
                    color: 'var(--text-primary)',
                  }}
                />
                <p className="text-[11px]" style={{ color: 'var(--text-secondary)' }}>
                  {t('nas.publish.configNameHint')}
                </p>
              </div>

              {/* Primary explicit publish action */}
              <div className="space-y-1.5">
                <div className="flex items-center gap-3 flex-wrap">
                  <button
                    type="button"
                    onClick={() => void handlePublish()}
                    disabled={publishing || !currentConfig.trim()}
                    className="flex items-center gap-2 px-4 py-2 rounded-md text-sm font-medium text-white disabled:opacity-50"
                    style={{ backgroundColor: 'var(--accent)' }}
                  >
                    {publishing ? (
                      <Loader2 size={16} className="animate-spin" />
                    ) : (
                      <UploadCloud size={16} />
                    )}
                    {publishing ? t('nas.publish.publishing') : t('nas.publish.publishNow')}
                  </button>
                  <span className="text-xs" style={{ color: 'var(--text-secondary)' }}>
                    {t('nas.publish.revalidateHint')}
                  </span>
                </div>
                <p className="text-[11px] leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
                  {t('nas.publish.scopeNote')}
                </p>
              </div>

              {/* Publish outcome feedback */}
              {outcome && outcome.kind === 'published' && (
                <div
                  className="p-3 rounded-lg border text-xs flex items-start gap-2"
                  style={{
                    backgroundColor: 'rgba(22, 163, 74, 0.1)',
                    borderColor: 'rgba(22, 163, 74, 0.35)',
                    color: '#16a34a',
                  }}
                  role="status"
                >
                  <ShieldCheck size={15} className="shrink-0 mt-0.5" />
                  <div>
                    <p className="font-semibold">
                      {t('nas.publish.success', {
                        rev: outcome.subscription.revision,
                        s: formatDurationSeconds(outcome.validation.durationMs),
                      })}
                    </p>
                    <p className="mt-0.5" style={{ color: 'var(--text-secondary)' }}>
                      {t('nas.publish.successNote')}
                    </p>
                  </div>
                </div>
              )}

              {outcome && outcome.kind === 'validation_failed' && (
                <div
                  className="p-3 rounded-lg border text-xs space-y-2"
                  style={{
                    backgroundColor: 'rgba(239, 68, 68, 0.08)',
                    borderColor: 'rgba(239, 68, 68, 0.35)',
                  }}
                  role="alert"
                >
                  <div className="flex items-start gap-2">
                    <ShieldAlert size={15} className="shrink-0 mt-0.5" style={{ color: '#ef4444' }} />
                    <div>
                      <p className="font-semibold" style={{ color: '#ef4444' }}>
                        {t('nas.publish.validationFailed')}
                      </p>
                      <p className="mt-0.5" style={{ color: 'var(--text-secondary)' }}>
                        {outcome.preservedPrevious
                          ? t('nas.publish.preservedNote')
                          : t('nas.publish.nothingPublishedYet')}
                      </p>
                    </div>
                  </div>
                  {outcome.validation.diagnostics.length > 0 && (
                    <ul className="space-y-1 pl-1">
                      {outcome.validation.diagnostics.map((d, idx) => (
                        <li
                          key={`${d.line ?? 0}-${idx}`}
                          className="flex items-start gap-2 font-mono break-words"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          <span
                            className="shrink-0 px-1 rounded text-[11px]"
                            style={{ backgroundColor: 'rgba(239, 68, 68, 0.16)', color: '#ef4444' }}
                          >
                            {d.line ? `L${d.line}` : 'ERROR'}
                          </span>
                          <span className="min-w-0 flex-1">{d.message}</span>
                        </li>
                      ))}
                    </ul>
                  )}
                  {(outcome.validation.stderr.trim() || outcome.validation.stdout.trim()) && (
                    <div>
                      <button
                        type="button"
                        onClick={() => setShowRawOutput((v) => !v)}
                        className="inline-flex items-center gap-1 font-medium"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        {showRawOutput ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
                        {showRawOutput
                          ? t('editor.validate.hideOutput')
                          : t('editor.validate.showOutput')}
                      </button>
                      {showRawOutput && (
                        <pre
                          className="mt-1.5 p-2 rounded border font-mono text-[11px] whitespace-pre-wrap break-all max-h-40 overflow-y-auto"
                          style={{
                            backgroundColor: 'var(--bg-secondary)',
                            borderColor: 'var(--border-color)',
                            color: 'var(--text-secondary)',
                          }}
                        >
                          {[outcome.validation.stderr.trim(), outcome.validation.stdout.trim()]
                            .filter(Boolean)
                            .join('\n')}
                        </pre>
                      )}
                    </div>
                  )}
                </div>
              )}

              {outcome && outcome.kind === 'error' && (
                <div
                  className="p-3 rounded-lg border text-xs flex items-start gap-2"
                  style={{
                    backgroundColor: 'rgba(245, 158, 11, 0.1)',
                    borderColor: 'rgba(245, 158, 11, 0.35)',
                    color: '#d97706',
                  }}
                  role="alert"
                >
                  <AlertTriangle size={15} className="shrink-0 mt-0.5" />
                  <span>{t('nas.publish.error', { message: outcome.message })}</span>
                </div>
              )}

              {loadFeedback && (
                <div
                  className="p-3 rounded-lg border text-xs space-y-1"
                  style={{
                    backgroundColor: 'rgba(22, 163, 74, 0.1)',
                    borderColor: 'rgba(22, 163, 74, 0.35)',
                    color: '#16a34a',
                  }}
                  role="status"
                >
                  <div className="flex items-start gap-2">
                    <Check size={15} className="shrink-0 mt-0.5" />
                    <span className="font-semibold">
                      {t('nas.publish.loadSuccess', { rev: loadFeedback.revision })}
                    </span>
                  </div>
                  {loadFeedback.warnings && loadFeedback.warnings.length > 0 && (
                    <ul className="list-disc pl-6 space-y-0.5" style={{ color: 'var(--text-secondary)' }}>
                      {loadFeedback.warnings.map((w, idx) => (
                        <li key={idx}>{w}</li>
                      ))}
                    </ul>
                  )}
                </div>
              )}

              {actionError && (
                <div
                  className="p-3 rounded-lg border text-xs flex items-start gap-2"
                  style={{
                    backgroundColor: 'rgba(239, 68, 68, 0.08)',
                    borderColor: 'rgba(239, 68, 68, 0.35)',
                    color: '#ef4444',
                  }}
                  role="alert"
                >
                  <AlertTriangle size={15} className="shrink-0 mt-0.5" />
                  <span>{actionError}</span>
                </div>
              )}

              {/* Published subscription state card */}
              <div
                className="p-4 rounded-lg border space-y-3"
                style={{
                  backgroundColor: 'var(--bg-secondary)',
                  borderColor: 'var(--border-color)',
                }}
              >
                <div className="flex items-center justify-between gap-2 flex-wrap">
                  <h3 className="text-sm font-semibold" style={{ color: 'var(--text-primary)' }}>
                    {t('nas.publish.currentTitle')}
                  </h3>
                  {loadingStatus ? (
                    <Loader2 size={14} className="animate-spin" style={{ color: 'var(--text-secondary)' }} />
                  ) : status?.active ? (
                    <span
                      className="px-2 py-0.5 rounded-full text-xs font-medium"
                      style={{ backgroundColor: 'rgba(22, 163, 74, 0.16)', color: '#16a34a' }}
                    >
                      {t('nas.publish.statusActive')}
                    </span>
                  ) : status?.published ? (
                    <span
                      className="px-2 py-0.5 rounded-full text-xs font-medium"
                      style={{ backgroundColor: 'rgba(245, 158, 11, 0.16)', color: '#d97706' }}
                    >
                      {t('nas.publish.statusRevoked')}
                    </span>
                  ) : (
                    <span
                      className="px-2 py-0.5 rounded-full text-xs font-medium"
                      style={{ backgroundColor: 'var(--bg-tertiary)', color: 'var(--text-secondary)' }}
                    >
                      {t('nas.publish.statusNone')}
                    </span>
                  )}
                </div>

                {status?.published ? (
                  <>
                    <div
                      className="grid grid-cols-2 gap-2 text-xs"
                      style={{ color: 'var(--text-secondary)' }}
                    >
                      {status.name && (
                        <div className="col-span-2">
                          <span>{t('nas.publish.configNameShort')}: </span>
                          <span className="font-medium" style={{ color: 'var(--text-primary)' }}>
                            {status.name}
                          </span>
                        </div>
                      )}
                      <div>
                        <span>{t('nas.publish.revision')}: </span>
                        <span className="font-mono" style={{ color: 'var(--text-primary)' }}>
                          #{status.revision}
                        </span>
                      </div>
                      <div>
                        <span>{t('nas.publish.size')}: </span>
                        <span className="font-mono" style={{ color: 'var(--text-primary)' }}>
                          {formatBytes(status.sizeBytes)}
                        </span>
                      </div>
                      <div className="col-span-2">
                        <span>{t('nas.publish.updatedAt')}: </span>
                        <span style={{ color: 'var(--text-primary)' }}>
                          {formatTimestamp(status.updatedAt)}
                        </span>
                      </div>
                      {status.sha256 && (
                        <div className="col-span-2">
                          <span>SHA-256: </span>
                          <span className="font-mono" style={{ color: 'var(--text-primary)' }}>
                            {status.sha256.slice(0, 16)}…
                          </span>
                        </div>
                      )}
                    </div>

                    {/* Explicit authenticated load into visual editor (cross-browser editing) */}
                    <div
                      className="pt-2 border-t space-y-1.5"
                      style={{ borderColor: 'var(--border-color)' }}
                    >
                      <button
                        type="button"
                        onClick={() => void handleLoadPublished()}
                        disabled={loadingPublished || publishing}
                        className="flex items-center gap-1.5 px-3 py-1.5 rounded-md text-xs font-medium border disabled:opacity-50"
                        style={{
                          backgroundColor: 'var(--bg-primary)',
                          borderColor: 'var(--border-color)',
                          color: 'var(--text-primary)',
                        }}
                      >
                        {loadingPublished ? (
                          <Loader2 size={14} className="animate-spin" />
                        ) : (
                          <Download size={14} />
                        )}
                        {loadingPublished
                          ? t('nas.publish.loadingToEditor')
                          : t('nas.publish.loadToEditor')}
                      </button>
                      <p className="text-[11px]" style={{ color: 'var(--text-secondary)' }}>
                        {t('nas.publish.loadHint')}
                      </p>
                    </div>

                    {status.active && status.url ? (
                      <div className="space-y-2">
                        <label
                          className="block text-xs font-medium"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          {t('nas.publish.urlLabel')}
                        </label>
                        <div className="flex items-center gap-2">
                          <input
                            type="text"
                            readOnly
                            value={revealUrl ? status.url : maskedUrl}
                            className="flex-1 min-w-0 px-3 py-2 rounded-md border text-xs font-mono"
                            style={{
                              backgroundColor: 'var(--bg-primary)',
                              borderColor: 'var(--border-color)',
                              color: 'var(--text-primary)',
                            }}
                          />
                          <button
                            type="button"
                            onClick={() => setRevealUrl((v) => !v)}
                            className="p-2 rounded-md border shrink-0"
                            style={{
                              backgroundColor: 'var(--bg-primary)',
                              borderColor: 'var(--border-color)',
                              color: 'var(--text-secondary)',
                            }}
                            title={revealUrl ? t('nas.publish.hideUrl') : t('nas.publish.showUrl')}
                          >
                            {revealUrl ? <EyeOff size={15} /> : <Eye size={15} />}
                          </button>
                          <button
                            type="button"
                            onClick={() => void handleCopyUrl()}
                            className="flex items-center gap-1.5 px-3 py-2 rounded-md text-xs font-medium text-white shrink-0"
                            style={{ backgroundColor: 'var(--accent)' }}
                          >
                            {copied ? <Check size={14} /> : <Copy size={14} />}
                            {copied ? t('editor.copied') : t('common.copy')}
                          </button>
                        </div>
                        {!status.baseUrlConfigured && (
                          <p className="text-xs" style={{ color: '#d97706' }}>
                            {t('nas.publish.baseUrlMissingHint')}
                          </p>
                        )}
                        <p className="text-xs" style={{ color: 'var(--text-secondary)' }}>
                          {t('nas.publish.clientHint')}
                        </p>
                      </div>
                    ) : (
                      <p className="text-xs" style={{ color: 'var(--text-secondary)' }}>
                        {t('nas.publish.revokedHint')}
                      </p>
                    )}

                    {/* Rotate / Revoke actions with inline confirmation */}
                    <div
                      className="pt-2 border-t flex items-center justify-between gap-2 flex-wrap"
                      style={{ borderColor: 'var(--border-color)' }}
                    >
                      {confirmAction ? (
                        <div className="flex items-center justify-between gap-2 w-full flex-wrap">
                          <span className="text-xs" style={{ color: '#d97706' }}>
                            {confirmAction === 'rotate'
                              ? t('nas.publish.confirmRotate')
                              : t('nas.publish.confirmRevoke')}
                          </span>
                          <div className="flex items-center gap-2">
                            <button
                              type="button"
                              onClick={() => setConfirmAction(null)}
                              className="px-2.5 py-1 rounded text-xs"
                              style={{
                                backgroundColor: 'var(--bg-tertiary)',
                                color: 'var(--text-primary)',
                              }}
                            >
                              {t('common.cancel')}
                            </button>
                            <button
                              type="button"
                              disabled={mutating !== null}
                              onClick={() =>
                                void (confirmAction === 'rotate' ? handleRotate() : handleRevoke())
                              }
                              className="px-2.5 py-1 rounded text-xs font-medium text-white disabled:opacity-50"
                              style={{
                                backgroundColor: confirmAction === 'revoke' ? '#dc2626' : '#d97706',
                              }}
                            >
                              {t('common.confirm')}
                            </button>
                          </div>
                        </div>
                      ) : (
                        <>
                          <button
                            type="button"
                            onClick={() => setConfirmAction('rotate')}
                            disabled={mutating !== null}
                            className="flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-medium"
                            style={{
                              backgroundColor: 'var(--bg-tertiary)',
                              color: 'var(--text-primary)',
                            }}
                          >
                            <RefreshCw size={13} />
                            {status.active ? t('nas.publish.rotate') : t('nas.publish.reenable')}
                          </button>
                          {status.active && (
                            <button
                              type="button"
                              onClick={() => setConfirmAction('revoke')}
                              disabled={mutating !== null}
                              className="flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-medium"
                              style={{
                                backgroundColor: 'rgba(239, 68, 68, 0.12)',
                                color: '#ef4444',
                              }}
                            >
                              <Trash2 size={13} />
                              {t('nas.publish.revoke')}
                            </button>
                          )}
                        </>
                      )}
                    </div>
                  </>
                ) : (
                  <p className="text-xs" style={{ color: 'var(--text-secondary)' }}>
                    {t('nas.publish.emptyHint')}
                  </p>
                )}
              </div>
            </div>
          </div>
        </div>,
        document.body,
      )}
      <ConfirmDialog
        isOpen={pendingLoad !== null}
        title={t('nas.publish.loadConfirmTitle')}
        message={t('nas.publish.loadConfirmMessage', { rev: pendingLoad?.revision ?? 0 })}
        confirmLabel={t('nas.publish.loadConfirmButton')}
        onConfirm={handleConfirmLoad}
        onCancel={() => setPendingLoad(null)}
      />
    </>
  );
}
