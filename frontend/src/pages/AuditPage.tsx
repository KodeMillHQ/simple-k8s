import { useEffect, useState } from 'react'
import { api } from '../api'
import EmptyState from '../components/EmptyState'
import PageHeader from '../components/PageHeader'

type AuditRow = {
  id: string
  action: string
  actor: string
  user_email: string
  cluster_name: string
  resource: string
  name: string
  namespace: string
  allowed: boolean
  deny_reason: string
  dry_run: boolean
  created_at: string
}

export default function AuditPage() {
  const [rows, setRows] = useState<AuditRow[]>([])

  useEffect(() => {
    api<AuditRow[]>('/api/v1/audit').then((d) => setRows(Array.isArray(d) ? d : [])).catch(() => setRows([]))
  }, [])

  return (
    <>
      <PageHeader title="Audit log" subtitle="Who changed what, with policy decisions" />

      <div className="panel panel--flush">
        <div className="table-wrap">
          <table className="data">
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Who</th>
                <th scope="col">Action</th>
                <th scope="col">Resource</th>
                <th scope="col">Namespace</th>
                <th scope="col">Result</th>
              </tr>
            </thead>
            <tbody>
              {rows.length === 0 && (
                <tr>
                  <td colSpan={6}>
                    <EmptyState title="No audit events" body="Applies, deletes, and policy decisions will show up here after someone changes the cluster." />
                  </td>
                </tr>
              )}
              {rows.map((r) => (
                <tr key={r.id}>
                  <td className="mono">{new Date(r.created_at).toLocaleString()}</td>
                  <td>
                    {r.user_email || '—'}
                    {r.actor && r.actor !== 'user' && <div className="muted mono">{r.actor}</div>}
                  </td>
                  <td>
                    {r.action}
                    {r.dry_run ? ' (dry-run)' : ''}
                  </td>
                  <td className="mono">{r.name ? `${r.resource}/${r.name}` : r.resource}</td>
                  <td>{r.namespace || '—'}</td>
                  <td>
                    <span className={r.allowed ? 'badge badge--running' : 'badge badge--pending'}>
                      {r.allowed ? 'Allowed' : 'Blocked'}
                    </span>
                    {r.deny_reason && <div className="muted">{r.deny_reason}</div>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </>
  )
}