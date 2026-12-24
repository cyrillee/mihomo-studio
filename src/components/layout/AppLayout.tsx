import { useEffect, useRef, useState, type ReactNode } from 'react';
import { AnimatePresence, motion } from 'motion/react';
import { ArrowLeft, Check, Pencil, X } from 'lucide-react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { FormPane } from './FormPane';
import { EditorPane } from './EditorPane';
import { HeaderTools } from './HeaderTools';
import * as anim from '../../animation/tokens';
import { SaveButton } from '../cloud/SaveButton';
import { ConfigDetailsDialog } from '../cloud/ConfigDetailsDialog';
import { useCloudStore } from '../../store/cloudStore';
import { IS_LOCAL_MODE } from '../../config/mode';

interface AppLayoutProps {
  banner?: ReactNode;
}

export function AppLayout({ banner }: AppLayoutProps = {}) {
  const { t } = useTranslation();
  const currentId = useCloudStore((state) => state.currentId);
  const currentName = useCloudStore((state) => state.currentName);
  const dirty = useCloudStore((state) => state.dirty);
  const setLocalName = useCloudStore((state) => state.setLocalName);

  const [detailsOpen, setDetailsOpen] = useState(false);
  const [editingTitle, setEditingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState('');
  const titleInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (editingTitle) {
      titleInputRef.current?.focus();
      titleInputRef.current?.select();
    }
  }, [editingTitle]);

  // The header names the document rather than the app, because a tab per config
  // is the point of this layout: the title bar and the browser tab are how you
  // tell open editors apart. In NAS local mode, `currentName` is an editable
  // metadata-only label persisted with the draft and snapshot (never in YAML).
  const displayName = IS_LOCAL_MODE
    ? currentName.trim() || t('editor.newConfigName')
    : currentId !== null && currentName
      ? currentName
      : t('editor.newConfigName');

  const startEditingTitle = () => {
    if (!IS_LOCAL_MODE) return;
    setTitleDraft(currentName);
    setEditingTitle(true);
  };

  const commitTitle = () => {
    setLocalName(titleDraft);
    setEditingTitle(false);
  };

  const cancelTitle = () => {
    setEditingTitle(false);
  };

  // Keyed on what the state *is* rather than on the sentence, so switching
  // language does not read as the document having changed.
  const stateKey = IS_LOCAL_MODE ? 'local' : currentId === null ? 'new' : dirty ? 'dirty' : 'saved';
  const state = IS_LOCAL_MODE
    ? t('editor.localDraft')
    : currentId === null
      ? t('editor.notSavedYet')
      : dirty
        ? t('cloud.unsaved')
        : t('cloud.save.saved');

  return (
    <div className="h-screen flex flex-col" style={{ backgroundColor: 'var(--bg-secondary)' }}>
      {/* Top Header */}
      <header
        className="flex items-center justify-between gap-4 px-6 py-4 border-b"
        style={{
          backgroundColor: 'var(--bg-primary)',
          borderColor: 'var(--border-color)',
        }}
      >
        <div className="flex items-center gap-4 min-w-0">
          {/* An ordinary link, so the config library is one click and one
              browser-back away rather than a modal stacked on the editor. The
              arrow backs up a step on hover, in the direction the link goes. */}
          <motion.div whileHover="hover" whileTap={{ scale: 0.97 }} className="shrink-0">
            <Link
              to="/"
              className="flex items-center gap-2 px-3 py-2 rounded-md text-sm font-medium"
              style={{ backgroundColor: 'var(--bg-tertiary)', color: 'var(--text-primary)' }}
            >
              <motion.span
                className="flex"
                variants={{ hover: { x: -3 } }}
                transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
              >
                <ArrowLeft size={16} />
              </motion.span>
              <span className="hidden sm:inline">{t('nav.home')}</span>
            </Link>
          </motion.div>

          <div
            className="w-px h-8 shrink-0"
            style={{ backgroundColor: 'var(--border-color)' }}
            aria-hidden="true"
          />

          <div className="min-w-0">
            {IS_LOCAL_MODE && editingTitle ? (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  commitTitle();
                }}
                className="flex items-center gap-1.5"
              >
                <input
                  ref={titleInputRef}
                  type="text"
                  maxLength={80}
                  value={titleDraft}
                  onChange={(e) => setTitleDraft(e.target.value)}
                  onBlur={commitTitle}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      cancelTitle();
                    }
                  }}
                  placeholder={t('nas.title.placeholder')}
                  aria-label={t('nas.title.editLabel')}
                  className="px-2 py-0.5 rounded border text-base font-semibold min-w-[12rem] max-w-[24rem]"
                  style={{
                    backgroundColor: 'var(--bg-secondary)',
                    borderColor: 'var(--accent)',
                    color: 'var(--text-primary)',
                  }}
                />
                <button
                  type="submit"
                  onMouseDown={(e) => e.preventDefault()}
                  className="p-1 rounded"
                  style={{ color: 'var(--accent)' }}
                  aria-label={t('common.save')}
                  title={t('common.save')}
                >
                  <Check size={16} />
                </button>
                <button
                  type="button"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={cancelTitle}
                  className="p-1 rounded"
                  style={{ color: 'var(--text-secondary)' }}
                  aria-label={t('common.cancel')}
                  title={t('common.cancel')}
                >
                  <X size={16} />
                </button>
              </form>
            ) : (
              <h1
                className="flex items-center gap-2 text-xl font-bold"
                style={{ color: 'var(--text-primary)' }}
                title={displayName}
              >
                {IS_LOCAL_MODE ? (
                  <button
                    type="button"
                    onClick={startEditingTitle}
                    className="truncate text-left hover:underline decoration-dotted underline-offset-4"
                    title={t('nas.title.editTooltip')}
                  >
                    {displayName}
                  </button>
                ) : (
                  <span className="truncate">{displayName}</span>
                )}
                {/* Appears the moment the document diverges from what is saved. */}
                <AnimatePresence>
                  {dirty && (
                    <motion.span
                      className="w-2 h-2 rounded-full shrink-0"
                      style={{ backgroundColor: '#d97706' }}
                      title={t('cloud.unsaved')}
                      aria-label={t('cloud.unsaved')}
                      initial={{ scale: 0, opacity: 0 }}
                      animate={{ scale: 1, opacity: 1 }}
                      exit={{ scale: 0, opacity: 0 }}
                      transition={{ type: 'spring', stiffness: 600, damping: 22 }}
                    />
                  )}
                </AnimatePresence>

                {IS_LOCAL_MODE ? (
                  <motion.button
                    type="button"
                    onClick={startEditingTitle}
                    className="shrink-0 p-1 rounded"
                    style={{ color: 'var(--text-secondary)' }}
                    title={t('nas.title.editTooltip')}
                    aria-label={t('nas.title.editLabel')}
                    whileHover={{ scale: 1.15, opacity: 0.75 }}
                    whileTap={{ scale: 0.9 }}
                    transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
                  >
                    <Pencil size={15} />
                  </motion.button>
                ) : (
                  currentId !== null && (
                    <motion.button
                      type="button"
                      onClick={() => setDetailsOpen(true)}
                      className="shrink-0 p-1 rounded"
                      style={{ color: 'var(--text-secondary)' }}
                      title={t('cloud.details.action')}
                      aria-label={t('cloud.details.action')}
                      whileHover={{ scale: 1.15, opacity: 0.75 }}
                      whileTap={{ scale: 0.9 }}
                      transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
                    >
                      <Pencil size={15} />
                    </motion.button>
                  )
                )}
              </h1>
            )}
            <div className="relative h-5 mt-0.5">
              <AnimatePresence mode="wait" initial={false}>
                <motion.p
                  key={stateKey}
                  className="absolute inset-x-0 text-sm truncate"
                  style={{ color: 'var(--text-secondary)' }}
                  initial={{ opacity: 0, y: 4 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -4 }}
                  transition={{ duration: 0.12, ease: anim.EASE_OUT }}
                >
                  {state}
                </motion.p>
              </AnimatePresence>
            </div>
          </div>

          {!IS_LOCAL_MODE && <SaveButton />}
        </div>

        <div className="flex items-center gap-3 shrink-0">
          <HeaderTools />
        </div>
      </header>

      {banner}

      {/* Main Content - Dual Pane, stacking below lg */}
      <div className="flex-1 flex flex-col lg:flex-row overflow-hidden min-h-0">
        {/* Left Pane - Form */}
        <div
          className="flex flex-col min-w-0 min-h-0 basis-1/2 lg:basis-auto lg:w-1/2 border-b lg:border-b-0 lg:border-r"
          style={{ borderColor: 'var(--border-color)' }}
        >
          <FormPane />
        </div>

        {/* Right Pane - Editor */}
        <div className="flex flex-col min-w-0 min-h-0 basis-1/2 lg:basis-auto lg:w-1/2">
          <EditorPane />
        </div>
      </div>

      {!IS_LOCAL_MODE && (
        <ConfigDetailsDialog isOpen={detailsOpen} onClose={() => setDetailsOpen(false)} />
      )}
    </div>
  );
}
