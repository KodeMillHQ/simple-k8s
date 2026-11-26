import type { Monaco } from '@monaco-editor/react'

const apiVersions = ['v1', 'apps/v1', 'batch/v1', 'networking.k8s.io/v1', 'gateway.networking.k8s.io/v1']

const kindsByApi: Record<string, string[]> = {
  v1: ['ConfigMap', 'Secret', 'Service', 'Pod', 'Namespace', 'PersistentVolumeClaim', 'ServiceAccount'],
  'apps/v1': ['Deployment', 'StatefulSet', 'DaemonSet'],
  'batch/v1': ['Job', 'CronJob'],
  'networking.k8s.io/v1': ['Ingress', 'NetworkPolicy'],
  'gateway.networking.k8s.io/v1': ['HTTPRoute'],
}

const specKeys: Record<string, string[]> = {
  Deployment: ['replicas', 'selector', 'template', 'strategy', 'minReadySeconds', 'revisionHistoryLimit'],
  StatefulSet: ['replicas', 'selector', 'serviceName', 'template', 'updateStrategy', 'podManagementPolicy'],
  DaemonSet: ['selector', 'template', 'updateStrategy'],
  Service: ['type', 'selector', 'ports', 'clusterIP'],
  Ingress: ['ingressClassName', 'rules', 'tls', 'defaultBackend'],
  NetworkPolicy: ['podSelector', 'policyTypes', 'ingress', 'egress'],
  Job: ['completions', 'parallelism', 'backoffLimit', 'template'],
  CronJob: ['schedule', 'suspend', 'concurrencyPolicy', 'jobTemplate', 'successfulJobsHistoryLimit'],
  Pod: ['restartPolicy', 'serviceAccountName', 'containers', 'initContainers', 'volumes', 'nodeSelector'],
  PersistentVolumeClaim: ['accessModes', 'storageClassName', 'resources'],
  HTTPRoute: ['parentRefs', 'hostnames', 'rules'],
}

const childKeys: Record<string, string[]> = {
  metadata: ['name', 'namespace', 'labels', 'annotations'],
  template: ['metadata', 'spec'],
  jobTemplate: ['metadata', 'spec'],
  selector: ['matchLabels'],
  containers: ['name', 'image', 'imagePullPolicy', 'command', 'args', 'ports', 'env', 'resources', 'volumeMounts'],
  initContainers: ['name', 'image', 'command', 'args', 'env', 'volumeMounts'],
  ports: ['name', 'port', 'targetPort', 'containerPort', 'protocol'],
  env: ['name', 'value'],
  resources: ['requests', 'limits'],
  requests: ['cpu', 'memory'],
  limits: ['cpu', 'memory'],
  strategy: ['type', 'rollingUpdate'],
  updateStrategy: ['type', 'rollingUpdate'],
  rules: ['host', 'http'],
  tls: ['hosts', 'secretName'],
}

const valuesFor: Record<string, string[]> = {
  apiVersion: apiVersions,
  type: ['ClusterIP', 'NodePort', 'LoadBalancer', 'ExternalName', 'RollingUpdate', 'Recreate', 'OnDelete'],
  protocol: ['TCP', 'UDP', 'SCTP'],
  imagePullPolicy: ['IfNotPresent', 'Always', 'Never'],
  restartPolicy: ['Always', 'OnFailure', 'Never'],
  concurrencyPolicy: ['Allow', 'Forbid', 'Replace'],
  podManagementPolicy: ['OrderedReady', 'Parallel'],
}

let registered = false

export function registerYamlCompletion(monaco: Monaco) {
  if (registered) return
  registered = true
  monaco.languages.registerCompletionItemProvider('yaml', {
    triggerCharacters: [':', '-', ' '],
    provideCompletionItems(model: { getLineContent(line: number): string; getLineCount(): number }, position: { lineNumber: number; column: number }) {
      const line = model.getLineContent(position.lineNumber)
      const doc = documentAt(model, position.lineNumber)
      const ctx = contextAt(model, position.lineNumber, position.column)
      const keys = keySuggestions(ctx, doc)
      const values = ctx.inValue ? valueSuggestions(ctx, doc) : []
      const choosingValue = values.length > 0
      const pool = choosingValue ? values : keys
      const fragment = typedFragment(line, position.column, ctx.inValue)
      const prefix = fragment.text.toLowerCase()
      const matched = prefix ? pool.filter((item) => item.toLowerCase().startsWith(prefix)) : pool
      const kind = choosingValue
        ? monaco.languages.CompletionItemKind.Value
        : monaco.languages.CompletionItemKind.Property
      // A finished value such as "name: demo" is not a prefix of the next field.
      // Monaco drops every suggestion whose label does not match the text inside
      // the replace range, which leaves a list with no readable rows.
      const onNextLine = ctx.inValue && !choosingValue && prefix.length > 0
      const showDespiteWord = !onNextLine && prefix.length > 0 && matched.length === 0
      const items = matched.length ? matched : pool
      const endOfLine = line.length + 1
      const range = {
        startLineNumber: position.lineNumber,
        endLineNumber: position.lineNumber,
        startColumn: onNextLine ? endOfLine : Math.min(fragment.startColumn, position.column),
        endColumn: onNextLine ? endOfLine : position.column,
      }
      const pad = ' '.repeat(leading(line))
      return {
        suggestions: items.map((label) => ({
          label,
          kind,
          insertText: onNextLine ? `\n${pad}${label}: ` : label,
          filterText: showDespiteWord ? fragment.text : label,
          range,
          sortText: label,
        })),
      }
    },
  })
}

function keySuggestions(ctx: Context, doc: { apiVersion: string; kind: string }) {
  if (ctx.keyPath.length === 0) return ['apiVersion', 'kind', 'metadata', 'spec', 'data', 'stringData']
  const parent = ctx.keyPath[ctx.keyPath.length - 1]
  if (parent === 'spec') return specKeys[specKind(doc.kind, ctx.keyPath)] ?? ['template']
  return childKeys[parent] ?? ['apiVersion', 'kind', 'metadata', 'spec']
}

function valueSuggestions(ctx: Context, doc: { apiVersion: string; kind: string }) {
  if (ctx.key === 'kind') return kindsFor(doc.apiVersion)
  return valuesFor[ctx.key] ?? []
}

function specKind(kind: string, keyPath: string[]) {
  if (keyPath.includes('template') || keyPath.includes('jobTemplate')) return kind === 'CronJob' ? 'Job' : 'Pod'
  return kind
}

function kindsFor(apiVersion: string) {
  if (kindsByApi[apiVersion]) return kindsByApi[apiVersion]
  return [...new Set(Object.values(kindsByApi).flat())]
}

type Context = { keyPath: string[]; key: string; inValue: boolean }

function contextAt(model: { getLineContent(line: number): string }, lineNumber: number, column: number): Context {
  const line = model.getLineContent(lineNumber)
  const upto = line.slice(0, column - 1)
  const colon = upto.indexOf(':')
  const inValue = colon >= 0 && upto.slice(colon + 1).trim().length >= 0 && column > line.indexOf(':') + 1
  const own = keyOf(line)
  const key = inValue && own ? own.key : ''
  const keyPath: string[] = []
  let indentLimit = leading(line)
  for (let i = lineNumber - 1; i >= 1; i--) {
    const text = model.getLineContent(i)
    if (text.trim() === '---') break
    const parsed = keyOf(text)
    if (!parsed) continue
    if (parsed.indent < indentLimit) {
      keyPath.unshift(parsed.key)
      indentLimit = parsed.indent
    }
  }
  return { keyPath, key, inValue }
}

function documentAt(model: { getLineContent(line: number): string; getLineCount(): number }, lineNumber: number) {
  let start = 1
  for (let i = lineNumber; i >= 1; i--) {
    if (model.getLineContent(i).trim() === '---') {
      start = i + 1
      break
    }
  }
  let apiVersion = ''
  let kind = ''
  for (let i = start; i <= model.getLineCount(); i++) {
    const text = model.getLineContent(i).trim()
    if (i !== start && text === '---') break
    if (text.startsWith('apiVersion:')) apiVersion = text.slice('apiVersion:'.length).trim()
    if (text.startsWith('kind:')) kind = text.slice('kind:'.length).trim()
  }
  return { apiVersion, kind }
}

function keyOf(line: string) {
  const match = line.match(/^(\s*)(?:-\s+)?([A-Za-z0-9_.-]+)\s*:/)
  if (!match) return null
  return { indent: match[1].length, key: match[2] }
}

function leading(line: string) {
  return line.match(/^\s*/)?.[0].length ?? 0
}

function typedFragment(line: string, column: number, inValue: boolean) {
  const upto = line.slice(0, column - 1)
  if (inValue) {
    const colon = upto.indexOf(':')
    const after = colon >= 0 ? upto.slice(colon + 1) : ''
    const spaces = after.match(/^\s*/)?.[0].length ?? 0
    return { text: after.slice(spaces), startColumn: colon + 2 + spaces }
  }
  const word = upto.match(/([A-Za-z0-9_.-]*)$/)?.[1] ?? ''
  return { text: word, startColumn: column - word.length }
}
