// The H3 prompt assistant: a dialog that writes prompts, and its settings.
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { api, errorText, useApi, useApp } from './lib'

export type AssistInputs = { refs?: string[]; refNotes?: string[]; refmods?: string[]; firstFrame?: string; lastFrame?: string; seconds?: number }
type Profile = { name: string; format: string; baseURL: string; model: string; maxTokens: number; vision: boolean; apiKey?: string; hasKey?: boolean; clearKey?: boolean }
type Profiles = { default: string; profiles: Profile[] }
type SkillStatus = { installed: boolean; missing: string[]; license: string; source: string }
type Result = { mode: string; text: string; issues: { en: string; zh: string }[]; warnings: string[] }

const modes = ['t2va', 'i2va', 'l2va', 'fl2va', 'ref2va']

type Props = {
  inputs: AssistInputs
  /** seconds is the length the prompt was written for, which the caller may adopt. */
  onUse: (text: string, seconds: number) => void
  /** Set by the basic level: its feature decides the mode, so the mode field is hidden, and its text is the starting idea. */
  simple?: { mode: string; idea: string }
  blocked?: string // why the assistant cannot be opened yet
}

export function PromptAssistant({ inputs, onUse, simple, blocked }: Props) {
  const { t } = useApp()
  const [open, setOpen] = useState(false)
  return (
    <>
      <button type="button" disabled={!!blocked} onClick={() => setOpen(true)}>✨ {t('assist')}</button>
      {blocked && <small> {blocked}</small>}
      {/* Outside the job form, so that Enter in the dialog cannot queue a render. */}
      {open && createPortal(<Dialog inputs={inputs} simple={simple} onUse={(text, seconds) => { onUse(text, seconds); setOpen(false) }} onClose={() => setOpen(false)} />, document.body)}
    </>
  )
}

function Dialog({ inputs, simple, onUse, onClose }: Omit<Props, 'blocked'> & { onClose: () => void }) {
  const { t, lang } = useApp()
  const { data: llm } = useApi<Profiles>('/api/llm')
  const skill = useSkill()
  const [profile, setProfile] = useState('')
  const [mode, setMode] = useState(simple?.mode ?? '')
  const [idea, setIdea] = useState(simple?.idea ?? '')
  const [seconds, setSeconds] = useState(String(+(inputs.seconds ?? 124 / 24).toFixed(2)))
  const [text, setText] = useState('')
  const [feedback, setFeedback] = useState('')
  const [result, setResult] = useState<Result | null>(null)
  const [error, setError] = useState('')
  const abort = useRef<AbortController | null>(null)
  const [busy, setBusy] = useState(false)
  useEffect(() => () => abort.current?.abort(), [])

  const write = async (revise: boolean) => {
    const controller = new AbortController()
    abort.current = controller
    const previous = revise ? text : ''
    setBusy(true); setError(''); setResult(null); setText('')
    try {
      const res = await fetch('/api/prompt', {
        method: 'POST', signal: controller.signal, headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          profile, mode, idea, seconds: Number(seconds), previous, feedback: revise ? feedback : '',
          refs: (inputs.refs ?? []).filter(Boolean), refNotes: (inputs.refs ?? []).flatMap((r, i) => (r ? [inputs.refNotes?.[i] ?? ''] : [])), refmods: (inputs.refmods ?? []).filter(Boolean),
          firstFrame: inputs.firstFrame, lastFrame: inputs.lastFrame,
        }),
      })
      if (!res.ok) {
        const data = await res.json().catch(() => null)
        throw new Error((lang === 'zh' && data?.error?.message_zh) || data?.error?.message || res.statusText)
      }
      const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader()
      let buffer = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        const events = (buffer + value).split('\n\n')
        buffer = events.pop()!
        for (const event of events) {
          const data = JSON.parse(event.slice('data: '.length))
          if (data.delta) setText((x) => x + data.delta)
          if (data.result) { setResult(data.result); setText(data.result.text) }
          if (data.error) setError(lang === 'zh' ? data.error.message_zh : data.error.message)
        }
      }
    } catch (e) {
      if (!controller.signal.aborted) setError(errorText(e, lang))
      else if (previous) setText(previous)
    }
    setBusy(false)
  }

  const ready = skill.status?.installed && !!llm?.profiles.length
  return (
    <div className="modal">
      <div className="panel">
        <div className="row"><strong className="grow">{t('assist')}</strong><button type="button" className="x" onClick={onClose}>×</button></div>
        {skill.status && !skill.status.installed && <SkillInstall skill={skill} />}
        {llm && !llm.profiles.length && <p className="error">{t('noLLM')}</p>}
        <label className="field">{t('idea')}<textarea rows={4} autoFocus placeholder={t('ideaHint')} value={idea} onChange={(e) => setIdea(e.target.value)} /></label>
        <div className="grid">
          <label className="field">{t('llm')}
            <select value={profile} onChange={(e) => setProfile(e.target.value)}>
              <option value="">{t('default')}{llm?.default ? ` (${llm.default})` : ''}</option>
              {llm?.profiles.map((p) => <option key={p.name}>{p.name}</option>)}
            </select>
          </label>
          {!simple && (
            <label className="field">{t('promptMode')}
              <select value={mode} onChange={(e) => setMode(e.target.value)}>
                <option value="">{t('auto')}</option>
                {modes.map((m) => <option key={m} value={m}>{m.toUpperCase()}</option>)}
              </select>
            </label>
          )}
          <label className="field">{t('seconds')}<input type="number" min="1" max="600" step="0.01" value={seconds} onChange={(e) => setSeconds(e.target.value)} /></label>
        </div>
        <div className="row">
          {busy ? <button type="button" onClick={() => abort.current?.abort()}>{t('cancel')}</button>
            : <button type="button" className="primary" disabled={!ready || !idea.trim()} onClick={() => write(false)}>{t('writePrompt')}</button>}
          {busy && <span className="muted">{t('writing')}</span>}
        </div>
        {error && <p className="error">{error}</p>}
        {(text || result) && (
          <>
            <textarea rows={14} value={text} readOnly={busy} onChange={(e) => setText(e.target.value)} />
            {result && !busy && (
              <>
                <p className="muted">{!simple && `${result.mode.toUpperCase()} · `}{result.issues.length ? t('formatIssues') : t('formatOK')}</p>
                {result.issues.map((i) => <div className="error" key={i.en}>{lang === 'zh' ? i.zh : i.en}</div>)}
                {result.warnings.map((w) => <div className="muted" key={w}>{w}</div>)}
              </>
            )}
            {!busy && text && (
              <div className="row">
                <input className="grow" placeholder={t('feedback')} value={feedback} onChange={(e) => setFeedback(e.target.value)} />
                <button type="button" disabled={!feedback.trim()} onClick={() => write(true)}>{t('revise')}</button>
                <button type="button" className="primary" onClick={() => onUse(text, Number(seconds))}>{t('usePrompt')}</button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  )
}

function useSkill() {
  const { lang } = useApp()
  const { data, reload } = useApi<SkillStatus>('/api/skill')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const post = async (file?: File) => {
    setBusy(true); setError('')
    try {
      const res = await fetch('/api/skill', { method: 'POST', body: file ? await file.arrayBuffer() : undefined })
      const body = await res.json()
      if (!res.ok) throw new Error((lang === 'zh' && body.error.message_zh) || body.error.message)
    } catch (e) {
      setError(errorText(e, lang))
    }
    setBusy(false)
    reload()
  }
  return { status: data, busy, error, post }
}

function SkillInstall({ skill }: { skill: ReturnType<typeof useSkill> }) {
  const { t } = useApp()
  const input = useRef<HTMLInputElement>(null)
  const status = skill.status!
  return (
    <div className="item">
      <p>{t('skillNote')} <a href={status.license} target="_blank" rel="noreferrer">{t('licenseLink')}</a></p>
      {status.installed ? <span className="status installed">{t('installed')}</span> : (
        <>
          <div className="row wrap">
            <button type="button" className="primary" disabled={skill.busy} onClick={() => skill.post()}>{t('skillDownload')}</button>
            <button type="button" disabled={skill.busy} onClick={() => input.current?.click()}>{t('skillImport')}</button>
            <input ref={input} type="file" multiple hidden onChange={async (e) => { for (const f of Array.from(e.target.files ?? [])) await skill.post(f); e.target.value = '' }} />
          </div>
          <small>{status.missing.join(', ')} · {status.source}</small>
        </>
      )}
      {skill.error && <p className="error">{skill.error}</p>}
    </div>
  )
}

const blank: Profile = { name: '', format: 'openai', baseURL: '', model: '', maxTokens: 16000, vision: true }

/** System page card for LLM profiles and the skill. */
export function AssistSettings() {
  const { t, lang } = useApp()
  const skill = useSkill()
  const [llm, setLLM] = useState<Profiles | null>(null)
  const [message, setMessage] = useState('')
  useEffect(() => { api<Profiles>('/api/llm').then(setLLM, (e) => setMessage(errorText(e, lang))) }, [])
  if (!llm) return <div className="card">{message || '…'}</div>
  const set = (i: number, patch: Partial<Profile>) => setLLM({ ...llm, profiles: llm.profiles.map((p, j) => (i === j ? { ...p, ...patch } : p)) })
  const save = async (test?: string) => {
    setMessage('…')
    try {
      setLLM(await api<Profiles>('/api/llm', 'PUT', llm))
      if (test === undefined) return setMessage(t('saved'))
      const r = await api<{ reply: string }>('/api/llm/test', 'POST', { name: test })
      setMessage(`✓ ${test}: ${r.reply.slice(0, 60)}`)
    } catch (e) {
      setMessage(errorText(e, lang))
    }
  }
  return (
    <div className="card">
      <strong>{t('assistSettings')}</strong>
      <p className="muted">{t('assistPrivacy')}</p>
      {skill.status && <SkillInstall skill={skill} />}
      {llm.profiles.map((p, i) => (
        <div className="item" key={i}>
          <div className="grid">
            <label className="field">{t('profileName')}<input value={p.name} onChange={(e) => set(i, { name: e.target.value })} /></label>
            <label className="field">{t('apiFormat')}
              <select value={p.format} onChange={(e) => set(i, { format: e.target.value })}><option value="openai">OpenAI</option><option value="anthropic">Anthropic</option></select>
            </label>
            <label className="field">{t('baseURL')}<input placeholder={p.format === 'openai' ? 'https://api.openai.com/v1' : 'https://api.anthropic.com'} value={p.baseURL} onChange={(e) => set(i, { baseURL: e.target.value })} /></label>
            <label className="field">{t('modelName')}<input value={p.model} onChange={(e) => set(i, { model: e.target.value })} /></label>
            <label className="field">API Key<input type="password" autoComplete="new-password" placeholder={p.hasKey ? t('keyKept') : ''} value={p.apiKey ?? ''} onChange={(e) => set(i, { apiKey: e.target.value })} /></label>
            <label className="field">{t('maxTokens')}<input type="number" min="1" value={p.maxTokens} onChange={(e) => set(i, { maxTokens: Number(e.target.value) })} /></label>
          </div>
          <div className="row wrap">
            <label className="check"><input type="checkbox" checked={p.vision} onChange={(e) => set(i, { vision: e.target.checked })} />{t('vision')}</label>
            <label className="check"><input type="radio" checked={llm.default === p.name} onChange={() => setLLM({ ...llm, default: p.name })} />{t('default')}</label>
            {p.hasKey && <label className="check"><input type="checkbox" checked={!!p.clearKey} onChange={(e) => set(i, { clearKey: e.target.checked })} />{t('clearKey')}</label>}
            <button type="button" onClick={() => save(p.name.trim())}>{t('saveTest')}</button>
            <button type="button" onClick={() => setLLM({ ...llm, profiles: llm.profiles.filter((_, j) => j !== i) })}>{t('remove')}</button>
          </div>
        </div>
      ))}
      <div className="row">
        <button type="button" onClick={() => setLLM({ ...llm, profiles: [...llm.profiles, { ...blank }] })}>+ {t('addLLM')}</button>
        <button type="button" className="primary" onClick={() => save()}>{t('save')}</button>
        <span>{message}</span>
      </div>
    </div>
  )
}
