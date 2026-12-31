import { useState } from 'react';
import { motion } from 'motion/react';
import { LogOut } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import * as anim from '../../animation/tokens';
import { logoutLocalSession, type LogoutOutcome } from '../../api/mihomo';
import { clearAllLocalDrafts } from '../../store/draftKeys';
import { Modal } from './Modal';
import { CancelButton, PrimaryButton } from './DialogButtons';

export interface ExecuteLocalLogoutOptions {
  clearDrafts: boolean;
  logout?: () => Promise<LogoutOutcome>;
  clearDraftsFn?: () => void;
  redirect?: (url: string) => void;
}

// Executes server-side logout first; only after the server confirms revocation
// does it optionally clear browser drafts (when explicitly checked) and redirect
// to /login. On 403/500/network failure, drafts and current page remain intact
// so the user sees an error and can retry instead of falsely believing logout succeeded.
export async function executeLocalLogout(
  options: ExecuteLocalLogoutOptions,
): Promise<LogoutOutcome> {
  const logout = options.logout ?? logoutLocalSession;
  const clearDraftsFn = options.clearDraftsFn ?? clearAllLocalDrafts;
  const redirect =
    options.redirect ??
    ((url: string) => {
      if (typeof window !== 'undefined') {
        window.location.replace(url);
      }
    });

  let outcome: LogoutOutcome;
  try {
    outcome = await logout();
  } catch {
    return { ok: false, message: 'network' };
  }

  if (!outcome.ok) {
    return outcome;
  }

  if (options.clearDrafts) {
    clearDraftsFn();
  }
  redirect('/login');
  return { ok: true };
}

// NAS local-mode sign-out button with an opt-in checkbox to clear browser-local
// drafts on shared devices. Default stays unchecked so normal personal-device
// draft persistence is never accidentally wiped.
export function LocalLogoutButton() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [clearDrafts, setClearDrafts] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const handleConfirm = async () => {
    if (submitting) return;
    setSubmitting(true);
    setErrorMsg(null);
    const outcome = await executeLocalLogout({ clearDrafts });
    if (!outcome.ok) {
      setErrorMsg(
        outcome.message === 'network'
          ? t('nas.signOutErrorNetwork')
          : t('nas.signOutErrorFailed', { reason: outcome.message }),
      );
      setSubmitting(false);
    }
  };

  return (
    <>
      <motion.button
        type="button"
        onClick={() => {
          setClearDrafts(false);
          setErrorMsg(null);
          setOpen(true);
        }}
        className="flex items-center gap-1.5 px-3 py-2 rounded-md text-sm font-medium"
        style={{ backgroundColor: 'var(--bg-tertiary)', color: 'var(--text-primary)' }}
        whileHover={{ scale: 1.03, opacity: 0.9 }}
        whileTap={{ scale: 0.97 }}
        transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
        title={t('nas.signOutTitle')}
      >
        <LogOut size={15} />
        <span className="hidden sm:inline">{t('auth.signOut')}</span>
      </motion.button>

      <Modal
        isOpen={open}
        onClose={() => !submitting && setOpen(false)}
        title={t('nas.signOutConfirmTitle')}
        widthClass="max-w-md"
        footer={
          <>
            <CancelButton onClick={() => !submitting && setOpen(false)}>
              {t('common.cancel')}
            </CancelButton>
            <PrimaryButton onClick={() => void handleConfirm()} disabled={submitting}>
              {errorMsg ? t('nas.signOutRetry') : t('auth.signOut')}
            </PrimaryButton>
          </>
        }
      >
        <div className="space-y-4">
          <p className="text-sm leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {t('nas.signOutConfirmMessage')}
          </p>
          {errorMsg && (
            <div
              role="alert"
              className="p-3 rounded-lg border text-sm leading-relaxed"
              style={{
                backgroundColor: 'rgba(220, 38, 38, 0.1)',
                borderColor: 'rgba(220, 38, 38, 0.35)',
                color: '#ef4444',
              }}
            >
              {errorMsg}
            </div>
          )}
          <label
            className="flex items-start gap-2.5 p-3 rounded-lg border cursor-pointer text-sm"
            style={{
              backgroundColor: 'var(--bg-secondary)',
              borderColor: 'var(--border-color)',
              color: 'var(--text-primary)',
            }}
          >
            <input
              type="checkbox"
              checked={clearDrafts}
              disabled={submitting}
              onChange={(e) => setClearDrafts(e.target.checked)}
              className="mt-0.5 w-4 h-4 shrink-0"
            />
            <span className="space-y-0.5">
              <span className="block font-medium">{t('nas.signOutClearDraftsLabel')}</span>
              <span className="block text-xs" style={{ color: 'var(--text-secondary)' }}>
                {t('nas.signOutClearDraftsHint')}
              </span>
            </span>
          </label>
        </div>
      </Modal>
    </>
  );
}
