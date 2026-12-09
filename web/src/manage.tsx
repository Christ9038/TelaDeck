// Pages that inspect and manage: jobs, models, system, API service.
import { AssistSettings } from './assist'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, baseName, bytes, errorText, fileURL, kindOf, setDraft, useApi, useApp, type Job, type ModelFile } from './lib'
import { enhanceSummary, openTool, stageText } from './enhance'
import type { Key } from './i18n'

const Status = ({ status }: { status: string }) => {
  const { t } = useApp()
  return <span className={`status ${status}`}>{t(status as Key)}</span>
}

function Media({ path, thumb }: { path: string; thumb?: boolean }) {
  const kind = kindOf(path)
  if (kind === 'image') return <img src={fileURL(path)} loading="lazy" alt="" />
  if (kind === 'video') return <video src={fileURL(path)} controls={!thumb} muted={thumb} preload="metadata" />
  if (kind === 'audio') return <audio src={fileURL(path)} controls />
  return <span className="icon">📄</span>
}

export function Jobs() {
  const { t } = useApp()
  const { data } = useApi<Job[]>('/api/jobs', 2000)
  return (
    <>
      <h1>{t('jobs')}</h1>
      {data && !data.length && <p className="muted">{t('empty')}</p>}
      <div className="gallery">
        {data?.map((j) => (
          <Link to={`/jobs/${j.id}`} key={j.id} className="card job">
            <div className="shot">{j.outputs[0] ? <Media path={j.outputs[0]} thumb /> : <span className="icon">⏳</span>}</div>
            <div className="row"><Status status={j.status} /><small className="grow">{j.request.type}</small><small>{new Date(j.created * 1000).toLocaleString()}</small></div>
            <p>{j.request.type === 'enhance' ? enhanceSummary(j.request.params) : (j.request.params.prompt?.[0] ?? j.request.params.output?.[0] ?? j.id)}</p>
            {j.status === 'running' && <progress max="100" value={j.progress} />}
          </Link>
        ))}
      </div>
    </>
  )
}

const decode = (b64: string) => Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))

/** The parameters a result was made with, for copying or keeping. */
function Recipe({ job }: { job: Job }) {
  const { t } = useApp()
  const [copied, setCopied] = useState(false)
  const { type, params, extra } = job.request
  const json = JSON.stringify({ type, params, extra }, null, 2)
  const rows = Object.entries(params).filter(([k]) => k !== 'prompt')
  const prompt = params.prompt?.[0]
  return (
    <div className="card">
      <div className="row wrap">
        <strong className="grow">{t('genParams')}</strong>
        <button type="button" onClick={() => { navigator.clipboard?.writeText(json); setCopied(true); setTimeout(() => setCopied(false), 1500) }}>{copied ? t('copied') : t('copyParams')}</button>
        <button type="button" onClick={() => {
          const a = document.createElement('a')
          a.href = URL.createObjectURL(new Blob([json], { type: 'application/json' }))
          a.download = `${job.id}.json`
          a.click()
          URL.revokeObjectURL(a.href)
        }}>{t('saveParams')}</button>
      </div>
      {prompt && <p style={{ whiteSpace: 'pre-wrap' }}>{prompt}</p>}
      <table className="params"><tbody>
        {rows.map(([k, v]) => <tr key={k}><th>{k}</th><td>{v.map((x) => (x.length > 240 ? `${x.slice(0, 240)}…` : x)).join('\n')}</td></tr>)}
      </tbody></table>
      <small className="muted">{t('paramsNote')}</small>
    </div>
  )
}

export function JobDetail() {
  const { id = '' } = useParams()
  const { t, lang, refreshModels, level } = useApp()
  const navigate = useNavigate()
  const [job, setJob] = useState<Job>()
  const [missing, setMissing] = useState('')
  const box = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setJob(undefined)
    setMissing('')
    api<Job>(`/api/jobs/${id}`).then(setJob, (e) => setMissing(errorText(e, lang)))
    // Same geometry as the server's pseudo terminal, so the HUD redraws in place.
    const term = new Terminal({ cols: 110, rows: 40, fontSize: 12, convertEol: false, disableStdin: true, scrollback: 5000 })
    term.open(box.current!)
    const events = new EventSource(`/api/events?log=${encodeURIComponent(id)}`)
    events.addEventListener('reset', (e) => { term.reset(); term.write(decode(JSON.parse(e.data))) })
    events.addEventListener('log', (e) => term.write(decode(JSON.parse(e.data))))
    events.addEventListener('job', (e) => {
      const next: Job = JSON.parse(e.data)
      if (next.id === id) setJob(next)
    })
    return () => { events.close(); term.dispose() }
  }, [id, lang])

  const done = job && !['queued', 'running'].includes(job.status)
  useEffect(() => { if (done) refreshModels() }, [done, refreshModels])

  const reuse = () => {
    const { type, params, extra = [] } = job!.request
    if (type === 'enhance') {
      const kind = +(params['up-height']?.[0] ?? 0) > 0 ? 'upscale' : 'interpolate'
      const keep = { input: params.input[0], height: params['up-height']?.[0] ?? '0', model: params['up-model']?.[0] ?? '7b', passes: params['up-passes']?.[0] ?? 'auto',
        window: params['up-window']?.[0] ?? '1', overlap: params['up-overlap']?.[0] ?? '0', tile: params['up-tile']?.[0] ?? 'auto', seed: params['up-seed']?.[0] ?? '42',
        fps: params.fps?.[0] ?? '0', rifeModel: params['rife-model']?.[0] ?? 'rife-v4.26', uhd: params['rife-uhd']?.[0] === 'on', tta: params['rife-tta']?.[0] === 'on',
        crf: params.crf?.[0] ?? '16', preset: params.preset?.[0] ?? 'medium', keepAudio: params['keep-audio']?.[0] !== 'off', gpu: params.gpu?.[0] ?? '0' }
      setDraft(`enhance-${kind}`, keep)
      setDraft('tool', kind)
      return navigate(`/${kind}`)
    }
    const values = Object.fromEntries(Object.entries(params).filter(([k]) => k !== 'shots' && k !== 'guides')
      .map(([k, v]) => [k, ['ref', 'lora', 'quant', 'refmod'].includes(k) ? v : v[0]]))
    const state = { values, extra: extra.join('\n') }
    if (params.shots) { setDraft('storyboard', state); setDraft('shots', JSON.parse(params.shots[0])); return navigate('/storyboard') }
    if (params.guides) { setDraft('batch', state); setDraft('guides', params.guides); return navigate('/batch') }
    const page = type !== 'render' ? type : params.canvas ? 'inpaint' : 'generate'
    setDraft(page === 'generate' ? 'generate' : page, state)
    navigate(page === 'generate' ? '/' : `/${page}`)
  }
  const remove = async () => {
    if (!confirm(t('confirmDelete'))) return
    await api(`/api/jobs/${id}`, 'DELETE')
    navigate('/jobs')
  }

  return (
    <>
      <h1><Link to="/jobs">{t('jobs')}</Link> / <small>{id}</small></h1>
      {missing && <p className="error">{missing}</p>}
      {!!job?.outputs.length && (
        <div className="card">
          <strong>{t('outputs')}</strong>
          <div className="outputs">
            {job.outputs.map((o) => (
              <figure key={o}><Media path={o} /><figcaption>{baseName(o)} · <a href={fileURL(o, true)}>{t('download')}</a>
                {job.status === 'completed' && ['image', 'video'].includes(kindOf(o)) && (
                  <span className="row wrap">
                    <button type="button" onClick={() => openTool('upscale', o, level, navigate)}>{t('upscale')}</button>
                    {kindOf(o) === 'video' && <button type="button" onClick={() => openTool('interpolate', o, level, navigate)}>{t('interpolate')}</button>}
                  </span>
                )}
              </figcaption></figure>
            ))}
          </div>
        </div>
      )}
      {job && (
        <div className="card">
          <div className="row">
            <Status status={job.status} />
            <span className="grow">
              {job.steps > 0 && `step ${job.step}/${job.steps}`}
              {job.stage && stageText(job.stage, t, lang)}
              {job.started && ` · ${Math.max(0, (job.finished ?? Math.floor(Date.now() / 1000)) - job.started)}s`}
            </span>
            {!done && <button onClick={() => api(`/api/jobs/${id}/cancel`, 'POST')}>{t('cancel')}</button>}
            {level !== 'basic' && <button onClick={reuse}>{t('reuse')}</button>}
            {job.status !== 'running' && <button onClick={remove}>{t('delete')}</button>}
          </div>
          {job.status === 'running' && <progress max="100" value={job.progress} />}
          {job.error && <pre className="error">{job.error}</pre>}
          {job.command && level === 'expert' && <pre className="command">{job.command.join(' ')}</pre>}
          {job.executor === 'resident' && <p className="muted">{t('residentNote')}</p>}
        </div>
      )}
      {job && <Recipe job={job} />}
      <div className="card" hidden={job?.executor === 'resident'}>
        <strong>{t('terminal')}</strong>
        <div className="term" ref={box} />
      </div>
    </>
  )
}

type CatalogItem = { id: string; repo: string; file: string; set: string; ms?: string; url?: string; size: number; state: string; done: number; total: number; error?: string }

export function Models() {
  const { t, refreshModels } = useApp()
  const { data, reload } = useApi<{ installed: ModelFile[]; catalog: CatalogItem[]; dir: string }>('/api/models', 2000)
  const [source, setSource] = useState(() => localStorage.getItem('source') ?? 'huggingface')
  useEffect(() => { localStorage.setItem('source', source) }, [source])
  const onMS = source === 'modelscope'
  const act = async (id: string, cancel: boolean) => {
    await api('/api/models/download', 'POST', { id, source, cancel }).catch((e) => alert(e.message))
    reload()
  }
  const installed = data?.installed.length ?? 0
  useEffect(() => { refreshModels() }, [installed, refreshModels])
  return (
    <>
      <h1>{t('models')}</h1>
      <div className="card">
        <strong>{t('installed')}</strong> <code>{data?.dir}</code>
        <table><tbody>{data?.installed.map((m) => (
          <tr key={m.path}><td className="muted">{m.folder}</td><td title={m.path}>{m.name}</td><td>{bytes(m.size)}</td></tr>
        ))}</tbody></table>
        {data && !installed && <p className="muted">{t('empty')}</p>}
      </div>
      <div className="card">
        <strong>{t('catalog')}</strong>
        <div className="row wrap">
          <span>{t('source')}</span>
          {[['huggingface', 'Hugging Face'], ['modelscope', 'ModelScope (modelscope.cn)']].map(([value, label]) => (
            <label className="check" key={value}><input type="radio" checked={source === value} onChange={() => setSource(value)} />{label}</label>
          ))}
        </div>
        <p className="muted">{onMS ? t('msNote') : ''} {t('licenseNote')}</p>
        <table><tbody>{data?.catalog.map((c) => (
          <tr key={c.id}>
            <td className="muted">{c.set}</td>
            <td>{baseName(c.file)}<br />
              {onMS && !c.ms && !c.url ? <span className="muted">{t('notOnMS')}</span> : (
                <a href={c.url ? `https://github.com/${c.repo}` : onMS ? `https://modelscope.cn/models/${c.ms}` : `https://huggingface.co/${c.repo}`} target="_blank" rel="noreferrer">{c.url || !onMS ? c.repo : c.ms}</a>
              )}
              {onMS && c.ms && !c.url && c.ms !== c.repo && <span className="status"> {t('thirdParty')}</span>}
              {c.error && <div className="error">{c.error}</div>}
            </td>
            <td>{bytes(c.size)}</td>
            <td>
              <Status status={c.state} />
              {(c.state === 'downloading' || c.state === 'verifying') && <><progress max={c.total || 1} value={c.done} /><small>{bytes(c.done)}{c.total ? ` / ${bytes(c.total)}` : ''}</small></>}
            </td>
            <td>
              {['downloading', 'queued', 'verifying'].includes(c.state) ? <button onClick={() => act(c.id, true)}>{t('cancel')}</button>
                : c.state !== 'installed' && <button disabled={onMS && !c.ms && !c.url} onClick={() => act(c.id, false)}>{t('download')}</button>}
            </td>
          </tr>
        ))}</tbody></table>
      </div>
    </>
  )
}

type Settings = { env: Record<string, string>; resident: { enabled: boolean; port: number; args: string[] } }

function useSettings() {
  const { lang, t } = useApp()
  const [settings, setSettings] = useState<Settings>()
  const [message, setMessage] = useState('')
  useEffect(() => { api<Settings>('/api/settings').then(setSettings) }, [])
  const save = async () => {
    try {
      setSettings(await api<Settings>('/api/settings', 'PUT', settings))
      setMessage(t('saved'))
    } catch (e) {
      setMessage(errorText(e, lang))
    }
  }
  return { settings, setSettings, save, message }
}

export function SystemPage() {
  const { t, p, lang, system, schema, level } = useApp()
  const [device, setDevice] = useState('0')
  const { data, error, reload } = useApi<unknown>(`/api/doctor?device=${encodeURIComponent(device)}`)
  const { settings, setSettings, save, message } = useSettings()
  const gpu = (data as { gpu?: { name?: string; vram_total_mb?: number } } | undefined)?.gpu
  return (
    <>
      <h1>{t('system')}</h1>
      {level !== 'expert' && (
        <div className="card">
          <strong>{t('gpu')}</strong>
          {error ? <p className="error">{errorText(error, lang)}</p>
            : <p>{gpu ? [gpu.name, gpu.vram_total_mb && `${(gpu.vram_total_mb / 1024).toFixed(0)} GB`].filter(Boolean).join(' · ') : '…'}</p>}
        </div>
      )}
      {level === 'expert' && (
        <>
          <div className="card">
            <div className="row"><strong className="grow">{t('doctor')}</strong>
              <input type="number" min="0" value={device} onChange={(e) => setDevice(e.target.value)} style={{ width: 70 }} />
              <button onClick={reload}>{t('rerun')}</button></div>
            {error ? <p className="error">{errorText(error, lang)}</p> : <pre>{data ? JSON.stringify(data, null, 2) : '…'}</pre>}
          </div>
        </>
      )}
      <AssistSettings />
      {level === 'expert' && (
        <>
          <div className="card">
            <strong>{t('env')}</strong>
            <div className="grid">
              {settings && schema.env.map((e) => (
                <label className="field" key={e.k}>{p(e.l)} <code>{e.k}</code>
                  <input type={e.k === 'HF_TOKEN' ? 'password' : 'text'} value={settings.env[e.k] ?? ''} onChange={(ev) => setSettings({ ...settings, env: { ...settings.env, [e.k]: ev.target.value } })} />
                </label>
              ))}
            </div>
            <div className="row"><button className="primary" onClick={save}>{t('save')}</button><span>{message}</span></div>
          </div>
          <div className="card">
            <strong>{t('about')}</strong>
            <p>TelaDeck {system.teladeck} · {system.tela || 'tela ?'} · schema tela {schema.telaVersion}</p>
            <p className="muted">{system.telaPath} · {system.dataDir}</p>
            <p className="muted">{t('license')}</p>
          </div>
        </>
      )}
    </>
  )
}

const routes = [
  'GET /api/system', 'GET /api/schema', 'GET /api/doctor', 'GET|PUT /api/settings', 'GET|POST /api/jobs', 'GET|DELETE /api/jobs/{id}',
  'POST /api/jobs/{id}/cancel', 'GET /api/jobs/{id}/log', 'GET /api/events?log={id}', 'POST /api/preview', 'GET|POST|DELETE /api/files',
  'GET /api/file?path=', 'GET /api/models', 'POST /api/models/download', 'GET|DELETE /api/refmods', 'GET /api/resident', 'POST /api/resident/{restart|free}',
  'GET /health', 'POST /free', 'GET /v1/models[/{id}]', 'POST /v1/images/generations', 'POST /v1/images/edits', 'GET /v1/images/{id}/content',
  'POST|GET /v1/videos', 'GET|DELETE /v1/videos/{id}', 'GET /v1/videos/{id}/content', 'POST /render',
]

export function Service() {
  const { t, lang } = useApp()
  const { data, reload } = useApi<{ running: boolean; ready: boolean; health?: unknown; log: string }>('/api/resident', 2000)
  const { settings, setSettings, save, message } = useSettings()
  const [method, setMethod] = useState('GET')
  const [path, setPath] = useState('/health')
  const [body, setBody] = useState('{\n  "prompt": "Sunlit Milanese cafe portrait",\n  "frames": 73,\n  "seed": 42\n}')
  const [response, setResponse] = useState('')
  const [error, setError] = useState('')
  const action = async (a: string) => {
    setError('')
    await api(`/api/resident/${a}`, 'POST').catch((e) => setError(errorText(e, lang)))
    reload()
  }
  const send = async () => {
    setResponse('…')
    try {
      const res = await fetch(path, { method, headers: method === 'POST' ? { 'Content-Type': 'application/json' } : undefined, body: method === 'POST' ? body : undefined })
      const type = res.headers.get('Content-Type') ?? ''
      const text = type.includes('json') ? JSON.stringify(await res.json(), (k, v) => (k === 'b64_json' ? `${v.slice(0, 40)}…` : v), 2) : `${type} (${(await res.blob()).size} bytes)`
      setResponse(`${res.status}\n${text}`)
    } catch (e) {
      setResponse(String(e))
    }
  }
  return (
    <>
      <h1>{t('service')}</h1>
      <div className="card">
        <div className="row"><strong className="grow">{t('resident')}</strong>
          <span className={`status ${data?.ready ? 'completed' : data?.running ? 'running' : ''}`}>{t(data?.ready ? 'ready' : data?.running ? 'starting' : 'stopped')}</span></div>
        <p className="muted">{t('residentHelp')}</p>
        {settings && (
          <>
            <label className="check"><input type="checkbox" checked={settings.resident.enabled} onChange={(e) => setSettings({ ...settings, resident: { ...settings.resident, enabled: e.target.checked } })} />{t('enabled')}</label>
            <label className="field">{t('port')}<input type="number" value={settings.resident.port} onChange={(e) => setSettings({ ...settings, resident: { ...settings.resident, port: +e.target.value } })} /></label>
            <label className="field">{t('startArgs')}<textarea rows={4} placeholder={'--checkpoint=minimax-h3-ref2va-int4.safetensors\n--quant=dit=w4a8'}
              value={(settings.resident.args ?? []).join('\n')} onChange={(e) => setSettings({ ...settings, resident: { ...settings.resident, args: e.target.value.split('\n') } })} /></label>
          </>
        )}
        <div className="row">
          <button className="primary" onClick={() => { if (settings) settings.resident.args = (settings.resident.args ?? []).map((a) => a.trim()).filter(Boolean); save().then(reload) }}>{t('save')}</button>
          <button onClick={() => action('restart')}>{t('restart')}</button>
          <button onClick={() => action('free')}>{t('freeVram')}</button>
          <span>{message}</span>
        </div>
        {error && <p className="error">{error}</p>}
        {data?.health ? <pre>{JSON.stringify(data.health, null, 2)}</pre> : null}
        {data?.log && <pre>{data.log}</pre>}
      </div>
      <div className="card">
        <strong>{t('apiTitle')}</strong>
        <p className="muted">{t('authHelp')}</p>
        <ul className="routes">{routes.map((r) => <li key={r}><code>{r}</code></li>)}</ul>
        <strong>{t('tryIt')}</strong>
        <div className="row">
          <select value={method} onChange={(e) => setMethod(e.target.value)}>{['GET', 'POST', 'DELETE'].map((m) => <option key={m}>{m}</option>)}</select>
          <input className="grow" value={path} onChange={(e) => setPath(e.target.value.startsWith('/') ? e.target.value : `/${e.target.value}`)} />
          <button onClick={send}>{t('send')}</button>
        </div>
        {method === 'POST' && <textarea rows={6} value={body} onChange={(e) => setBody(e.target.value)} />}
        {response && <pre>{response}</pre>}
      </div>
    </>
  )
}
