import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { FieldInput } from './fields'
import { api, errorText, useApp, useDraft, type Job, type Values } from './lib'

export type FormState = { values: Values; extra: string }
export const emptyForm: FormState = { values: {}, extra: '' }

export function toRequest(type: string, { values, extra }: FormState) {
  const params: Values = {}
  for (const [k, v] of Object.entries(values)) {
    const clean = Array.isArray(v) ? v.filter((x) => x.trim()) : v
    if (clean.length) params[k] = clean
  }
  return { type, params, extra: extra.split('\n').map((s) => s.trim()).filter(Boolean) }
}

/** A schema-driven form that queues one tela job. */
export function JobForm({ type, state, setState, hide = [], open = ['basic'], before, merge }: {
  type: 'render' | 'refmod' | 'quantize'
  state: FormState
  setState: (s: FormState) => void
  hide?: string[]
  open?: string[]
  before?: ReactNode
  /** Adds page-specific parameters (storyboard, batch) at submit time. */
  merge?: Values
}) {
  const { schema, t, p, lang } = useApp()
  const navigate = useNavigate()
  const [error, setError] = useState('')
  const [command, setCommand] = useDraft(`cmd-${type}`, '')
  const [busy, setBusy] = useState(false)
  const fields = schema[type].filter((f) => f.g !== 'hidden' && !hide.includes(f.k))
  const groups = Object.keys(schema.groups).filter((g) => fields.some((f) => f.g === g))
  const request = () => toRequest(type, { ...state, values: { ...state.values, ...merge } })

  const run = async (action: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await action()
    } catch (e) {
      setError(errorText(e, lang))
    }
    setBusy(false)
  }
  const submit = () => run(async () => {
    const job = await api<Job>('/api/jobs', 'POST', request())
    navigate(`/jobs/${job.id}`)
  })
  const preview = () => run(async () => {
    const r = await api<{ command: string[] }>('/api/preview', 'POST', request())
    setCommand(r.command.map((a) => (/^[\w./=:,%-]+$/.test(a) ? a : `'${a.replaceAll("'", `'\\''`)}'`)).join(' '))
  })

  return (
    <form onSubmit={(e) => { e.preventDefault(); submit() }}>
      {before}
      {groups.map((g) => {
        const inGroup = fields.filter((f) => f.g === g)
        const used = inGroup.filter((f) => state.values[f.k]?.length).length
        return (
          <details key={g} open={open.includes(g) || used > 0}>
            <summary>{p(schema.groups[g])}{used > 0 && <span className="badge">{used}</span>}</summary>
            <div className="grid">
              {inGroup.map((f) => (
                <FieldInput key={f.k} field={f} value={state.values[f.k]} onChange={(v) => setState({ ...state, values: { ...state.values, [f.k]: v } })} />
              ))}
            </div>
          </details>
        )
      })}
      <details open={!!state.extra}>
        <summary>{t('extra')}</summary>
        <textarea rows={3} value={state.extra} onChange={(e) => setState({ ...state, extra: e.target.value })} />
      </details>
      {command && <pre className="command">{command}</pre>}
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button className="primary" disabled={busy}>{t('submit')}</button>
        <button type="button" onClick={preview} disabled={busy}>{t('command')}</button>
        <button type="button" onClick={() => { setState(emptyForm); setCommand(''); setError('') }}>{t('reset')}</button>
      </div>
    </form>
  )
}
