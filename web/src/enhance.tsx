// Upscaling (SeedVR2) and frame interpolation (RIFE): two cards that post-process
// a finished video or image. The beginner level offers a few tested combinations;
// the others expose the parameters.
import { useEffect, useState } from 'react'
import { useNavigate, type NavigateFunction } from 'react-router-dom'
import { PathInput } from './fields'
import type { Key } from './i18n'
import { api, baseName, bytes, errorText, fileURL, getDraft, kindOf, setDraft, useApi, useApp, useDraft, type Job, type Level } from './lib'

export type Tool = 'upscale' | 'interpolate'
export const tools: { id: Tool; icon: string }[] = [{ id: 'upscale', icon: '🔍' }, { id: 'interpolate', icon: '🎞️' }]

type Media = { width: number; height: number; fps: number; frames: number; image: boolean; audio?: string }
type Status = { ffmpeg: boolean; sdcli: string; rife: string; rifeModels: string[]; weights: Record<string, boolean>; toolsDir: string }
type CatalogItem = { id: string; file: string; ms?: string; url?: string; size: number; state: string; done: number; total: number; error?: string }

type State = {
  input: string; height: string; model: string; passes: string; window: string; overlap: string; tile: string; seed: string
  fps: string; rifeModel: string; uhd: boolean; tta: boolean; crf: string; preset: string; keepAudio: boolean; gpu: string
}
const base: State = {
  input: '', height: '0', model: '7b', passes: 'auto', window: '1', overlap: '0', tile: 'auto', seed: '42',
  fps: '0', rifeModel: 'rife-v4.26', uhd: false, tta: false, crf: '16', preset: 'medium', keepAudio: true, gpu: '0',
}
const initial: Record<Tool, State> = { upscale: { ...base, height: '1440' }, interpolate: { ...base, fps: '60' } }

/** Opens a card with a file already chosen, e.g. from a finished job. */
export function openTool(kind: Tool, input: string, level: Level, navigate: NavigateFunction) {
  setDraft(`enhance-${kind}`, { ...(getDraft<State>(`enhance-${kind}`) ?? initial[kind]), input })
  setDraft('tool', kind)
  navigate(level === 'basic' ? '/' : `/${kind}`)
}

// Tested combinations for the beginner level.
const upscalePresets: { key: Key; height: string; model: string }[] = [
  { key: 'enhPresetFast', height: '1080', model: '7b' },
  { key: 'enhPresetBalanced', height: '1440', model: '7b' },
  { key: 'enhPresetUltra', height: '2160', model: '7b' },
  { key: 'enhPresetCrisp', height: '1440', model: '7b-sharp' },
]
const interpolatePresets: { key: Key; fps: string }[] = [
  { key: 'enhPresetSmooth', fps: '48' }, { key: 'enhPresetSilky', fps: '60' }, { key: 'enhPresetHigh', fps: '120' },
]
const heights = ['1080', '1440', '1728', '2160']
const fpsChoices = ['48', '60', '72', '120']
const modelNames: Record<string, Key> = { '7b': 'enhModel7b', '7b-sharp': 'enhModel7bSharp', '3b': 'enhModel3b' }
const weightFiles: Record<string, string> = {
  vae: 'seedvr2_ema_vae_fp16.safetensors', '7b': 'seedvr2_7b_int8_convrot.safetensors',
  '7b-sharp': 'seedvr2_7b_sharp_int8_convrot.safetensors', '3b': 'seedvr2_3b_int8_convrot.safetensors',
}

const even = (n: number) => Math.max(Math.round(n / 2) * 2, 2)

/** The same sizing rules as the server's plan. */
export function plan(m: Media, height: number, passes: string, fps: number) {
  const steps: [number, number][] = []
  let outW = m.width
  let outH = m.height
  let problem: Key | '' = ''
  if (height > 0) {
    if (height <= m.height) problem = 'enhSmaller'
    const ratio = height / m.height
    const w = even(m.width * ratio)
    if (w > 4096) problem = 'enhTooWide'
    const two = passes === '2' || (passes !== '1' && ratio > 2)
    if (two && ratio > 1.1) {
      const f = ratio > 2 ? 2 : Math.sqrt(ratio)
      steps.push([even(m.width * f), even(m.height * f)])
    }
    steps.push([w, even(height)])
    outW = w
    outH = even(height)
  }
  const frames = m.frames
  let framesOut = frames
  if (fps > 0) {
    if (m.image) problem = 'enhImageFps'
    else if (fps <= m.fps * 1.05) problem = 'enhSlower'
    else framesOut = Math.round((frames * fps) / m.fps)
  }
  return { steps, outW, outH, frames, framesOut, problem }
}

/**
 * Rough seconds on an RTX 4080 SUPER, from measurements: SeedVR2 7B takes about
 * 1.3 µs per output pixel and frame (twice that when 4K needs tiled decoding,
 * three times with a temporal window), RIFE about 0.07 µs.
 */
export function estimate(p: ReturnType<typeof plan>, window: number) {
  let s = 8
  for (const [w, h] of p.steps) s += p.frames * w * h * 1.3e-6 * (w * h > 5.76e6 ? 2 : 1) * (window > 1 ? 3 : 1) + 10
  if (p.framesOut !== p.frames) s += p.framesOut * p.outW * p.outH * 7e-8 + 3
  return s + p.framesOut * 0.02
}

/** The most frame folders on disk at once, as the server counts it. */
function diskBytes(m: Media, p: ReturnType<typeof plan>) {
  const png = (w: number, h: number, n: number) => n * w * h * 3 * 0.7
  const sizes = [png(m.width, m.height, p.frames), ...p.steps.map(([w, h]) => png(w, h, p.frames))]
  if (p.framesOut !== p.frames) sizes.push(png(p.outW, p.outH, p.framesOut))
  return Math.max(...sizes.map((x, i) => x + (sizes[i + 1] ?? 0)))
}

export function duration(seconds: number, t: (k: Key) => string) {
  if (seconds < 90) return `${t('enhAbout')} ${Math.max(1, Math.round(seconds))} ${t('enhSec')}`
  if (seconds < 5400) return `${t('enhAbout')} ${Math.round(seconds / 60)} ${t('enhMin')}`
  return `${t('enhAbout')} ${(seconds / 3600).toFixed(1)} ${t('enhHour')}`
}

/** One line for the gallery and the job page. */
export function enhanceSummary(params: Record<string, string[]>) {
  const parts: string[] = []
  if (+(params['up-height']?.[0] ?? 0) > 0) parts.push(`${params['up-height'][0]}p`)
  if (+(params.fps?.[0] ?? 0) > 0) parts.push(`${params.fps[0]} fps`)
  return `${baseName(params.input?.[0] ?? '')} → ${parts.join(' · ')}`
}

/** "upscale:1/2:4/10" in words. */
export function stageText(stage: string, t: (k: Key) => string, lang: string) {
  const [name, pass, run] = stage.split(':')
  if (name === 'upscale') {
    const word = (n: string, key: Key) => (lang === 'zh' ? `第 ${n} ${t(key)}` : `${t(key)} ${n}`)
    return [t('enhStageUpscale'), pass && word(pass, 'enhPass'), run && word(run, 'enhRun')].filter(Boolean).join(' · ')
  }
  const key = ({ extract: 'enhStageExtract', interpolate: 'enhStageInterpolate', encode: 'enhStageEncode' } as Record<string, Key>)[name]
  return key ? t(key) : stage
}

function Chips<T extends string>({ label, options, value, onChange, name, note }: {
  label: string; options: readonly T[]; value: T; onChange: (v: T) => void; name?: (v: T) => string; note?: string
}) {
  return (
    <div className="field">
      <span>{label}</span>
      <div className="segmented">
        {options.map((o) => <button type="button" key={o} className={o === value ? 'primary' : ''} aria-pressed={o === value} onClick={() => onChange(o)}>{name ? name(o) : o}</button>)}
      </div>
      {note && <small>{note}</small>}
    </div>
  )
}

const busyStates = ['queued', 'downloading', 'verifying']

/** What is still missing for this request, with a button to fetch it. */
function Needs({ status, catalog, reload, files, source, setSource }: {
  status: Status; catalog: CatalogItem[]; reload: () => void; files: string[]; source: string; setSource: (s: string) => void
}) {
  const { t, lang } = useApp()
  const items = catalog.filter((c) => files.includes(baseName(c.file)) && c.state !== 'installed')
  if (!items.length) return null
  const busy = items.filter((c) => busyStates.includes(c.state))
  const total = items.reduce((n, c) => n + c.size, 0)
  const done = items.reduce((n, c) => n + (c.state === 'verifying' ? c.size : c.done), 0)
  const unavailable = source === 'modelscope' && items.some((c) => !c.ms && !c.url)
  const run = async (cancel: boolean) => {
    try {
      for (const c of cancel ? busy : items.filter((x) => !busyStates.includes(x.state))) await api('/api/models/download', 'POST', { id: c.id, source, cancel })
    } catch (e) {
      alert(errorText(e, lang))
    }
    reload()
  }
  return (
    <div className="item">
      <p>{t('needDownload')} {bytes(total)} · {items.length}</p>
      {busy.length > 0 ? (
        <>
          <progress max={total || 1} value={done} />
          <div className="row"><small className="grow">{bytes(done)} / {bytes(total)}</small><button type="button" onClick={() => run(true)}>{t('cancel')}</button></div>
        </>
      ) : (
        <div className="row wrap">
          <select style={{ width: 'auto' }} value={source} onChange={(e) => setSource(e.target.value)}>
            <option value="huggingface">Hugging Face</option><option value="modelscope">ModelScope</option>
          </select>
          <button type="button" className="primary" disabled={unavailable} onClick={() => run(false)}>{t('downloadAll')}</button>
          {unavailable && <small>{t('notOnMS')}</small>}
        </div>
      )}
      {items.map((c) => c.error && <div className="error" key={c.id}>{baseName(c.file)}: {c.error}</div>)}
      <small>{t('licenseNote')}</small>
      <small className="muted"> {status.toolsDir}</small>
    </div>
  )
}

export function Enhance({ kind, embedded }: { kind: Tool; embedded?: boolean }) {
  const { t, lang, level } = useApp()
  const [s, setState] = useDraft<State>(`enhance-${kind}`, initial[kind])
  const set = (patch: Partial<State>) => setState((old) => ({ ...old, ...patch }))
  const [source, setSource] = useState(() => localStorage.getItem('source') ?? 'huggingface')
  useEffect(() => { localStorage.setItem('source', source) }, [source])
  const status = useApi<Status>('/api/enhance/status', 4000)
  const models = useApi<{ catalog: CatalogItem[] }>('/api/models', 2000)
  const [media, setMedia] = useState<Media>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const submitJob = useJobSubmit()

  useEffect(() => {
    setMedia(undefined)
    setError('')
    if (!s.input) return
    let live = true
    api<Media>(`/api/enhance/probe?path=${encodeURIComponent(s.input)}`).then((m) => live && setMedia(m), (e) => live && setError(errorText(e, lang)))
    return () => { live = false }
  }, [s.input, lang])

  const up = kind === 'upscale'
  const height = up ? Number(s.height) || 0 : 0
  const fps = Number(s.fps) || 0
  const image = kindOf(s.input) === 'image'
  const p = media ? plan(media, height, s.passes, image ? 0 : fps) : undefined
  const seconds = p ? estimate(p, Number(s.window) || 1) : 0
  const disk = media && p ? diskBytes(media, p) : 0

  const st = status.data
  // What the server says is not in place yet, by catalog file name.
  const missingNames: string[] = []
  if (st) {
    if (height > 0) {
      if (!st.weights.vae) missingNames.push(weightFiles.vae)
      if (!st.weights[s.model]) missingNames.push(weightFiles[s.model])
    }
    if (fps > 0 && !image && !st.rife) missingNames.push('ubuntu.zip')
  }
  const missingFiles = missingNames.length > 0
  const missingProgram = st && ((height > 0 && !st.sdcli) || !st.ffmpeg)
  // A RIFE package may lack the model chosen; fall back to one it has.
  const available = st?.rifeModels.join(',') ?? ''
  useEffect(() => {
    if (st?.rifeModels.length && !st.rifeModels.includes(s.rifeModel)) set({ rifeModel: st.rifeModels.includes('rife-v4.26') ? 'rife-v4.26' : st.rifeModels[0] })
  }, [available])

  const need = !s.input ? t('enhNeedInput') : up && !height ? t('enhNeedTarget') : !up && !fps ? t('enhNeedTarget')
    : error ? error : !media ? t('enhReading') : p?.problem ? t(p.problem) : missingProgram ? t('enhNeedEnhance') : missingFiles ? t('needModels') : ''

  const submit = async () => {
    setBusy(true)
    setError('')
    const params: Record<string, string | boolean> = { input: s.input, crf: s.crf, preset: s.preset, 'keep-audio': s.keepAudio, gpu: s.gpu }
    if (height > 0) Object.assign(params, { 'up-height': s.height, 'up-model': s.model, 'up-passes': s.passes, 'up-window': s.window, 'up-overlap': s.overlap, 'up-tile': s.tile, 'up-seed': s.seed })
    if (fps > 0 && !image) Object.assign(params, { fps: s.fps, 'rife-model': s.rifeModel, 'rife-uhd': s.uhd, 'rife-tta': s.tta })
    try {
      await submitJob(params)
    } catch (e) {
      setError(errorText(e, lang))
    }
    setBusy(false)
  }

  const eta = (h: string, alsoFps = 0) => (media ? duration(estimate(plan(media, Number(h), 'auto', alsoFps), 1), t) : '')
  const fpsEta = (f: string) => (media && !image ? duration(estimate(plan(media, 0, 'auto', Number(f)), 1), t) : '')
  const rifeModels = st?.rifeModels.length ? st.rifeModels : [s.rifeModel]
  const interp = fps > 0 && !image
  const advanced = level !== 'basic'
  const expert = level === 'expert'

  return (
    <>
      {!embedded && <h1>{t(kind)}</h1>}
      <div className="card">
        {st && !st.ffmpeg && <p className="error">{t('enhNeedFfmpeg')}</p>}
        {st && height > 0 && !st.sdcli && <p className="error">{t('enhNeedSdcli')}</p>}
        {st && models.data && <Needs status={st} catalog={models.data.catalog} reload={models.reload} files={missingNames} source={source} setSource={setSource} />}
        <div className="field">
          <span>{t(up ? 'enhSource' : 'enhVideo')}</span>
          <PathInput value={s.input} accept={up ? 'video,image' : 'video'} onChange={(input) => set({ input })} />
          {kindOf(s.input) === 'image' && <img className="preview" src={fileURL(s.input)} alt="" />}
          {kindOf(s.input) === 'video' && <video className="preview" src={fileURL(s.input)} controls preload="metadata" />}
          {media && <small>{media.width}×{media.height}{media.image ? '' : ` · ${+media.fps.toFixed(3)} fps · ${media.frames} ${t('frames')} · ${(media.frames / media.fps).toFixed(1)} s`}</small>}
        </div>

        {up && (advanced ? (
          <>
            <Chips label={t('enhTarget')} options={[...heights, 'custom']} value={heights.includes(s.height) ? s.height : 'custom'}
              onChange={(v) => set({ height: v === 'custom' ? '1200' : v })} name={(v) => (v === 'custom' ? t('custom') : `${v}p`)} />
            {!heights.includes(s.height) && (
              <div className="row"><span>{t('height')}</span>
                <input type="number" min="64" max="2304" step="2" style={{ width: 110 }} value={s.height} onChange={(e) => set({ height: e.target.value })} />
                <small>{t('enhTargetNote')}</small></div>
            )}
            <Chips label={t('enhModel')} options={['7b', '7b-sharp', '3b']} value={s.model} onChange={(model) => set({ model })} name={(v) => t(modelNames[v])} />
            <Chips label={t('enhPasses')} options={['auto', '1', '2']} value={s.passes} onChange={(passes) => set({ passes })} name={(v) => (v === 'auto' ? t('auto') : v)} note={t('enhPassesNote')} />
          </>
        ) : (
          <div className="field">
            <span>{t('enhTarget')}</span>
            <div className="presets">
              {upscalePresets.map((pr) => {
                const on = s.height === pr.height && s.model === pr.model
                return (
                  <button type="button" key={pr.key} className={on ? 'preset on' : 'preset'} aria-pressed={on} onClick={() => set({ height: pr.height, model: pr.model })}>
                    <strong>{t(pr.key)}</strong><small>{t(`${pr.key}Note` as Key)}</small><small>{eta(pr.height)}</small>
                  </button>
                )
              })}
            </div>
          </div>
        ))}

        {up && !image && (advanced ? (
          <Chips label={t('enhAlso')} options={['0', ...fpsChoices]} value={s.fps} onChange={(fps) => set({ fps })}
            name={(v) => (v === '0' ? t('enhNoInterp') : `${v} fps`)} />
        ) : (
          <Chips label={t('enhAlso')} options={['0', '48', '60']} value={s.fps} onChange={(fps) => set({ fps })} name={(v) => (v === '0' ? t('enhNoInterp') : `${v} fps`)} />
        ))}

        {!up && (advanced ? (
          <>
            <Chips label={t('enhFps')} options={[...fpsChoices, 'custom']} value={fpsChoices.includes(s.fps) ? s.fps : 'custom'}
              onChange={(v) => set({ fps: v === 'custom' ? '90' : v })} name={(v) => (v === 'custom' ? t('custom') : `${v} fps`)} />
            {!fpsChoices.includes(s.fps) && (
              <div className="row"><span>{t('enhFps')}</span>
                <input type="number" min="1" max="240" step="any" style={{ width: 110 }} value={s.fps} onChange={(e) => set({ fps: e.target.value })} /></div>
            )}
          </>
        ) : (
          <div className="field">
            <span>{t('enhFps')}</span>
            <div className="presets">
              {interpolatePresets.map((pr) => {
                const on = s.fps === pr.fps
                return (
                  <button type="button" key={pr.key} className={on ? 'preset on' : 'preset'} aria-pressed={on} onClick={() => set({ fps: pr.fps })}>
                    <strong>{t(pr.key)}</strong><small>{t(`${pr.key}Note` as Key)}</small><small>{fpsEta(pr.fps)}</small>
                  </button>
                )
              })}
            </div>
          </div>
        ))}

        {advanced && interp && (
          <label className="field">{t('enhRife')}
            <select value={s.rifeModel} onChange={(e) => set({ rifeModel: e.target.value })}>{rifeModels.map((m) => <option key={m}>{m}</option>)}</select>
          </label>
        )}
        {expert && up && (
          <>
            <Chips label={t('enhWindow')} options={['1', '5', '9', '13', '17']} value={s.window} onChange={(window) => set({ window, overlap: '0' })} note={t('enhWindowNote')} />
            {s.window !== '1' && (
              <div className="row"><span>{t('enhOverlap')}</span>
                <input type="number" min="0" max={Math.floor(Number(s.window) / 2)} style={{ width: 90 }} value={s.overlap} onChange={(e) => set({ overlap: e.target.value })} />
                <small>{t('enhOverlapNote')}</small></div>
            )}
            <div className="row">
              <span>{t('enhTile')}</span>
              <input style={{ width: 90 }} value={s.tile} onChange={(e) => set({ tile: e.target.value })} />
              <small>{t('enhTileNote')}</small>
              <span>{t('seed')}</span>
              <input type="number" min="0" style={{ width: 110 }} value={s.seed} onChange={(e) => set({ seed: e.target.value })} />
            </div>
          </>
        )}
        {expert && interp && (
          <div className="row wrap">
            <label className="check"><input type="checkbox" checked={s.uhd} onChange={(e) => set({ uhd: e.target.checked })} />{t('enhUhd')}</label>
            <label className="check"><input type="checkbox" checked={s.tta} onChange={(e) => set({ tta: e.target.checked })} />{t('enhTta')}</label>
          </div>
        )}
        {advanced && !image && (
          <div className="row wrap">
            <span>{t('enhCrf')}</span>
            <input type="number" min="0" max="51" style={{ width: 80 }} value={s.crf} onChange={(e) => set({ crf: e.target.value })} />
            <small>{t('enhCrfNote')}</small>
            {media?.audio && <label className="check"><input type="checkbox" checked={s.keepAudio} onChange={(e) => set({ keepAudio: e.target.checked })} />{t('enhKeepAudio')}</label>}
          </div>
        )}
        {expert && (
          <div className="row wrap">
            <span>{t('enhEncoder')}</span>
            <select style={{ width: 'auto' }} value={s.preset} onChange={(e) => set({ preset: e.target.value })}>
              {['ultrafast', 'superfast', 'veryfast', 'faster', 'fast', 'medium', 'slow', 'slower', 'veryslow'].map((v) => <option key={v}>{v}</option>)}
            </select>
            <span>{t('gpu')}</span>
            <input type="number" min="0" style={{ width: 70 }} value={s.gpu} onChange={(e) => set({ gpu: e.target.value })} />
          </div>
        )}

        {media && p && !p.problem && (
          <div className="item">
            <p>{media.width}×{media.height}{media.image ? '' : ` · ${+media.fps.toFixed(3)} fps`} → <strong>{p.outW}×{p.outH}{image ? '' : ` · ${p.framesOut !== p.frames ? +fps.toFixed(3) : +media.fps.toFixed(3)} fps · ${p.framesOut} ${t('frames')}`}</strong>
              {p.steps.length > 1 && ` · ${t('enhTwoPasses')}`}</p>
            <p>{t('enhEstimate')}: <strong>{duration(seconds, t)}</strong> · {t('enhDisk')} {bytes(disk)}</p>
            <small>{t('enhEstimateNote')}</small>
            {seconds > 1800 && <p className="muted">{t('enhLong')}</p>}
          </div>
        )}
      </div>
      {error && !media && s.input && <p className="error">{error}</p>}
      <div className="actions">
        <button type="button" className="primary" disabled={busy || !!need} onClick={submit}>{t('enhGo')}</button>
        <small>{need}</small>
      </div>
    </>
  )
}

/** Posts an enhance job and opens its page. */
function useJobSubmit() {
  const navigate = useNavigate()
  return async (params: Record<string, string | boolean>) => {
    const job = await api<Job>('/api/jobs', 'POST', { type: 'enhance', params })
    navigate(`/jobs/${job.id}`)
  }
}
