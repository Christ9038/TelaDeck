// Upscaling (tela's native RelayVSR and SeedVR2) and frame interpolation (RIFE): two cards that post-process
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
type Status = { ffmpeg: boolean; upscaler: boolean; rife: string; rifeModels: string[]; weights: Record<string, boolean>; toolsDir: string; matte: { runtime: boolean; model: boolean } }
type CatalogItem = { id: string; file: string; ms?: string; url?: string; size: number; state: string; done: number; total: number; error?: string }

type State = {
  input: string; height: string; model: string; detail: string; colorFix: string; batch: string; overlap: string; tile: string; seed: string; vram: string
  fps: string; rifeModel: string; uhd: boolean; tta: boolean; crf: string; preset: string; keepAudio: boolean; gpu: string
  matte: boolean; matteBg: string; matteOut: string
}
const base: State = {
  input: '', height: '0', model: 'relayvsr', detail: '1', colorFix: 'lab', batch: '0', overlap: '0', tile: 'auto', seed: '42', vram: 'auto',
  fps: '0', rifeModel: 'rife-v4.26', uhd: false, tta: false, crf: '16', preset: 'medium', keepAudio: true, gpu: '0',
  matte: false, matteBg: '#00FF00', matteOut: 'green,webm',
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
  { key: 'enhPresetFast', height: '1080', model: 'relayvsr' },
  { key: 'enhPresetBalanced', height: '1440', model: 'relayvsr' },
  { key: 'enhPresetUltra', height: '2160', model: 'relayvsr' },
  { key: 'enhPresetCrisp', height: '1440', model: '7b-sharp' },
]
const interpolatePresets: { key: Key; fps: string }[] = [
  { key: 'enhPresetSmooth', fps: '48' }, { key: 'enhPresetSilky', fps: '60' }, { key: 'enhPresetHigh', fps: '120' },
]
const heights = ['1080', '1440', '1728', '2160']
const fpsChoices = ['48', '60', '72', '120']
const modelNames: Record<string, Key> = { relayvsr: 'enhModelRelay', '7b': 'enhModel7b', '7b-sharp': 'enhModel7bSharp', '3b': 'enhModel3b' }
const vramChoices = ['auto', '3gb', '4gb', '6gb', '8gb', '12gb', '16gb', '24gb']
const colorFixes = ['lab', 'wavelet', 'adain', 'off']
/** The files each model needs, by the names the catalog and the server use. */
const seedvr2VAE = 'seedvr2_ema_vae_fp16.safetensors'
const upscalerFiles: Record<string, string[]> = {
  relayvsr: ['relayvsr_x2_lightx2v_int8_convrot.safetensors', 'relayvsr_flash_vae_x2_fp32.safetensors'],
  '7b': ['seedvr2_7b_int8_convrot.safetensors', seedvr2VAE],
  '7b-sharp': ['seedvr2_7b_sharp_int8_convrot.safetensors', seedvr2VAE],
  '3b': ['seedvr2_3b_int8_convrot.safetensors', seedvr2VAE],
}

/** The catalog files background removal needs. */
const matteWeights = 'model_fp16.onnx'
const matteRuntime = 'onnxruntime-linux-x64-gpu_cuda13-1.32.0.tgz'
const matteFormats: { id: string; key: Key }[] = [{ id: 'green', key: 'enhMatteGreen' }, { id: 'webm', key: 'enhMatteWebm' }, { id: 'prores', key: 'enhMatteProres' }]

const even = (n: number) => Math.max(Math.round(n / 2) * 2, 2)

/** The same sizing rules as the server's plan: native 2x runs, then a resize to the exact target. */
export function plan(m: Media, height: number, fps: number) {
  const steps: [number, number][] = []
  let outW = m.width
  let outH = m.height
  let fit = false
  let problem: Key | '' = ''
  if (height > 0) {
    if (height <= m.height) problem = 'enhSmaller'
    const ratio = height / m.height
    const w = even(m.width * ratio)
    if (ratio > 4) problem = 'enhTooBig'
    else if (w > 4096 || height > 4096) problem = 'enhTooWide'
    for (let f = 2, k = 0; k < (ratio > 2 ? 2 : 1); f *= 2, k++) steps.push([m.width * f, m.height * f])
    outW = w
    outH = even(height)
    const last = steps[steps.length - 1]
    fit = last[0] !== outW || last[1] !== outH
  }
  const frames = m.frames
  let framesOut = frames
  if (fps > 0) {
    if (m.image) problem = 'enhImageFps'
    else if (fps <= m.fps * 1.05) problem = 'enhSlower'
    else framesOut = Math.round((frames * fps) / m.fps)
  }
  return { steps, outW, outH, fit, frames, framesOut, problem }
}

/**
 * Rough seconds on an RTX 4080 SUPER. tela publishes RTX 4090 timings (RelayVSR
 * about 0.011 µs per output pixel and frame, SeedVR2 about 0.23 µs); a 4080 SUPER
 * is about 1.6x slower, and each run loads its weights first. RIFE is about 0.07 µs.
 * Not measured on this machine yet.
 */
export function estimate(p: ReturnType<typeof plan>, model: string, matte = false) {
  const relay = model === 'relayvsr'
  let s = 8
  for (const [w, h] of p.steps) s += p.frames * w * h * (relay ? 1.8e-8 : 3.7e-7) + (relay ? 12 : 25)
  if (p.framesOut !== p.frames) s += p.framesOut * p.outW * p.outH * 7e-8 + 3
  if (matte) s += p.framesOut * p.outW * p.outH * 2.5e-7 + 5 // measured on a 4080 SUPER: 0.21 s per 768x1344 frame
  return s + p.framesOut * 0.02
}

/** The most disk the job holds at once, as the server counts it. */
function diskBytes(m: Media, p: ReturnType<typeof plan>, matteOut: string) {
  const clip = (w: number, h: number, n: number) => n * w * h * 0.05
  const png = (w: number, h: number, n: number) => n * w * h * 3 * 0.7
  let peak = 0
  let [w, h] = [m.width, m.height]
  for (const [pw, ph] of p.steps) {
    peak = Math.max(peak, clip(w, h, p.frames) + clip(pw, ph, p.frames))
    ;[w, h] = [pw, ph]
  }
  if (p.framesOut !== p.frames) peak = Math.max(peak, png(w, h, p.frames + p.framesOut))
  const matte = matteOut ? p.framesOut * p.outW * p.outH * (matteOut.includes('prores') ? 2 : 0.15) : 0
  return peak + matte + clip(p.outW, p.outH, p.framesOut) + 512 * 2 ** 20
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
  if (params.matte?.[0] === 'on') parts.push('matte')
  return `${baseName(params.input?.[0] ?? '')} → ${parts.join(' · ')}`
}

/** "upscale:1/2:4/10" in words. */
export function stageText(stage: string, t: (k: Key) => string, lang: string) {
  const [name, pass] = stage.split(':')
  if (name === 'upscale') {
    const [n, of] = (pass ?? '').split('/')
    const word = lang === 'zh' ? `第 ${n}/${of} ${t('enhPass')}` : `${t('enhPass')} ${n}/${of}`
    return [t('enhStageUpscale'), n && of && word].filter(Boolean).join(' · ')
  }
  const key = ({ extract: 'enhStageExtract', interpolate: 'enhStageInterpolate', encode: 'enhStageEncode', matte: 'enhStageMatte' } as Record<string, Key>)[name]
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
  // 1080p, 1440p and 4K (2160) name the short side, as for video everywhere; the server takes the pixel height.
  const target = up ? Number(s.height) || 0 : 0
  const height = target > 0 && media && media.width < media.height ? even((target * media.height) / media.width) : target
  const fps = Number(s.fps) || 0
  const image = kindOf(s.input) === 'image'
  const p = media ? plan(media, height, image ? 0 : fps) : undefined
  const seconds = p ? estimate(p, s.model, s.matte) : 0
  const disk = media && p ? diskBytes(media, p, s.matte ? s.matteOut : '') : 0

  const st = status.data
  // What the server says is not in place yet, by catalog file name.
  const missingNames: string[] = []
  if (st) {
    if (height > 0) for (const f of upscalerFiles[s.model] ?? []) if (!st.weights[f]) missingNames.push(f)
    if (fps > 0 && !image && !st.rife) missingNames.push('ubuntu.zip')
    if (s.matte && !st.matte.model) missingNames.push(matteWeights)
    if (s.matte && !st.matte.runtime) missingNames.push(matteRuntime)
  }
  const missingFiles = missingNames.length > 0
  const missingProgram = st && ((height > 0 && !st.upscaler) || !st.ffmpeg)
  // A RIFE package may lack the model chosen; fall back to one it has.
  const available = st?.rifeModels.join(',') ?? ''
  useEffect(() => {
    if (st?.rifeModels.length && !st.rifeModels.includes(s.rifeModel)) set({ rifeModel: st.rifeModels.includes('rife-v4.26') ? 'rife-v4.26' : st.rifeModels[0] })
  }, [available])

  const need = !s.input ? t('enhNeedInput') : !s.matte && (up ? !height : !fps) ? t('enhNeedTarget') : s.matte && !s.matteOut ? t('enhNeedOutput')
    : error ? error : !media ? t('enhReading') : p?.problem ? t(p.problem) : missingProgram ? t('enhNeedEnhance') : missingFiles ? t('needModels') : ''

  const submit = async () => {
    setBusy(true)
    setError('')
    const params: Record<string, string | boolean> = { input: s.input, crf: s.crf, preset: s.preset, 'keep-audio': s.keepAudio, gpu: s.gpu }
    if (height > 0) Object.assign(params, { 'up-height': String(height), 'up-model': s.model, 'up-detail': s.detail, 'up-color-fix': s.colorFix, 'up-batch': s.batch, 'up-overlap': s.overlap, 'up-tile': s.tile, 'up-seed': s.seed, 'up-vram': s.vram })
    if (fps > 0 && !image) Object.assign(params, { fps: s.fps, 'rife-model': s.rifeModel, 'rife-uhd': s.uhd, 'rife-tta': s.tta })
    if (s.matte) Object.assign(params, { matte: true, 'matte-bg': s.matteBg, 'matte-out': s.matteOut })
    try {
      await submitJob(params)
    } catch (e) {
      setError(errorText(e, lang))
    }
    setBusy(false)
  }

  const eta = (h: string, model: string) => (media ? duration(estimate(plan(media, Number(h), 0), model), t) : '')
  const fpsEta = (f: string) => (media && !image ? duration(estimate(plan(media, 0, Number(f)), s.model), t) : '')
  const formats = s.matteOut.split(',').filter(Boolean)
  const toggleFormat = (id: string, on: boolean) => {
    // For a picture, either transparent video format stands for the one transparent PNG.
    const ids = image && id !== 'green' ? ['webm', 'prores'] : [id]
    const next = new Set(formats)
    for (const f of on ? ids.slice(0, 1) : ids) if (on) next.add(f); else next.delete(f)
    set({ matteOut: matteFormats.map((f) => f.id).filter((f) => next.has(f)).join(',') })
  }
  const formatChoices: { id: string; key: Key; on: boolean }[] = image
    ? [{ id: 'green', key: 'enhMatteGreenPng', on: formats.includes('green') }, { id: 'webm', key: 'enhMattePng', on: formats.includes('webm') || formats.includes('prores') }]
    : matteFormats.map((f) => ({ ...f, on: formats.includes(f.id) }))
  // Matting alone leaves the size or frame rate as it is, a choice offered only with it.
  const setMatte = (matte: boolean) => set({ matte, ...(!matte && (up ? s.height : s.fps) === '0' ? (up ? { height: '1440' } : { fps: '60' }) : {}) })
  const rifeModels = st?.rifeModels.length ? st.rifeModels : [s.rifeModel]
  const interp = fps > 0 && !image
  const advanced = level !== 'basic'
  const expert = level === 'expert'

  return (
    <>
      {!embedded && <h1>{t(kind)}</h1>}
      <div className="card">
        {st && !st.ffmpeg && <p className="error">{t('enhNeedFfmpeg')}</p>}
        {st && height > 0 && !st.upscaler && <p className="error">{t('enhNeedTela')}</p>}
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
            <Chips label={t('enhTarget')} options={[...(s.matte ? ['0'] : []), ...heights, 'custom']} value={s.height === '0' || heights.includes(s.height) ? s.height : 'custom'}
              onChange={(v) => set({ height: v === 'custom' ? '1200' : v })} name={(v) => (v === 'custom' ? t('custom') : v === '0' ? t('enhNoUpscale') : `${v}p`)} />
            {s.height !== '0' && !heights.includes(s.height) && (
              <div className="row"><span>{t('shortSide')}</span>
                <input type="number" min="64" max="4096" step="2" style={{ width: 110 }} value={s.height} onChange={(e) => set({ height: e.target.value })} />
                <small>{t('enhTargetNote')}</small></div>
            )}
            <Chips label={t('enhModel')} options={['relayvsr', '7b', '7b-sharp', '3b']} value={s.model} onChange={(model) => set({ model })} name={(v) => t(modelNames[v])} note={t('enhModelNote')} />
          </>
        ) : (
          <div className="field">
            <span>{t('enhTarget')}</span>
            <div className="presets">
              {s.matte && (
                <button type="button" className={s.height === '0' ? 'preset on' : 'preset'} aria-pressed={s.height === '0'} onClick={() => set({ height: '0' })}>
                  <strong>{t('enhNoUpscale')}</strong><small>{t('enhMatteOnly')}</small>
                </button>
              )}
              {upscalePresets.map((pr) => {
                const on = s.height === pr.height && s.model === pr.model
                return (
                  <button type="button" key={pr.key} className={on ? 'preset on' : 'preset'} aria-pressed={on} onClick={() => set({ height: pr.height, model: pr.model })}>
                    <strong>{t(pr.key)}</strong><small>{t(`${pr.key}Note` as Key)}</small><small>{eta(pr.height, pr.model)}</small>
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
            <Chips label={t('enhFps')} options={[...(s.matte ? ['0'] : []), ...fpsChoices, 'custom']} value={s.fps === '0' || fpsChoices.includes(s.fps) ? s.fps : 'custom'}
              onChange={(v) => set({ fps: v === 'custom' ? '90' : v })} name={(v) => (v === 'custom' ? t('custom') : v === '0' ? t('enhNoInterp') : `${v} fps`)} />
            {s.fps !== '0' && !fpsChoices.includes(s.fps) && (
              <div className="row"><span>{t('enhFps')}</span>
                <input type="number" min="1" max="240" step="any" style={{ width: 110 }} value={s.fps} onChange={(e) => set({ fps: e.target.value })} /></div>
            )}
          </>
        ) : (
          <div className="field">
            <span>{t('enhFps')}</span>
            <div className="presets">
              {s.matte && (
                <button type="button" className={s.fps === '0' ? 'preset on' : 'preset'} aria-pressed={s.fps === '0'} onClick={() => set({ fps: '0' })}>
                  <strong>{t('enhNoInterp')}</strong><small>{t('enhMatteOnly')}</small>
                </button>
              )}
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

        <div className="field">
          <label className="check"><input type="checkbox" checked={s.matte} onChange={(e) => setMatte(e.target.checked)} />{t('enhMatte')}</label>
          <small>{t('enhMatteNote')}</small>
        </div>
        {s.matte && (
          <div className="row wrap">
            {formatChoices.map((f) => <label className="check" key={f.id}><input type="checkbox" checked={f.on} onChange={(e) => toggleFormat(f.id, e.target.checked)} />{t(f.key)}</label>)}
            {formats.includes('green') && (
              <label className="check">{t('enhMatteBg')}<input type="color" value={s.matteBg} onChange={(e) => set({ matteBg: e.target.value.toUpperCase() })} /></label>
            )}
          </div>
        )}

        {advanced && interp && (
          <label className="field">{t('enhRife')}
            <select value={s.rifeModel} onChange={(e) => set({ rifeModel: e.target.value })}>{rifeModels.map((m) => <option key={m}>{m}</option>)}</select>
          </label>
        )}
        {expert && up && (
          <>
            {s.model === 'relayvsr' ? (
              <div className="row">
                <span>{t('enhDetail')}</span>
                <input type="number" min="0" max="1" step="0.05" style={{ width: 90 }} value={s.detail} onChange={(e) => set({ detail: e.target.value })} />
                <small>{t('enhDetailNote')}</small>
              </div>
            ) : (
              <>
                <Chips label={t('enhColorFix')} options={colorFixes} value={s.colorFix} onChange={(colorFix) => set({ colorFix })} />
                <div className="row wrap">
                  <span>{t('enhBatch')}</span>
                  <input type="number" min="0" max="129" style={{ width: 90 }} value={s.batch} onChange={(e) => set({ batch: e.target.value })} />
                  <small>{t('enhBatchNote')}</small>
                </div>
                <div className="row wrap">
                  <span>{t('enhOverlap')}</span>
                  <input type="number" min="0" max="16" style={{ width: 90 }} value={s.overlap} onChange={(e) => set({ overlap: e.target.value })} />
                  <small>{t('enhOverlapNote')}</small>
                </div>
                <div className="row wrap">
                  <span>{t('enhTile')}</span>
                  <input style={{ width: 90 }} value={s.tile} onChange={(e) => set({ tile: e.target.value })} />
                  <small>{t('enhTileNote')}</small>
                </div>
              </>
            )}
            <div className="row wrap">
              <span>{t('enhVram')}</span>
              <select style={{ width: 'auto' }} value={s.vram} onChange={(e) => set({ vram: e.target.value })}>{vramChoices.map((v) => <option key={v}>{v}</option>)}</select>
              <small>{t('enhVramNote')}</small>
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
            {p.fit && <small>{t('enhScaledNote')}</small>}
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
