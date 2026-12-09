import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { PromptAssistant } from './assist'
import { FieldInput } from './fields'
import { api, errorText, kindOf, useApp, useDraft, type Job, type Values } from './lib'
import { applySchedule } from './schedule'

export type FormState = { values: Values; extra: string }
export const emptyForm: FormState = { values: {}, extra: '' }

export function toRequest(type: string, { values, extra }: FormState) {
  const params: Values = {}
  for (const [k, v] of Object.entries(type === 'render' ? applySchedule(values) : values)) {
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
  const { schema, t, p, lang, level } = useApp()
  const navigate = useNavigate()
  const [error, setError] = useState('')
  const [command, setCommand] = useDraft(`cmd-${type}`, '')
  const [busy, setBusy] = useState(false)
  const all = schema[type].filter((f) => f.g !== 'hidden' && !hide.includes(f.k))
  const trimmed = type === 'render' && level !== 'expert'
  const fields = trimmed ? all.filter((f) => f.adv) : all
  // Settings this level cannot show still apply, so say so.
  const unseen = trimmed ? all.filter((f) => !f.adv && state.values[f.k]?.length) : []
  const unseenExtra = trimmed && !!state.extra.trim()
  const clearUnseen = () => setState({ extra: '', values: Object.fromEntries(Object.entries(state.values).filter(([k]) => !unseen.some((f) => f.k === k))) })
  const groups = Object.keys(schema.groups).filter((g) => fields.some((f) => f.g === g))
  const request = () => toRequest(type, { ...state, values: { ...state.values, ...merge } })
  const one = (k: string) => (typeof state.values[k] === 'string' ? (state.values[k] as string) : '')
  const many = (k: string) => (Array.isArray(state.values[k]) ? (state.values[k] as string[]) : [])
  // The official skill covers video only.
  const still = ['png', 'jpg', 'webp'].includes(one('format')) || one('frames') === '1'
  const assist = type === 'render' && !still && (
    <PromptAssistant
      inputs={{
        refs: [...(Array.isArray(merge?.guides) ? merge.guides.slice(0, 1) : []), ...many('ref')], refmods: many('refmod'),
        firstFrame: one('first-frame'), lastFrame: one('last-frame'), seconds: Number(one('frames')) / 24 || undefined,
      }}
      onUse={(text) => setState({ ...state, values: { ...state.values, prompt: text } })}
    />
  )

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
                <FieldInput key={f.k} field={f} value={state.values[f.k]} voiceRef={f.k === 'audio' && (Array.isArray(state.values.ref) ? state.values.ref : []).some((r) => kindOf(r.split(':')[0]) === 'audio')} onChange={(v) => setState({ ...state, values: { ...state.values, [f.k]: v } })} />
              ))}
            </div>
            {g === 'basic' && inGroup.some((f) => f.k === 'prompt') && assist}
            {g === 'sampling' && type === 'render' && (
              <div className="field">
                <span>{t('schedule')}</span>
                <div className="segmented">
                  {(['', 'beta'] as const).map((v) => (
                    <button type="button" key={v} className={one('schedule') === v ? 'primary' : ''} aria-pressed={one('schedule') === v}
                      onClick={() => setState({ ...state, values: { ...state.values, schedule: v } })}>{t(v ? 'scheduleBeta' : 'scheduleDefault')}</button>
                  ))}
                </div>
                {one('schedule') === 'beta' && <small>{t('scheduleBetaNote')}</small>}
              </div>
            )}
          </details>
        )
      })}
      {level === 'expert' && (
        <details open={!!state.extra}>
          <summary>{t('extra')}</summary>
          <textarea rows={3} value={state.extra} onChange={(e) => setState({ ...state, extra: e.target.value })} />
        </details>
      )}
      {(unseen.length > 0 || unseenExtra) && (
        <div className="card row wrap">
          <span className="grow">{t('expertActive')} {[...unseen.map((f) => p(f.l)), ...(unseenExtra ? [t('extra')] : [])].join(', ')}</span>
          <button type="button" onClick={clearUnseen}>{t('clearThem')}</button>
        </div>
      )}
      {command && level === 'expert' && <pre className="command">{command}</pre>}
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button className="primary" disabled={busy}>{t('submit')}</button>
        {level === 'expert' && <button type="button" onClick={preview} disabled={busy}>{t('command')}</button>}
        <button type="button" onClick={() => { setState(emptyForm); setCommand(''); setError('') }}>{t('reset')}</button>
      </div>
    </form>
  )
}
