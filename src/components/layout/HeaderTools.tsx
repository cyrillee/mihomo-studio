import { IS_LOCAL_MODE } from '../../config/mode';
import { CloudBar } from '../cloud/CloudBar';
import { LanguageSwitcher } from '../common/LanguageSwitcher';
import { LocalLogoutButton } from '../common/LocalLogoutButton';
import { ThemeSwitcher } from '../common/ThemeSwitcher';

// The header's right-hand cluster, shared by every page that has a header:
// account (sign in / who is signed in, or local-mode logout), then the two display switchers.
export function HeaderTools() {
  return (
    <>
      {IS_LOCAL_MODE ? <LocalLogoutButton /> : <CloudBar />}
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
