// Localizes Monaco Editor and its Web Workers into the Vite bundle so
// @monaco-editor/react never loads scripts or workers from cdn.jsdelivr.net.
import * as monaco from 'monaco-editor';
import editorWorker from 'monaco-editor/editor/editor.worker.js?worker';
import jsonWorker from 'monaco-editor/languages/features/json/json.worker.js?worker';
import { loader } from '@monaco-editor/react';

type MonacoGlobal = typeof globalThis & {
  MonacoEnvironment?: {
    getWorker: (_moduleId: string, label: string) => Worker;
  };
};

let initialized = false;

export function initLocalMonaco(): void {
  if (initialized) return;
  initialized = true;

  const g = globalThis as MonacoGlobal;
  g.MonacoEnvironment = {
    getWorker(_moduleId: string, label: string) {
      if (label === 'json') {
        return new jsonWorker();
      }
      return new editorWorker();
    },
  };

  loader.config({ monaco });
}

initLocalMonaco();
