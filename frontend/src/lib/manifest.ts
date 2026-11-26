export type ManifestDoc = {
  index: number
  apiVersion: string
  kind: string
  name: string
  namespace: string
}

export function outlineManifest(raw: string): ManifestDoc[] {
  const text = raw.replace(/\r\n/g, '\n').replace(/^\uFEFF/, '').trim()
  if (!text) return []
  const chunks = text.split(/\n---\s*(?:\n|$)/)
  const docs: ManifestDoc[] = []
  for (const chunk of chunks) {
    const body = chunk.replace(/^---\s*/, '').trim()
    if (!body) continue
    const kind = topField(body, 'kind')
    if (!kind) continue
    docs.push({
      index: docs.length,
      apiVersion: topField(body, 'apiVersion'),
      kind,
      name: metaField(body, 'name'),
      namespace: metaField(body, 'namespace'),
    })
  }
  return docs
}

function topField(body: string, key: string) {
  const match = body.match(new RegExp(`^${key}:\\s*([^\\s#]+)\\s*$`, 'm'))
  return match?.[1] ?? ''
}

function metaField(body: string, key: string) {
  const match = body.match(new RegExp(`^  ${key}:\\s*([^\\s#]+)\\s*$`, 'm'))
  return match?.[1] ?? ''
}
