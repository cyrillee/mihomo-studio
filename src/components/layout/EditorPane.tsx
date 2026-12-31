import { useEffect, useState } from 'react';
import { motion } from 'motion/react';
import { Copy, Download, Check, FileUp, UploadCloud } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import '../../lib/monaco';
import Editor from '@monaco-editor/react';
import { IconSwap } from '../../animation/IconSwap';
import { Select } from '../common/Select';
import * as anim from '../../animation/tokens';
import { IS_LOCAL_MODE } from '../../config/mode';
import { fetchLocalSubStatus } from '../../api/localSub';
import { useExporter, useCopyConfig, useDownloadConfig } from '../../hooks/useExporter';
import { useUIStore } from '../../store/uiStore';
import { YAMLImportModal } from '../modules/YAMLImportModal';
import { LocalPublishModal } from '../common/LocalPublishModal';
import {
  MihomoValidateButton,
  MihomoValidationPanel,
  useMihomoKernelValidation,
} from '../common/MihomoValidationPanel';

export function EditorPane() {
  const { t } = useTranslation();
  const output = useExporter();
  const copyConfig = useCopyConfig();
  const downloadConfig = useDownloadConfig();
  // The resolved theme, not the preference: Monaco needs a concrete palette,
  // and `system` is not one.
  const resolvedTheme = useUIStore((state) => state.resolvedTheme);
  const exportFormat = useUIStore((state) => state.exportFormat);
  const setExportFormat = useUIStore((state) => state.setExportFormat);

  const [copied, setCopied] = useState(false);
  const [isYAMLImportModalOpen, setIsYAMLImportModalOpen] = useState(false);
  const [isPublishModalOpen, setIsPublishModalOpen] = useState(false);
  const [subActive, setSubActive] = useState(false);
  const kernelValidation = useMihomoKernelValidation(exportFormat === 'mihomo');

  useEffect(() => {
    if (!IS_LOCAL_MODE) return;
    let cancelled = false;
    void fetchLocalSubStatus().then((st) => {
      if (!cancelled && st) setSubActive(st.active);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const handleCopy = async () => {
    const success = await copyConfig();
    if (success) {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };

  // No filename override: the hook derives one from the export format.
  const handleDownload = () => {
    downloadConfig();
  };

  // Only meaningful for the mihomo format — a Sing-Box document is not
  // something mihomo can parse, and pretending otherwise would produce a
  // verdict about nothing.
  const handleValidate = () => {
    if (exportFormat !== 'mihomo') return;
    void kernelValidation.run(output);
  };

  return (
    <div className="h-full flex flex-col" style={{ backgroundColor: 'var(--bg-secondary)' }}>
      {/* Header */}
      <div
        className="flex items-center justify-between gap-3 flex-wrap p-4 border-b"
        style={{ borderColor: 'var(--border-color)' }}
      >
        <div className="flex items-center gap-3">
          <h2 className="text-lg font-medium" style={{ color: 'var(--text-primary)' }}>
            {t('editor.title')}
          </h2>
          <Select<'mihomo' | 'singbox'>
            value={exportFormat}
            onChange={(v) => {
              setExportFormat(v);
              kernelValidation.reset();
            }}
            className="px-3 py-1.5 rounded-md border text-sm"
            aria-label={t('editor.format')}
            items={[
              { value: 'mihomo', label: 'Mihomo (YAML)' },
              { value: 'singbox', label: 'Sing-Box (JSON)' },
            ]}
          />
        </div>
        <div className="flex items-center gap-2 flex-wrap">
          {exportFormat === 'mihomo' && (
            <MihomoValidateButton
              version={kernelValidation.version}
              running={kernelValidation.state.phase === 'running'}
              onClick={handleValidate}
            />
          )}
          {IS_LOCAL_MODE && exportFormat === 'mihomo' && (
            <motion.button
              type="button"
              onClick={() => setIsPublishModalOpen(true)}
              className="flex items-center gap-2 px-3 py-1.5 rounded text-sm font-medium"
              style={{
                backgroundColor: 'var(--bg-tertiary)',
                color: 'var(--text-primary)',
              }}
              whileHover={{ scale: 1.04, opacity: 0.9 }}
              whileTap={{ scale: 0.96 }}
              transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
              title={t('nas.publish.buttonTitle')}
            >
              <UploadCloud size={16} />
              <span>{t('nas.publish.button')}</span>
              {subActive && (
                <span
                  className="w-2 h-2 rounded-full shrink-0"
                  style={{ backgroundColor: '#16a34a' }}
                  aria-hidden="true"
                />
              )}
            </motion.button>
          )}
          <motion.button
            onClick={() => setIsYAMLImportModalOpen(true)}
            className="flex items-center gap-2 px-3 py-1.5 rounded text-sm font-medium"
            style={{
              backgroundColor: 'var(--bg-tertiary)',
              color: 'var(--text-primary)',
            }}
            whileHover={{ scale: 1.04, opacity: 0.9 }}
            whileTap={{ scale: 0.96 }}
            transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
          >
            <FileUp size={16} />
            {t('yamlImport.title')}
          </motion.button>
          <motion.button
            onClick={handleCopy}
            className="flex items-center gap-2 px-3 py-1.5 rounded text-sm font-medium"
            style={{
              backgroundColor: 'var(--bg-tertiary)',
              color: 'var(--text-primary)',
            }}
            whileHover={{ scale: 1.04, opacity: 0.9 }}
            whileTap={{ scale: 0.96 }}
            transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
          >
            {/* Copying puts nothing on screen — the whole confirmation is this
                tick, so it is worth the moment it takes to arrive. */}
            <IconSwap swapKey={copied ? 'copied' : 'idle'}>
              {copied ? <Check size={16} /> : <Copy size={16} />}
            </IconSwap>
            {copied ? t('editor.copied') : t('editor.copy')}
          </motion.button>
          <motion.button
            onClick={handleDownload}
            className="flex items-center gap-2 px-3 py-1.5 rounded text-sm font-medium text-white"
            style={{ backgroundColor: 'var(--accent)' }}
            whileHover={{ scale: 1.04, opacity: 0.92 }}
            whileTap={{ scale: 0.96 }}
            transition={{ duration: anim.DURATION.fast, ease: anim.EASE_OUT }}
          >
            <Download size={16} />
            {t('editor.download')}
          </motion.button>
        </div>
      </div>

      {/* Real Mihomo kernel validation outcome panel (distinct from frontend checks) */}
      {exportFormat === 'mihomo' && (
        <MihomoValidationPanel
          state={kernelValidation.state}
          currentConfig={output}
          version={kernelValidation.version}
          onDismiss={kernelValidation.reset}
        />
      )}

      {/* Monaco */}
      <div className="flex-1 overflow-hidden">
        <Editor
          height="100%"
          defaultLanguage="yaml"
          language={exportFormat === 'mihomo' ? 'yaml' : 'json'}
          theme={resolvedTheme === 'dark' ? 'vs-dark' : 'vs'}
          value={output}
          options={{
            readOnly: true,
            minimap: { enabled: false },
            fontSize: 13,
            lineNumbers: 'on',
            scrollBeyondLastLine: false,
            wordWrap: 'on',
            automaticLayout: true,
          }}
        />
      </div>

      <YAMLImportModal
        isOpen={isYAMLImportModalOpen}
        onClose={() => setIsYAMLImportModalOpen(false)}
      />

      {IS_LOCAL_MODE && (
        <LocalPublishModal
          isOpen={isPublishModalOpen}
          onClose={() => setIsPublishModalOpen(false)}
          currentConfig={output}
          kernelVersion={kernelValidation.version}
          onStatusChange={(st) => setSubActive(Boolean(st?.active))}
        />
      )}
    </div>
  );
}
