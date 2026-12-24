import { motion } from 'motion/react';
import { LogOut } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import * as anim from '../../animation/tokens';
import { IS_LOCAL_MODE } from '../../config/mode';
import { logoutLocalSession } from '../../api/mihomo';
import { CloudBar } from '../cloud/CloudBar';
import { LanguageSwitcher } from '../common/LanguageSwitcher';
import { ThemeSwitcher } from '../common/ThemeSwitcher';

// The header's right-hand cluster, shared by every page that has a header:
// account (sign in / who is signed in, or local-mode logout), then the two display switchers.
export function HeaderTools() {
  const { t } = useTranslation();

  return (
    <>
      {IS_LOCAL_MODE ? (
        <motion.button
          type="button"
          onClick={() => void logoutLocalSession()}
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
      ) : (
        <CloudBar />
      )}
      <div
        className="w-px h-6"
        style={{ backgroundColor: 'var(--border-color)' }}
        aria-hidden="true"
      />
      <LanguageSwitcher />
      <ThemeSwitcher />
    </>
  );
}
