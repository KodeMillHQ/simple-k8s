// Bundle the editor with the app instead of letting @monaco-editor/react fetch it
// from cdn.jsdelivr.net at runtime. That keeps the dashboard working in air-gapped
// clusters and stops every Apply page view from contacting a third party.
import * as monaco from 'monaco-editor'
import { loader } from '@monaco-editor/react'
import EditorWorker from 'monaco-editor/editor/editor.worker?worker'
import JsonWorker from 'monaco-editor/language/json/json.worker?worker'

self.MonacoEnvironment = {
  getWorker(_workerId: string, label: string) {
    return label === 'json' ? new JsonWorker() : new EditorWorker()
  },
}

loader.config({ monaco })
