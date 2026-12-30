import { useState } from 'react';
import { motion } from 'motion/react';
import { LogOut } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import * as anim from '../../animation/tokens';
import { logoutLocalSession } from '../../api/mihomo';
import { clearAllLocalDrafts } from '../../store/draftKeys';
import { Modal } from './Modal';
import { CancelButton, PrimaryButton } from './DialogButtons';

// NAS local-mode sign-out button with an opt-in checkbox to clear browser-local
// drafts on shared devices. Default stays unchecked so normal personal-device
// draft persistence is never accidentally wiped.
export function LocalLogoutButton() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [clearDrafts, setClearDrafts] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  const handleConfirm = async () => {
    if (submitting) return;
    setSubmitting(true);
    if (clearDrafts) {
      clearAllLocalDrafts();
    }
    await logoutLocalSession();
  };

  return (
    <>
      <motion.button
        type="button"
        onClick={() => {
          setClearDrafts(false);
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
              {t('auth.signOut')}
            </PrimaryButton>
          </>
        }
      >
        <div className="space-y-4">
          <p className="text-sm leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {t('nas.signOutConfirmMessage')}
          </p>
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
