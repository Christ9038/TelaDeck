// Pages that inspect and manage: jobs, models, system, API service.
import { AssistSettings } from './assist'
import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, baseName, bytes, errorText, fileURL, kindOf, setDraft, thumbURL, useApi, useApp, type Job, type ModelFile } from './lib'
import { duration, enhanceSummary, openTool, stageText } from './enhance'
import { estimateRender, isTransparent, jobKind, jobTitle, readStars, shortTime, shownOutputs, writeStars } from './jobinfo'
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

type Filter = 'all' | 'video' | 'image' | 'enhance' | 'stars'

/** A picture of a result: images as they are, videos by their first frame. */
function Thumb({ job }: { job: Job }) {
  const out = shownOutputs(job)[0]
  if (!out) return <span className="icon">{job.status === 'failed' ? '⚠️' : job.status === 'canceled' ? '✕' : '⏳'}</span>
  const kind = kindOf(out)
  if (kind === 'image') return <img src={fileURL(out)} loading="lazy" alt="" />
  if (kind === 'video') return <img src={thumbURL(out)} loading="lazy" alt="" onError={(e) => { e.currentTarget.replaceWith(Object.assign(document.createElement('span'), { className: 'icon', textContent: '🎬' })) }} />
  return <span className="icon">{kind === 'audio' ? '🎵' : '📄'}</span>
}

export function Jobs() {
  const { t } = useApp()
  const { data, reload } = useApi<Job[]>('/api/jobs', 2000)
  const [filter, setFilter] = useState<Filter>('all')
  const [query, setQuery] = useState('')
  const [stars, setStars] = useState(readStars)
  const [picking, setPicking] = useState(false)
  const [chosen, setChosen] = useState<Set<string>>(new Set())
  const jobs = data ?? []
  const running = jobs.filter((j) => j.status === 'running').length
  const waiting = jobs.filter((j) => j.status === 'queued').sort((a, b) => a.created - b.created).map((j) => j.id)
  const shown = jobs
    .filter((j) => (filter === 'all' ? true : filter === 'stars' ? stars.has(j.id) : jobKind(j) === filter))
    .filter((j) => !query.trim() || `${jobTitle(j)} ${j.request.params.prompt?.[0] ?? ''}`.toLowerCase().includes(query.trim().toLowerCase()))
  const star = (id: string) => {
    const next = new Set(stars)
    if (!next.delete(id)) next.add(id)
    setStars(next)
    writeStars(next)
  }
  const toggle = (id: string) => setChosen((old) => { const n = new Set(old); if (!n.delete(id)) n.add(id); return n })
  const removeChosen = async () => {
    if (!chosen.size || !confirm(`${t('confirmDelete')} (${chosen.size})`)) return
    for (const id of chosen) await api(`/api/jobs/${id}`, 'DELETE').catch(() => {})
    setChosen(new Set())
    setPicking(false)
    reload()
  }
  const filters: Filter[] = ['all', 'video', 'image', 'enhance', 'stars']
  const names: Record<Filter, Key> = { all: 'filterAll', video: 'filterVideo', image: 'filterImage', enhance: 'filterEnhance', stars: 'filterStars' }
  return (
    <>
      <h1>{t('jobs')}</h1>
      <div className="row wrap toolbar">
        <div className="segmented">
          {filters.map((f) => <button type="button" key={f} className={f === filter ? 'primary' : ''} aria-pressed={f === filter} onClick={() => setFilter(f)}>{t(names[f])}</button>)}
        </div>
        <input className="search" type="search" placeholder={t('searchJobs')} value={query} onChange={(e) => setQuery(e.target.value)} />
        <span className="grow" />
        {picking ? (
          <>
            <button type="button" className="danger" disabled={!chosen.size} onClick={removeChosen}>{t('deleteChosen')} ({chosen.size})</button>
            <button type="button" onClick={() => { setPicking(false); setChosen(new Set()) }}>{t('cancel')}</button>
          </>
        ) : <button type="button" onClick={() => setPicking(true)}>{t('select')}</button>}
      </div>
      {data && !data.length && <p className="muted">{t('empty')}</p>}
      {data && !!data.length && !shown.length && <p className="muted">{t('noMatches')}</p>}
      <div className="gallery">
        {shown.map((j) => {
          const ahead = j.status === 'queued' ? running + waiting.indexOf(j.id) : 0
          return (
            <div key={j.id} className={`card job${chosen.has(j.id) ? ' chosen' : ''}`}>
              <Link to={`/jobs/${j.id}`} className="job-link" onClick={(e) => { if (picking) { e.preventDefault(); if (j.status !== 'running') toggle(j.id) } }}>
                <div className="shot"><Thumb job={j} /></div>
                <div className="row wrap meta">
                  <Status status={j.status} />
                  {j.status === 'queued' && ahead > 0 && <small>{t('ahead').replace('{n}', String(ahead))}</small>}
                  <small className="grow" />
                  <small>{shortTime(j.created)}</small>
                </div>
                <p className="title">{jobTitle(j)}</p>
                {j.status === 'running' && <progress max="100" value={j.progress} />}
              </Link>
              {picking ? <input type="checkbox" className="pick-box" disabled={j.status === 'running'} checked={chosen.has(j.id)} onChange={() => toggle(j.id)} />
                : <button type="button" className={`star${stars.has(j.id) ? ' on' : ''}`} title={t('filterStars')} onClick={() => star(j.id)}>{stars.has(j.id) ? '★' : '☆'}</button>}
            </div>
          )
        })}
      </div>
    </>
  )
}

const decode = (b64: string) => Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))

/** The parameters a result was made with, for reading, copying or keeping. */
function Recipe({ job }: { job: Job }) {
  const { t } = useApp()
  const [copied, setCopied] = useState(false)
  const [open, setOpen] = useState(false)
  const { type, params, extra } = job.request
  const json = JSON.stringify({ type, params, extra }, null, 2)
  const rows = Object.entries(params).filter(([k]) => k !== 'prompt')
  const prompt = params.prompt?.[0]
  const long = !!prompt && (prompt.length > 420 || prompt.split('\n').length > 6)
  const one = (k: string) => params[k]?.[0]
  const frames = +(one('frames') ?? 0)
  const facts: [Key, string][] = type === 'render' ? [
    ...(one('size') ? [['factSize', one('size')!.replace('x', '×')] as [Key, string]] : []),
    ...(frames > 1 ? [['factLength', `${(frames / 24).toFixed(1)} s`] as [Key, string]] : []),
    ...(one('seed') ? [['factSeed', one('seed')!] as [Key, string]] : []),
    ...(one('checkpoint') ? [['factModel', one('checkpoint')!.replace(/\.safetensors$/, '')] as [Key, string]] : []),
    ...(params.lora?.length ? [['factLora', String(params.lora.length)] as [Key, string]] : []),
  ] : []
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
      {!!facts.length && <div className="facts">{facts.map(([k, v]) => <span key={k}><small>{t(k)}</small> {v}</span>)}</div>}
      {prompt && <p className={long && !open ? 'prompt clamp' : 'prompt'}>{prompt}</p>}
      {long && <button type="button" className="link" onClick={() => setOpen(!open)}>{open ? t('collapse') : t('expand')}</button>}
      <details>
        <summary>{t('allParams')}</summary>
        <table className="params"><tbody>
          {rows.map(([k, v]) => <tr key={k}><th>{k}</th><td>{v.map((x) => (x.length > 240 ? `${x.slice(0, 240)}…` : x)).join('\n')}</td></tr>)}
        </tbody></table>
      </details>
      <small className="muted">{t('paramsNote')}</small>
    </div>
  )
}

/** Original and result of an upscale or interpolation, to see what changed. */
function Compare({ job }: { job: Job }) {
  const { t } = useApp()
  const input = job.request.params.input?.[0]
  const out = shownOutputs(job)[0]
  const video = useRef<HTMLVideoElement>(null)
  const resume = useRef({ time: 0, playing: false })
  const [pos, setPos] = useState(50)
  const [original, setOriginal] = useState(false)
  if (!input || !out || job.status !== 'completed' || kindOf(out) !== kindOf(input)) return null
  if (kindOf(out) === 'image') {
    return (
      <div className="card">
        <strong>{t('compare')}</strong>
        <div className="compare">
          <img src={fileURL(out)} alt="" />
          <img className="before" src={fileURL(input)} alt="" style={{ clipPath: `inset(0 ${100 - pos}% 0 0)` }} />
          <span className="handle" style={{ left: `${pos}%` }} />
        </div>
        <input type="range" min="0" max="100" value={pos} onChange={(e) => setPos(Number(e.target.value))} aria-label={t('compare')} />
        <div className="row"><small>{t('original')}</small><span className="grow" /><small>{t('result')}</small></div>
      </div>
    )
  }
  const flip = (next: boolean) => {
    const v = video.current
    if (v) resume.current = { time: v.currentTime, playing: !v.paused }
    setOriginal(next)
  }
  return (
    <div className="card">
      <strong>{t('compare')}</strong>
      <div className="segmented">
        <button type="button" className={original ? 'primary' : ''} onClick={() => flip(true)}>{t('original')}</button>
        <button type="button" className={original ? '' : 'primary'} onClick={() => flip(false)}>{t('result')}</button>
      </div>
      <video ref={video} src={fileURL(original ? input : out)} controls preload="metadata"
        onLoadedMetadata={(e) => { e.currentTarget.currentTime = resume.current.time; if (resume.current.playing) e.currentTarget.play().catch(() => {}) }} />
    </div>
  )
}

export function JobDetail() {
  const { id = '' } = useParams()
  const { t, lang, refreshModels, level, setLevel } = useApp()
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
  // The queue and what past runs cost, only while there is something to wait for.
  const history = useApi<Job[]>('/api/jobs', job && !done ? 4000 : 0).data
  const ahead = job?.status === 'queued' && history
    ? history.filter((j) => j.status === 'running' || (j.status === 'queued' && j.created < job.created)).length : 0
  const estimate = job && job.request.type === 'render' ? estimateRender(history, job.request.params) : 0
  useEffect(() => { if (done) refreshModels() }, [done, refreshModels])

  const reuse = () => {
    const { type, params, extra = [] } = job!.request
    if (level === 'basic' && type !== 'enhance') setLevel('advanced') // the form with every parameter
    if (type === 'enhance') {
      const kind = +(params['up-height']?.[0] ?? 0) > 0 || !+(params.fps?.[0] ?? 0) ? 'upscale' : 'interpolate'
      const keep = { input: params.input[0], height: params['up-height']?.[0] ?? '0', model: params['up-model']?.[0] ?? 'relayvsr',
        detail: params['up-detail']?.[0] ?? '1', colorFix: params['up-color-fix']?.[0] ?? 'lab', batch: params['up-batch']?.[0] ?? '0',
        overlap: params['up-overlap']?.[0] ?? '0', tile: params['up-tile']?.[0] ?? 'auto', seed: params['up-seed']?.[0] ?? '42', vram: params['up-vram']?.[0] ?? 'auto',
        fps: params.fps?.[0] ?? '0', rifeModel: params['rife-model']?.[0] ?? 'rife-v4.26', uhd: params['rife-uhd']?.[0] === 'on', tta: params['rife-tta']?.[0] === 'on',
        crf: params.crf?.[0] ?? '16', preset: params.preset?.[0] ?? 'medium', keepAudio: params['keep-audio']?.[0] !== 'off', gpu: params.gpu?.[0] ?? '0',
        matte: params.matte?.[0] === 'on', matteBg: params['matte-bg']?.[0] ?? '#00FF00', matteOut: params['matte-out']?.[0] ?? 'green,webm' }
      setDraft(`enhance-${kind}`, keep)
      setDraft('tool', kind)
      return navigate(level === 'basic' ? '/' : `/${kind}`)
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
  const again = async () => {
    const r = job!.request
    try {
      const next = await api<Job>('/api/jobs', 'POST', { type: r.type, params: { ...r.params, seed: ['-1'] }, extra: r.extra })
      navigate(`/jobs/${next.id}`)
    } catch (e) {
      alert(errorText(e, lang))
    }
  }
  // A run stopped at a step leaves its latent; the same settings from that step finish it.
  const stopStep = job?.request.params['stop-after-step']?.[0]
  const latent = job?.outputs.find((o) => baseName(o) === 'latent.safetensors')
  const canContinue = job?.status === 'completed' && job.request.type === 'render' && !!stopStep
  const resume = async () => {
    const r = job!.request
    const { 'stop-after-step': _stop, ...rest } = r.params
    try {
      const next = await api<Job>('/api/jobs', 'POST', { type: r.type, params: { ...rest, canvas: [latent!], 'resume-step': [stopStep!] }, extra: r.extra })
      navigate(`/jobs/${next.id}`)
    } catch (e) {
      alert(errorText(e, lang))
    }
  }
  const saveTemplate = async () => {
    const name = prompt(t('templateName'), '')?.trim()
    if (!name) return
    try {
      await api(`/api/templates/${encodeURIComponent(name)}`, 'PUT', { job: id })
      navigate('/api')
    } catch (e) {
      alert(errorText(e, lang))
    }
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
            {shownOutputs(job).map((o) => (
              <figure key={o}><Media path={o} /><figcaption>{baseName(o)} · <a href={fileURL(o, true)}>{t('download')}</a>
                {job.status === 'completed' && !isTransparent(o) && baseName(o) !== 'preview.mp4' && ['image', 'video'].includes(kindOf(o)) && (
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
            {canContinue && latent && <button className="primary" onClick={resume}>{t('continueFrom').replace('{n}', stopStep!)}</button>}
            {done && job.request.type === 'render' && !job.request.params.guides && <button className={canContinue && latent ? '' : 'primary'} onClick={again}>{t('again')}</button>}
            {done && job.status === 'completed' && !job.request.params.guides && job.request.type !== 'pull' && <button onClick={saveTemplate}>{t('saveTemplate')}</button>}
            {done && job.request.type !== 'pull' && <button onClick={reuse}>{t(level === 'basic' && job.request.type !== 'enhance' ? 'editAdvanced' : 'reuse')}</button>}
            {job.status !== 'running' && <button onClick={remove}>{t('delete')}</button>}
          </div>
          {canContinue && <p className="muted">{latent ? t('stoppedAt').replace('{n}', stopStep!).replace('{total}', job.request.params.steps?.[0] ?? '?') : t('noLatent')}</p>}
          {job.status === 'queued' && <p className="muted">{ahead > 0 ? t('ahead').replace('{n}', String(ahead)) : t('nextUp')}</p>}
          {!done && estimate > 0 && <p className="muted">{t('estTotal')}: {duration(estimate, t)} · {t('estNote')}</p>}
          {job.status === 'running' && <progress max="100" value={job.progress} />}
          {job.error && <pre className="error">{job.error}</pre>}
          {job.command && level === 'expert' && <pre className="command">{job.command.join(' ')}</pre>}
          {job.executor === 'resident' && <p className="muted">{t('residentNote')}</p>}
        </div>
      )}
      {job && <Compare job={job} />}
      {job && <Recipe job={job} />}
      <div className="card" hidden={job?.executor === 'resident'}>
        <strong>{t('terminal')}</strong>
        <div className="term" ref={box} />
      </div>
    </>
  )
}

type CatalogItem = { id: string; repo: string; file: string; set: string; ms?: string; url?: string; size: number; state: string; done: number; total: number; error?: string }

type RecipeInfo = {
  name: string; description: string; license?: string; licenseUrl?: string
  components: { name: string; auto?: Record<string, string>; variants: { format: string; size: string; file: string; default?: boolean }[] }[]
}

/** The recipes of `tela pull`: a named set of weight files, fetched and checked by tela itself. */
function Recipes() {
  const { t, lang } = useApp()
  const navigate = useNavigate()
  const { data } = useApi<{ supported: boolean; recipes: RecipeInfo[] }>('/api/models/recipes')
  const [gpu, setGpu] = useState('auto')
  if (!data?.supported || !data.recipes.length) return null
  const pull = async (name: string) => {
    try {
      const job = await api<Job>('/api/jobs', 'POST', { type: 'pull', params: { recipe: [name], gpu: [gpu] } })
      navigate(`/jobs/${job.id}`)
    } catch (e) {
      alert(errorText(e, lang))
    }
  }
  return (
    <div className="card">
      <strong>{t('pullRecipes')}</strong>
      <p className="muted">{t('recipesHelp')}</p>
      <div className="row wrap">
        <span>{t('recipeGpu')}</span>
        {[['auto', t('recipeGpuAuto')], ['off', t('recipeGpuOff')]].map(([value, label]) => (
          <label className="check" key={value}><input type="radio" checked={gpu === value} onChange={() => setGpu(value)} />{label}</label>
        ))}
      </div>
      {data.recipes.map((r) => (
        <div key={r.name} className="recipe">
          <div className="row">
            <strong className="grow">{r.name}</strong>
            <button className="primary" onClick={() => pull(r.name)}>{t('download')}</button>
          </div>
          <p className="muted">{r.description}</p>
          {r.license && <small>{t('recipeLicense')}: {r.licenseUrl ? <a href={r.licenseUrl} target="_blank" rel="noreferrer">{r.license}</a> : r.license}</small>}
          <table><tbody>{r.components.map((c) => (
            <tr key={c.name}>
              <td className="muted">{c.name}</td>
              <td>{c.variants.map((v) => `${v.format} ${v.size}${v.default ? ' ★' : ''}`).join(' · ')}
                {gpu === 'auto' && c.auto && <small className="muted"><br />{t('recipeAuto')}: {Object.entries(c.auto).map(([k, v]) => `${k}=${v}`).join(', ')}</small>}</td>
            </tr>
          ))}</tbody></table>
        </div>
      ))}
    </div>
  )
}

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
      <Recipes />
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

/** The value of --name or --name=value among the start arguments: undefined when absent, '' for the bare flag. */
export const argValue = (args: string[], name: string) => {
  const hit = args.map((a) => a.trim()).find((a) => a === name || a.startsWith(`${name}=`))
  return hit === undefined ? undefined : hit.slice(name.length + 1)
}
/** The start arguments without --name, plus --name or --name=value when value is not null. */
export const withArg = (args: string[], name: string, value: string | null) => [
  ...args.filter((a) => a.trim() !== name && !a.trim().startsWith(`${name}=`)),
  ...(value === null ? [] : [value === '' ? name : `${name}=${value}`]),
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
            <label className="check"><input type="checkbox" checked={argValue(settings.resident.args ?? [], '--start-free') !== undefined}
              onChange={(e) => setSettings({ ...settings, resident: { ...settings.resident, args: withArg(settings.resident.args ?? [], '--start-free', e.target.checked ? '' : null) } })} />{t('startFree')}</label>
            <small className="muted">{t('startFreeHelp')}</small>
            <label className="field">{t('idleUnload')}<input type="number" min="0" placeholder="0" style={{ width: 140 }}
              value={argValue(settings.resident.args ?? [], '--idle-unload-seconds') ?? ''}
              onChange={(e) => setSettings({ ...settings, resident: { ...settings.resident, args: withArg(settings.resident.args ?? [], '--idle-unload-seconds', e.target.value === '' || +e.target.value <= 0 ? null : String(Math.floor(+e.target.value))) } })} /></label>
            <small className="muted">{t('idleUnloadHelp')}</small>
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

type Template = { name: string; description?: string; type: string; params: Record<string, string[]>; updated: number }

/** Reusable parameter sets, and how a program pushes work to them. */
export function ApiPage() {
  const { t, system } = useApp()
  const { data, reload } = useApi<Template[]>('/api/templates', 5000)
  const origin = location.origin
  const [copied, setCopied] = useState('')
  const copy = (key: string, text: string) => { navigator.clipboard?.writeText(text); setCopied(key); setTimeout(() => setCopied(''), 1500) }
  const header = `-H "Authorization: Bearer $TELADECK_TOKEN"`
  const sample = (tpl: Template) => {
    const refs = tpl.params.ref?.length ? ',\n    "ref": ["person.png"]' : ''
    const first = tpl.params['first-frame']?.length ? ',\n    "first_frame": "person.png"' : ''
    const audio = tpl.params.audio?.[0] && !['forced', 'generate', 'none'].includes(tpl.params.audio[0]) ? ',\n    "audio": "speech.wav"' : ''
    return `curl ${origin}/api/templates/${encodeURIComponent(tpl.name)}/run ${header} \\\n  -d '{"runs": [\n  {"prompt": "first idea"${refs}${first}${audio}},\n  {"prompt": "second idea"${refs}${first}${audio}}\n]}'`
  }
  const remove = async (name: string) => {
    if (!confirm(t('confirmDelete'))) return
    await api(`/api/templates/${encodeURIComponent(name)}`, 'DELETE').catch(() => {})
    reload()
  }
  const upload = `curl ${origin}/api/files ${header} -F file=@person.png`
  return (
    <>
      <h1>{t('api')}</h1>
      <div className="card">
        <p>{t('apiIntro')}</p>
        <ol>
          <li>{t('apiStep1')}</li>
          <li>{t('apiStep2')}</li>
          <li>{t('apiStep3')}</li>
        </ol>
        <p className="muted">{t('apiToken')} <code>{system.dataDir}/token</code></p>
      </div>
      <div className="card">
        <div className="row"><strong className="grow">{t('apiUpload')}</strong><button type="button" onClick={() => copy('up', upload)}>{copied === 'up' ? t('copied') : t('copyParams')}</button></div>
        <pre className="command">{upload}</pre>
        <small className="muted">{t('apiUploadNote')}</small>
      </div>
      {data && !data.length && <p className="muted">{t('apiNoTemplates')}</p>}
      {data?.map((tpl) => (
        <div className="card" key={tpl.name}>
          <div className="row wrap">
            <strong className="grow">{tpl.name}</strong>
            <small>{tpl.type} · {tpl.params.checkpoint?.[0]?.replace(/\.safetensors$/, '') ?? ''}</small>
            <button type="button" onClick={() => copy(tpl.name, sample(tpl))}>{copied === tpl.name ? t('copied') : t('copyParams')}</button>
            <button type="button" onClick={() => remove(tpl.name)}>{t('delete')}</button>
          </div>
          {tpl.params.prompt?.[0] && <p className="prompt clamp muted">{tpl.params.prompt[0]}</p>}
          <pre className="command">{sample(tpl)}</pre>
        </div>
      ))}
      <div className="card">
        <strong>{t('apiRef')}</strong>
        <table className="params"><tbody>
          <tr><th>runs</th><td>{t('apiRuns')}</td></tr>
          <tr><th>count</th><td>{t('apiCount')}</td></tr>
          <tr><th>prompt, ref, first_frame, last_frame, audio, seed, frames, size…</th><td>{t('apiAny')}</td></tr>
          <tr><th>null</th><td>{t('apiNull')}</td></tr>
        </tbody></table>
        <p className="muted">{t('apiResult')}</p>
      </div>
    </>
  )
}
