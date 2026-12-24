import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Navigate, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { AlertTriangle, History, X } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { ErrorNote } from '../components/cloud/ErrorNote';
import { ConfirmDialog } from '../components/common/ConfirmDialog';
import { NoticeCard } from '../components/common/NoticeCard';
import { AppLayout } from '../components/layout/AppLayout';
import { IS_LOCAL_MODE } from '../config/mode';
import { fetchLocalSubRevision } from '../api/localSub';
import { MihomoYAMLImporter } from '../core/importers';
import { MihomoExporter } from '../core/exporters/mihomo';
import type { MihomoIR } from '../core/ir';
import { useAuthStore } from '../store/authStore';
import { useCloudStore } from '../store/cloudStore';
import { useIRStore } from '../store/irStore';
import { adoptSlot, takeSlot } from '../store/drafts';

interface PendingRevisionLoad {
  ir: MihomoIR;
  name: string;
  revision: number;
  current: boolean;
}

// The editor, on two routes: /editor for a new document and /editor/:id for a
// saved config. In NAS local mode, `?loadRev=<N>` loads a published snapshot
// from admin history into a fresh editor draft without ever auto-publishing or
// rotating the active subscription token.
export function EditorPage() {
  const { t } = useTranslation();
  const rawId = useParams().id;
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();

  // Only positive integers are config ids. Number('12abc') quietly yielding 12
  // is exactly the near-miss that would open the wrong document.
  const malformed = rawId !== undefined && !/^[1-9][0-9]*$/.test(rawId);
  const routeId = rawId !== undefined && !malformed ? Number(rawId) : null;

  const rawLoadRev = IS_LOCAL_MODE ? searchParams.get('loadRev') : null;
  const loadRev =
    rawLoadRev !== null && /^[1-9][0-9]{0,8}$/.test(rawLoadRev)
      ? Number(rawLoadRev)
      : null;

  const status = useAuthStore((state) => state.status);
  const currentId = useCloudStore((state) => state.currentId);
  const listError = useCloudStore((state) => state.listError);
  const open = useCloudStore((state) => state.open);

  const [failed, setFailed] = useState(false);
  const [hydrated, setHydrated] = useState(false);
  const [loadingRevision, setLoadingRevision] = useState(false);
  const [pendingRevLoad, setPendingRevLoad] = useState<PendingRevisionLoad | null>(null);
  const [loadedBanner, setLoadedBanner] = useState<{
    kind: 'history' | 'error';
    revision?: number;
    message?: string;
  } | null>(null);

  const acted = useRef<number | null | undefined>(undefined);
  const handledLoadRev = useRef<number | null>(null);

  const settled = status === 'authenticated' || status === 'anonymous';
  const holdingRequested = routeId === null || currentId === routeId;

  useLayoutEffect(() => {
    if (malformed) return;
    if (routeId !== null && !settled) return;
    if (routeId !== null && status !== 'authenticated') {
      acted.current = undefined;
      return;
    }

    if (acted.current === routeId) return;
    acted.current = routeId;

    if (routeId !== null && currentId === routeId) {
      adoptSlot(routeId);
      setHydrated(true);
      return;
    }

    const outcome = takeSlot(routeId);
    setHydrated(true);

    if (routeId === null || outcome === 'restored') return;

    setFailed(false);
    void open(routeId).then((ok) => setFailed(!ok));
  }, [malformed, settled, status, routeId, currentId, open]);

  // Strip malformed `?loadRev=...` cleanly without discarding the current draft.
  useEffect(() => {
    if (IS_LOCAL_MODE && rawLoadRev !== null && loadRev === null) {
      navigate('/client-config-editor', { replace: true });
    }
  }, [rawLoadRev, loadRev, navigate]);

  const applyRevisionDraft = (payload: PendingRevisionLoad) => {
    useIRStore.getState().importIR(payload.ir);
    useCloudStore.getState().markLocalSynced(payload.name);
    if (!payload.current) {
      setLoadedBanner({ kind: 'history', revision: payload.revision });
    } else {
      setLoadedBanner(null);
    }
    navigate('/client-config-editor', { replace: true });
  };

  useEffect(() => {
    if (!IS_LOCAL_MODE || !hydrated || loadRev === null) return;
    if (handledLoadRev.current === loadRev) return;
    handledLoadRev.current = loadRev;

    let cancelled = false;
    setLoadingRevision(true);
    setLoadedBanner(null);

    void fetchLocalSubRevision(loadRev)
      .then(async (snapshot) => {
        if (cancelled) return;
        const importer = new MihomoYAMLImporter();
        const parsed = await importer.import(snapshot.config);
        if (cancelled) return;
        if (!parsed.success || !parsed.ir) {
          setLoadedBanner({
            kind: 'error',
            message: t('nas.publish.loadParseFailed', {
              message: parsed.errors?.join(', ') || t('nas.publish.actionFailed'),
            }),
          });
          navigate('/client-config-editor', { replace: true });
          return;
        }

        const payload: PendingRevisionLoad = {
          ir: parsed.ir,
          name: snapshot.name ?? '',
          revision: snapshot.revision,
          current: Boolean(snapshot.current),
        };

        const isDirty = useCloudStore.getState().dirty;
        let currentYaml = '';
        try {
          currentYaml = new MihomoExporter().export(useIRStore.getState().ir);
        } catch {
          currentYaml = '';
        }
        const differs = currentYaml.trim() !== snapshot.config.trim();

        if (isDirty && differs) {
          setPendingRevLoad(payload);
        } else {
          applyRevisionDraft(payload);
        }
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setLoadedBanner({
          kind: 'error',
          message: err instanceof Error ? err.message : t('nas.history.loadFailed'),
        });
        navigate('/client-config-editor', { replace: true });
      })
      .finally(() => {
        if (!cancelled) setLoadingRevision(false);
      });

    return () => {
      cancelled = true;
    };
  }, [hydrated, loadRev, navigate, t]);

  if (malformed) return <Navigate to="/" replace />;

  if (routeId !== null && settled && status !== 'authenticated') {
    return <NoticeCard tone="locked" title={t('editor.signInRequired')} />;
  }

  if (routeId !== null && failed) {
    return (
      <NoticeCard tone="error" title={t('cloud.error.open')}>
        <ErrorNote error={listError} />
      </NoticeCard>
    );
  }

  if (!hydrated || !holdingRequested || loadingRevision) {
    return <NoticeCard tone="loading" title={t('cloud.loading')} />;
  }

  const bannerNode = loadedBanner ? (
    <div
      role={loadedBanner.kind === 'error' ? 'alert' : 'status'}
      className="px-6 py-2.5 border-b text-xs flex items-center justify-between gap-3"
      style={{
        backgroundColor:
          loadedBanner.kind === 'error'
            ? 'rgba(239, 68, 68, 0.08)'
            : 'rgba(245, 158, 11, 0.1)',
        borderColor:
          loadedBanner.kind === 'error'
            ? 'rgba(239, 68, 68, 0.35)'
            : 'rgba(245, 158, 11, 0.35)',
        color: loadedBanner.kind === 'error' ? '#ef4444' : '#d97706',
      }}
    >
      <div className="flex items-center gap-2 min-w-0">
        {loadedBanner.kind === 'error' ? (
          <AlertTriangle size={14} className="shrink-0" />
        ) : (
          <History size={14} className="shrink-0" />
        )}
        <span className="truncate">
          {loadedBanner.kind === 'error'
            ? loadedBanner.message
            : t('nas.history.loadedDraftNotice', { rev: loadedBanner.revision ?? 0 })}
        </span>
      </div>
      <button
        type="button"
        onClick={() => setLoadedBanner(null)}
        className="p-0.5 rounded hover:opacity-80 shrink-0"
        aria-label={t('common.cancel')}
      >
        <X size={14} />
      </button>
    </div>
  ) : undefined;

  return (
    <>
      <AppLayout banner={bannerNode} />
      <ConfirmDialog
        isOpen={pendingRevLoad !== null}
        title={t('nas.history.replaceDraftTitle')}
        message={t('nas.history.replaceDraftMessage', { rev: pendingRevLoad?.revision ?? 0 })}
        confirmLabel={t('nas.history.replaceDraftConfirm')}
        onConfirm={() => {
          if (!pendingRevLoad) return;
          const next = pendingRevLoad;
          setPendingRevLoad(null);
          applyRevisionDraft(next);
        }}
        onCancel={() => {
          setPendingRevLoad(null);
          navigate('/client-config-editor', { replace: true });
        }}
      />
    </>
  );
}
