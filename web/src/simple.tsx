// The beginner level: pick a feature, give it words and pictures, generate.
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { PromptAssistant } from './assist'
import { Enhance, duration, tools, type Tool } from './enhance'
import { estimateRender } from './jobinfo'
import { PathInput } from './fields'
import { emptyForm, toRequest } from './form'
import { api, baseName, speechLead, withLeadIn, bytes, errorText, fileURL, kindOf, setDraft, useApi, useApp, useDraft, type Job, type ModelFile, type Values } from './lib'
import { defaultSteps, features, withoutTurbo, framesFor, imageSize, imageSizes, isLargeImage, lengths, nearestRatio, qualities, ratios, remakeSize, resolve, stepChoices, videoSize, type Feature, type ImageSize, type Quality } from './presets'

type CatalogItem = { id: string; file: string; set?: string; gated?: boolean; ms?: string; size: number; state: string; done: number; total: number; error?: string }

/** Installed models, the download list and the chosen source. */
function useModels() {
  const { refreshModels } = useApp()
  const { data, reload } = useApi<{ installed: ModelFile[]; catalog: CatalogItem[] }>('/api/models', 2000)
  const [source, setSource] = useState(() => localStorage.getItem('source') ?? 'huggingface')
  useEffect(() => { localStorage.setItem('source', source) }, [source])
  const count = data?.installed.length ?? 0
  useEffect(() => { refreshModels() }, [count, refreshModels])
  return { data, reload, source, setSource, installed: data?.installed.map((m) => m.name) ?? [] }
}

const busyStates = ['queued', 'downloading', 'verifying']

/** What a feature still needs, with one button that fetches all of it. */
function Missing({ feature, models, large, noTurbo }: { feature: Feature; models: ReturnType<typeof useModels>; large?: boolean; noTurbo?: boolean }) {
  const { t, lang } = useApp()
  const { data, source, setSource, installed, reload } = models
  if (!data) return null
  const { missing } = resolve(feature, installed, source, large, noTurbo)
  if (!missing.length) return null
  const items = data.catalog.filter((c) => missing.includes(baseName(c.file)))
  const busy = items.filter((c) => busyStates.includes(c.state))
  const total = items.reduce((n, c) => n + c.size, 0)
  const done = items.reduce((n, c) => n + (c.state === 'verifying' ? c.size : c.done), 0)
  const unavailable = source === 'modelscope' && items.some((c) => !c.ms)
  const download = async () => {
    try {
      for (const c of items) if (!busyStates.includes(c.state)) await api('/api/models/download', 'POST', { id: c.id, source })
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
          <div className="row"><small className="grow">{bytes(done)} / {bytes(total)}</small>
            <button type="button" onClick={async () => { for (const c of busy) await api('/api/models/download', 'POST', { id: c.id, source, cancel: true }); reload() }}>{t('cancel')}</button></div>
        </>
      ) : (
        <div className="row wrap">
          <select style={{ width: 'auto' }} value={source} onChange={(e) => setSource(e.target.value)}>
            <option value="huggingface">Hugging Face</option><option value="modelscope">ModelScope</option>
          </select>
          <button type="button" className="primary" disabled={unavailable} onClick={download}>{t('downloadAll')}</button>
          {unavailable && <small>{t('notOnMS')}</small>}
        </div>
      )}
      {items.map((c) => c.error && <div className="error" key={c.id}>{baseName(c.file)}: {c.error}</div>)}
      {source === 'huggingface' && items.some((c) => c.gated) && <small>{t('gatedNote')}</small>}
      {items.some((c) => c.set === 'ideogram') && <small>{t('ideoLicense')}</small>}
      <small>{t('licenseNote')}</small>
    </div>
  )
}

/** The beginner model page: one row per feature. */
export function FeatureModels() {
  const { t } = useApp()
  const models = useModels()
  return (
    <>
      <h1>{t('models')}</h1>
      {features.map(({ id, icon }) => (
        <div className="card" key={id}>
          <div className="row"><strong className="grow">{icon} {t(id)}</strong>
            {models.data && !resolve(id, models.installed, models.source).missing.length && <span className="status installed">{t('usable')}</span>}</div>
          <Missing feature={id} models={models} />
        </div>
      ))}
    </>
  )
}

type State = {
  feature: Feature; prompt: string; first: string; last: string; refs: string[]; video: string; character: string; who: string
  ratio: string; quality: Quality | 'custom'; image: ImageSize | 'custom'; width: string; height: string
  seconds: string; sound: 'auto' | 'none' | 'file' | 'voice'; audio: string; fixed: boolean; seed: string; steps: string // '' keeps the feature's own
  extraLoras?: { name: string; strength: string }[] // stacked on the feature's own LoRAs
  noTurbo?: boolean // Ref2VA on the base model, without the speed-up LoRA
  copies?: string // versions to make of each job
  multi?: boolean // the prompt box holds one idea per line
  moreFirst?: string[] // further first frames for image-to-video
  refNotes?: string[] // who or what each reference picture is, parallel to refs
  voiceNote?: string // who speaks with the voice sample
  ideoRefs?: string[] // pictures to edit or combine with Ideogram, up to three
  noSnap?: boolean // let Ideogram repaint the whole picture instead of keeping the untouched part
  noClipSound?: boolean // continuing a video without carrying its sound along
  audioOnly?: boolean // dubbing to a sound file instead of a video
}
const initial: State = {
  feature: 't2v', prompt: '', first: '', last: '', refs: [''], video: '', character: '', who: '',
  ratio: '16:9', quality: '768p', image: '2MP', width: '1344', height: '768',
  seconds: '5', sound: 'auto', audio: '', fixed: false, seed: '42', steps: '', extraLoras: [],
}

/** Most jobs one click may queue. */
const batchMax = 40
const avatarPrompt = 'The person looks at the camera and speaks, lips moving in sync with the speech, with natural facial expressions and slight head movements. The camera stays still.'
/** Names the one to replace, so a video with several people stays unambiguous. */
const swapPrompt = (who: string) => who
  ? `The ${who} in <Video 1> is replaced by the character in <Picture 1>, keeping the original motion, camera and background. Everyone else stays unchanged.`
  : 'The person in <Video 1> is replaced by the character in <Picture 1>, keeping the original motion, camera and background.'

function Asset({ label, accept, value, onChange, onShape, onDuration }: {
  label: string; accept: string; value: string; onChange: (v: string) => void; onShape?: (w: number, h: number) => void; onDuration?: (seconds: number) => void
}) {
  return (
    <div className="field">
      <span>{label}</span>
      <PathInput value={value} accept={accept} onChange={onChange} />
      {kindOf(value) === 'image' && <img className="preview" src={fileURL(value)} alt="" onLoad={(e) => onShape?.(e.currentTarget.naturalWidth, e.currentTarget.naturalHeight)} />}
      {kindOf(value) === 'audio' && <audio src={fileURL(value)} controls preload="metadata" onLoadedMetadata={(e) => onDuration?.(e.currentTarget.duration)} />}
      {kindOf(value) === 'video' && <video className="preview" src={fileURL(value)} controls preload="metadata" onLoadedMetadata={(e) => onDuration?.(e.currentTarget.duration)} />}
    </div>
  )
}

function Choices<T extends string | number>({ label, options, value, onChange, name }: {
  label: string; options: readonly T[]; value: T; onChange: (v: T) => void; name?: (v: T) => string
}) {
  return (
    <div className="field">
      <span>{label}</span>
      <div className="segmented">
        {options.map((o) => <button type="button" key={o} className={o === value ? 'primary' : ''} aria-pressed={o === value} onClick={() => onChange(o)}>{name ? name(o) : o}</button>)}
      </div>
    </div>
  )
}

/** The prompt format each video feature calls for. */
const promptModes: Record<Feature, string> = { t2v: 't2va', i2v: 'i2va', fl2va: 'fl2va', ref2va: 'ref2va', remake: 'ref2va', t2i: '', avatar: '', extend: '', dub: '', ideogram: '' }

export function Create() {
  const { t, lang, setLevel, models: installedFiles } = useApp()
  const navigate = useNavigate()
  const models = useModels()
  const [s, setState] = useDraft<State>('simple', initial)
  const [more, setMore] = useState(() => (s.extraLoras?.length ?? 0) > 0 || !!s.steps || s.fixed || !!s.noTurbo)
  const [tool, setTool] = useDraft<'' | Tool>('tool', '')
  const set = (patch: Partial<State>) => setState((old) => ({ ...old, ...patch }))
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [videoSeconds, setVideoSeconds] = useState(0)
  const [audioSeconds, setAudioSeconds] = useState(0)
  const f = s.feature
  const ideo = f === 'ideogram'
  const still = f === 't2i' || ideo
  const extend = f === 'extend'
  const dub = f === 'dub'
  // These two start from a clip, which decides the size, so no ratio or quality is asked.
  const clip = extend || dub
  const ideoPics = ideo ? (s.ideoRefs ?? ['']).filter(Boolean).slice(0, 3) : []
  // The size follows the input: the clip, or the one picture being edited.
  const fromInput = clip || (ideo && ideoPics.length === 1)
  // Ideogram makes 1 to 4 MP pictures.
  const stillSizes: readonly ImageSize[] = ideo ? ['1MP', '2MP', '4MP'] : imageSizes
  const image = s.image === 'custom' || stillSizes.includes(s.image) ? s.image : '2MP'
  const custom = f !== 'remake' && !fromInput && (still ? image : s.quality) === 'custom'
  const size = custom ? `${s.width}x${s.height}`
    : f === 'remake' ? remakeSize(s.quality === 'custom' ? '768p' : s.quality)
      : still ? imageSize(s.ratio, image as ImageSize) : videoSize(s.ratio, s.quality as Quality)
  const [width, height] = size.split('x').map(Number)
  const large = still && !ideo && isLargeImage(width, height)
  const avatar = f === 'avatar'
  // A talking head lasts as long as its speech.
  const speech = Number.isFinite(audioSeconds) ? audioSeconds : 0
  const frames = framesFor(avatar ? (speech ? speech + speechLead : 0) : Number(s.seconds) || 0)
  const plain = f === 'ref2va' && !!s.noTurbo
  const recommended = String(defaultSteps(f, plain))
  const steps = s.steps || recommended
  const extras = s.extraLoras ?? []
  const setExtra = (i: number, patch: Partial<{ name: string; strength: string }>) =>
    setState((old) => ({ ...old, extraLoras: (old.extraLoras ?? []).map((l, j) => (i === j ? { ...l, ...patch } : l)) }))
  const loraNames = installedFiles.filter((m) => m.folder === 'loras').map((m) => m.name)
  const { values: preset, missing } = resolve(f, models.installed, models.source, large, plain)
  const badSize = custom && !(width > 0 && height > 0 && width % 32 === 0 && height % 32 === 0)

  // A voice reference joins the pictures as <Audio 1>; the model speaks with it instead of playing it.
  const voice = f === 'ref2va' && s.sound === 'voice'
  // One list of path and note, so the two can never drift apart.
  const refPairs = f === 'ref2va'
    ? [...s.refs.flatMap((r, i) => (r ? [{ path: r, note: (s.refNotes?.[i] ?? '').trim() }] : [])), ...(voice && s.audio ? [{ path: s.audio, note: (s.voiceNote ?? '').trim() }] : [])]
    : []
  const refs = f === 'ref2va' ? refPairs.map((r) => r.path) : f === 'remake' ? [s.video, s.character].filter(Boolean) : ideo ? ideoPics : []
  // tela numbers pictures after the empty slots are dropped, so the labels must too.
  const picNo = s.refs.map((r, i) => (r ? s.refs.slice(0, i + 1).filter(Boolean).length : 0))
  // What the user says each reference is, in tela's order (pictures, then the voice). Only the prompt assistant reads it:
  // a finished H3 prompt has fixed sections, where each picture is tied to its subject by subject_definitions.
  const refNotes = refPairs.map((r) => r.note)
  const unused = f === 'ref2va' && !!s.prompt.trim()
    ? [...(voice && s.audio && !/audio\s*1|音频\s*1|声音\s*1|音色/i.test(s.prompt) ? ['<Audio 1>'] : []),
      ...s.refs.flatMap((r, i) => (r && refs.length > 1 && !new RegExp(`(picture|image|photo)\\s*${picNo[i]}\\b|图\\s*${picNo[i]}|第\\s*${picNo[i]}\\s*[张个幅]`, 'i').test(s.prompt) ? [`<Picture ${picNo[i]}>`] : []))]
    : []
  const first = f === 'i2v' || f === 'fl2va' || avatar ? s.first : ''
  const last = f === 'fl2va' ? s.last : ''
  const needAssets =
    f === 'i2v' && !first ? t('needFirst') : f === 'fl2va' && !(first && last) ? t('needBoth')
      : f === 'ref2va' && !refs.length ? t('needRef') : f === 'remake' && !(s.video && s.character) ? t('needSwap')
        : avatar && !(first && s.audio) ? t('needAvatar') : extend && !s.video ? t('needExtend') : dub && !s.video ? t('needDub') : ''
  const need =
    needAssets ? needAssets
        : f !== 'remake' && !avatar && !s.prompt.trim() ? t('needPrompt') : badSize ? t('needSize')
          : avatar ? (speech ? '' : t('readingAudio'))
            : extend && videoSeconds > 0 && Number(s.seconds) <= videoSeconds ? t('needLonger')
            : !still && f !== 'remake' && !dub && !(Number(s.seconds) > 0) ? t('needSeconds') : (s.sound === 'file' || voice) && !still && !clip && !s.audio ? t('needAudio') : ''

  const values = (): Values => {
    // A step count of one's own replaces the preset's fixed schedule.
    const { knots, ...rest } = preset
    const own = steps !== recommended
    // The extra LoRAs are made for H3; Ideogram's section is hidden and ignores them.
    const added = ideo ? [] : extras.filter((l) => l.name.trim()).map((l) => `${l.name.trim()}:${l.strength.trim() || '1'}`)
    const lora = [...((preset.lora as string[] | undefined) ?? []), ...added]
    return {
    ...(plain ? withoutTurbo(preset, steps, added) : { ...(own ? { ...rest, steps } : preset), ...(lora.length && { lora }) }),
    // tela always needs a prompt; a swap has an obvious one.
    prompt: s.prompt.trim() || (f === 'remake' ? swapPrompt((s.who ?? '').trim().replace(/^the\s+/i, '')) : avatar ? avatarPrompt : ''),
    ...(!fromInput && { size }),
    ...(ideo && ideoPics.length > 0 && (ideoPics.length > 1 || s.noSnap) && { snapback: 'off' }),
    seed: s.fixed ? s.seed : '-1',
    ...(!still && f !== 'remake' && !dub && { frames: String(frames) }),
    ...(!still && !avatar && !clip && s.sound === 'none' && { audio: 'none' }),
    ...(!still && voice && { audio: 'generate' }),
    ...(!still && (avatar || (!clip && s.sound === 'file')) && { audio: s.audio }),
    ...(extend && s.video && { extend: [`${s.video}${s.noClipSound ? ':no-audio' : ''}`] }),
    ...(dub && s.video && { dub: s.video, ...(s.audioOnly && { format: 'wav' }) }),
    ...(first && { 'first-frame': first }),
    ...(last && { 'last-frame': last }),
    ...(refs.length && { ref: refs }),
    }
  }
  // Every combination of idea, first frame and version is a job of its own.
  const ideas = s.multi && f !== 'remake' && !avatar ? s.prompt.split('\n').map((l) => l.trim()).filter(Boolean) : [s.prompt]
  const firsts = f === 'i2v' ? [s.first, ...(s.moreFirst ?? [])].filter(Boolean) : [s.first]
  const copies = Math.min(batchMax, Math.max(1, Math.floor(Number(s.copies) || 1)))
  const total = ideas.length * firsts.length * copies
  const submit = async () => {
    if (total > batchMax) return setError(t('batchTooMany').replace('{n}', String(batchMax)))
    if (total > 8 && !confirm(t('batchConfirm').replace('{n}', String(total)))) return
    setBusy(true)
    setError('')
    let made = 0
    try {
      const v = values()
      if (avatar) v.audio = await withLeadIn(s.audio)
      let first = ''
      for (const idea of ideas) {
        for (const frame of firsts) {
          for (let c = 0; c < copies; c++) {
            // A fixed seed still gives each version its own.
            const seed = s.fixed ? String((Number(s.seed) || 0) + made) : '-1'
            const one: Values = { ...v, seed, ...(f !== 'remake' && !avatar && idea.trim() && { prompt: idea.trim() }), ...(f === 'i2v' && { 'first-frame': frame }) }
            const job = await api<Job>('/api/jobs', 'POST', toRequest('render', { values: one, extra: '' }))
            first ||= job.id
            made++
          }
        }
      }
      navigate(total > 1 ? '/jobs' : `/jobs/${first}`)
    } catch (e) {
      setError(`${made ? `${t('batchPartial').replace('{n}', String(made))} ` : ''}${errorText(e, lang)}`)
      if (made) navigate('/jobs')
    }
    setBusy(false)
  }
  const openAdvanced = () => {
    setDraft('generate', { ...emptyForm, values: values() })
    setLevel('advanced')
  }
  const shape = (w: number, h: number) => set({ ratio: nearestRatio(w, h) })
  const history = useApi<Job[]>('/api/jobs').data
  const seconds = !still && !clip ? estimateRender(history, values() as Record<string, string | string[] | undefined>) : 0

  return (
    <>
      <h1>{t('create')}</h1>
      <div className="group-title">{t('groupCreate')}</div>
      <div className="features">
        {features.map(({ id, icon }) => (
          <button type="button" key={id} className={!tool && id === f ? 'feature on' : 'feature'} aria-pressed={!tool && id === f} onClick={() => { setTool(''); set(id === f ? {} : { feature: id, steps: '' }) }}>
            <span className="icon">{icon}</span><strong>{t(id)}</strong><small>{t(`${id}Help`)}</small>
          </button>
        ))}
      </div>
      <div className="group-title">{t('groupPost')}</div>
      <div className="features">
        {tools.map(({ id, icon }) => (
          <button type="button" key={id} className={tool === id ? 'feature on' : 'feature'} aria-pressed={tool === id} onClick={() => setTool(tool === id ? '' : id)}>
            <span className="icon">{icon}</span><strong>{t(id)}</strong><small>{t(`${id}Help`)}</small>
          </button>
        ))}
      </div>
      {tool ? <Enhance kind={tool} embedded /> : <>
      <div className="card">
        <Missing feature={f} models={models} large={large} noTurbo={plain} />
        {f === 'i2v' && <Asset label={t('firstImage')} accept="image" value={s.first} onChange={(first) => set({ first })} onShape={shape} />}
        {f === 'fl2va' && (
          <div className="grid">
            <Asset label={t('firstImage')} accept="image" value={s.first} onChange={(first) => set({ first })} onShape={shape} />
            <Asset label={t('lastImage')} accept="image" value={s.last} onChange={(last) => set({ last })} />
          </div>
        )}
        {f === 'ref2va' && (
          <>
            <div className="grid">
              {s.refs.map((r, i) => (
                <div className="field" key={i}>
                  <Asset label={r ? `<Picture ${picNo[i]}>` : t('emptySlot')} accept="image" value={r} onChange={(v) => setState((old) => ({ ...old, refs: old.refs.map((x, j) => (i === j ? v : x)), refNotes: (old.refNotes ?? []).map((n, j) => (i === j && !v ? '' : n)) }))} />
                  {r && <input value={s.refNotes?.[i] ?? ''} placeholder={t('refNoteHint')} onChange={(e) => setState((old) => { const n = [...(old.refNotes ?? [])]; n[i] = e.target.value; return { ...old, refNotes: n } })} />}
                </div>
              ))}
            </div>
            <div className="row">
              {s.refs.length < 4 && <button type="button" onClick={() => set({ refs: [...s.refs, ''] })}>+ {t('add')}</button>}
              {s.refs.length > 1 && <button type="button" onClick={() => {
                const at = s.refs.lastIndexOf('') // an empty slot goes before a filled one
                const gone = at >= 0 ? at : s.refs.length - 1
                set({ refs: s.refs.filter((_, j) => j !== gone), refNotes: (s.refNotes ?? []).filter((_, j) => j !== gone) })
              }}>{t('remove')}</button>}
            </div>
          </>
        )}
        {avatar && (
          <div className="grid">
            <Asset label={t('portrait')} accept="image" value={s.first} onChange={(first) => set({ first })} onShape={shape} />
            <Asset label={t('speech')} accept="audio,video" value={s.audio} onDuration={setAudioSeconds} onChange={(audio) => { setAudioSeconds(0); set({ audio }) }} />
          </div>
        )}
        {f === 'remake' && (
          <div className="grid">
            <Asset label={t('sourceVideo')} accept="video" value={s.video} onDuration={setVideoSeconds} onChange={(video) => { setVideoSeconds(0); set({ video }) }} />
            <Asset label={t('character')} accept="image" value={s.character} onChange={(character) => set({ character })} />
          </div>
        )}
        {extend && (
          <>
            <Asset label={t('extendClip')} accept="video" value={s.video} onDuration={setVideoSeconds} onChange={(video) => { setVideoSeconds(0); set({ video }) }} />
            <label className="check"><input type="checkbox" checked={!s.noClipSound} onChange={(e) => set({ noClipSound: !e.target.checked })} />{t('extendKeepSound')}</label>
            <p className="muted">{t('extendNote')}</p>
          </>
        )}
        {dub && (
          <>
            <Asset label={t('dubClip')} accept="video" value={s.video} onChange={(video) => set({ video })} />
            <Choices label={t('dubOut')} options={['video', 'audio'] as const} value={s.audioOnly ? 'audio' : 'video'} onChange={(v) => set({ audioOnly: v === 'audio' })}
              name={(v) => t(v === 'audio' ? 'dubAudio' : 'dubVideo')} />
            <p className="muted">{t('dubNote')}</p>
          </>
        )}
        {ideo && (
          <>
            <div className="grid">
              {(s.ideoRefs ?? ['']).map((r, i) => (
                <Asset key={i} label={`${t('ideoImage')} ${i + 1}`} accept="image" value={r}
                  onChange={(v) => setState((old) => ({ ...old, ideoRefs: (old.ideoRefs ?? ['']).map((x, j) => (i === j ? v : x)) }))} />
              ))}
            </div>
            <div className="row">
              {(s.ideoRefs ?? ['']).length < 3 && <button type="button" onClick={() => set({ ideoRefs: [...(s.ideoRefs ?? ['']), ''] })}>+ {t('add')}</button>}
              {(s.ideoRefs ?? ['']).length > 1 && <button type="button" onClick={() => set({ ideoRefs: (s.ideoRefs ?? ['']).slice(0, -1) })}>{t('remove')}</button>}
            </div>
            {ideoPics.length === 0 && <p className="muted">{t('ideoNone')}</p>}
            {ideoPics.length === 1 && (
              <div className="field">
                <label className="check"><input type="checkbox" checked={!s.noSnap} onChange={(e) => set({ noSnap: !e.target.checked })} />{t('ideoSnap')}</label>
                <small>{t('ideoSnapNote')}</small>
              </div>
            )}
            {ideoPics.length > 1 && <p className="muted">{t('ideoFusion')}</p>}
            <p className="warn">{t('ideoLicense')}</p>
          </>
        )}
        {f === 'remake' && (
          <label className="field">{t('swapWho')}
            <input value={s.who ?? ''} placeholder={t('swapWhoHint')} onChange={(e) => set({ who: e.target.value })} />
            <small>{t('swapWhoNote')}</small>
          </label>
        )}
        <label className="field">{t(avatar ? 'actingPrompt' : dub ? 'dubPrompt' : s.multi ? 'ideasPrompt' : 'prompt')}
          <textarea rows={avatar ? 3 : 6} placeholder={f === 'remake' || avatar ? t('optional') : dub && !s.multi ? t('dubHint') : t(s.multi ? 'ideasHint' : 'ideaHint')} value={s.prompt} onChange={(e) => set({ prompt: e.target.value })} />
        </label>
        {unused.length > 0 && <p className="warn">{t('unusedRefs').replace('{list}', unused.join(' '))}</p>}
        {!still && !avatar && !clip && !s.multi && (
          <PromptAssistant key={f} simple={{ mode: promptModes[f], idea: s.prompt }} blocked={needAssets}
            inputs={{ refs, refNotes, firstFrame: first, lastFrame: last, seconds: f === 'remake' ? videoSeconds || undefined : frames / 24 }} onUse={(prompt, seconds) => set(f === 'remake' || !(seconds > 0) ? { prompt } : { prompt, seconds: String(seconds) })} />
        )}
        {f !== 'remake' && !fromInput && !custom && <Choices label={t('ratio')} options={ratios} value={s.ratio} onChange={(ratio) => set({ ratio })} />}
        {fromInput ? null : still ? (
          <Choices label={t('quality')} options={[...stillSizes, 'custom' as const]} value={image} onChange={(image) => set({ image })}
            name={(q) => (q === 'custom' ? t('custom') : `${q} · ${imageSize(s.ratio, q).replace('x', '×')}`)} />
        ) : (
          <Choices label={t('quality')} options={f === 'remake' ? qualities : [...qualities, 'custom' as const]} value={s.quality} onChange={(quality) => set({ quality })}
            name={(q) => (q === 'custom' ? t('custom') : `${q}${q === '768p' ? ` ${t('native')}` : ''}${f === 'remake' ? '' : ` · ${videoSize(s.ratio, q).replace('x', '×')}`}`)} />
        )}
        {custom && (
          <div className="row">
            <input type="number" step="32" min="32" aria-label={t('width')} style={{ width: 110 }} value={s.width} onChange={(e) => set({ width: e.target.value })} />×
            <input type="number" step="32" min="32" aria-label={t('height')} style={{ width: 110 }} value={s.height} onChange={(e) => set({ height: e.target.value })} />
            <small>{t('multiple32')}</small>
          </div>
        )}
        {!fromInput && !still && width > 1344 * 1.05 && height > 768 * 1.05 || (!still && f === 'remake' && ['1080p', '1440p', '2160p'].includes(s.quality)) ? <small>{t('aboveNative')}</small> : null}
        {avatar && speech > 0 && (
          <p className="muted">{t('speechLength')} {speech.toFixed(1)} s → {frames} {t('frames')} · {(frames / 24).toFixed(1)} s{frames > 362 && ` · ${t('slowNote')}`}</p>
        )}
        {!still && !avatar && f !== 'remake' && !dub && (
          <>
            <Choices label={t(extend ? 'extendTotal' : 'duration')} options={lengths.map(String)} value={s.seconds} onChange={(seconds) => set({ seconds })} name={(n) => `${n} s`} />
            <div className="row">
              <span>{t('customSeconds')}</span>
              <input type="number" min="1" step="any" style={{ width: 110 }} value={s.seconds} onChange={(e) => set({ seconds: e.target.value })} />
              <small>{frames} {t('frames')} · {(frames / 24).toFixed(1)} s · 24 fps</small>
            </div>
            {frames > 362 && <small>{t('longNote')}</small>}
          </>
        )}
        {f === 'remake' && <p className="muted">{t('remakeLength')}</p>}
        {!still && !avatar && !clip && (
          <>
            <Choices label={t('sound')} options={f === 'ref2va' ? ['auto', 'none', 'file', 'voice'] as const : ['auto', 'none', 'file'] as const} value={s.sound} onChange={(sound) => set({ sound })}
              name={(v) => t(v === 'auto' ? (f === 'remake' ? 'soundOriginal' : 'soundAuto') : v === 'none' ? 'soundNone' : v === 'voice' ? 'soundVoice' : 'soundFile')} />
            {s.sound === 'file' && <Asset label={t('soundFile')} accept="audio,video" value={s.audio} onChange={(audio) => set({ audio })} />}
            {voice && (
              <>
                <Asset label={t('voiceRef')} accept="audio" value={s.audio} onChange={(audio) => set({ audio, voiceNote: '' })} />
                {s.audio && <input value={s.voiceNote ?? ''} placeholder={t('voiceWhoHint')} onChange={(e) => set({ voiceNote: e.target.value })} />}
                <small>{t('voiceNote')}</small>
              </>
            )}
          </>
        )}
        <details className="more" open={more} onToggle={(e) => setMore(e.currentTarget.open)}>
        <summary>{t('moreSettings')}</summary>
        {f === 'ref2va' && (
          <div className="field">
            <label className="check"><input type="checkbox" checked={plain} onChange={(e) => set({ noTurbo: e.target.checked, steps: '' })} />{t('noTurbo')}</label>
            <small>{t('noTurboNote')}</small>
          </div>
        )}
        {!ideo && (
          <div className="field">
            <span>{t('extraLora')}</span>
            {extras.map((l, i) => (
              <div className="row" key={i}>
                <div className="grow"><PathInput value={l.name} list={loraNames} placeholder={t('pathOrName')} onChange={(name) => setExtra(i, { name })} /></div>
                <input type="number" min="-4" max="4" step="0.05" aria-label={t('strength')} title={t('strength')} style={{ width: 90 }} value={l.strength} onChange={(e) => setExtra(i, { strength: e.target.value })} />
                <button type="button" onClick={() => set({ extraLoras: extras.filter((_, j) => j !== i) })}>{t('remove')}</button>
              </div>
            ))}
            <div className="row">
              <button type="button" onClick={() => set({ extraLoras: [...extras, { name: '', strength: '1' }] })}>+ {t('add')}</button>
              <small>{t('extraLoraNote')}</small>
            </div>
          </div>
        )}
        <Choices label={t('steps')} options={stepChoices.map(String)} value={steps} onChange={(steps) => set({ steps })}
          name={(n) => (n === recommended ? `${n} ${t('recommended')}` : n)} />
        <div className="row">
          <span>{t('customSteps')}</span>
          <input type="number" min="1" step="1" style={{ width: 110 }} value={s.steps} placeholder={recommended} onChange={(e) => set({ steps: e.target.value })} />
          <small>{t('stepsNote')}</small>
        </div>
        <div className="row">
          <label className="check"><input type="checkbox" checked={s.fixed} onChange={(e) => set({ fixed: e.target.checked })} />{t('fixSeed')}</label>
          {s.fixed && <input type="number" min="0" style={{ width: 140 }} value={s.seed} onChange={(e) => set({ seed: e.target.value })} />}
        </div>
        </details>
      </div>
      <details className="card more" open={!!s.multi || copies > 1 || !!s.moreFirst?.length}>
        <summary>{t('batchTitle')}{total > 1 && ` · ${total}`}</summary>
        <p className="muted">{t('batchIntro')}</p>
        {f !== 'remake' && !avatar && (
          <label className="check"><input type="checkbox" checked={!!s.multi} onChange={(e) => set({ multi: e.target.checked })} />{t('batchMulti')}</label>
        )}
        {f === 'i2v' && (
          <div className="field">
            <span>{t('batchMoreImages')}</span>
            {(s.moreFirst ?? []).map((img, i) => (
              <div className="row" key={i}>
                <div className="grow"><PathInput value={img} accept="image" onChange={(v) => set({ moreFirst: (s.moreFirst ?? []).map((x, j) => (i === j ? v : x)) })} /></div>
                <button type="button" onClick={() => set({ moreFirst: (s.moreFirst ?? []).filter((_, j) => j !== i) })}>{t('remove')}</button>
              </div>
            ))}
            <div><button type="button" onClick={() => set({ moreFirst: [...(s.moreFirst ?? []), ''] })}>+ {t('add')}</button></div>
          </div>
        )}
        <div className="row">
          <span>{t('batchCopies')}</span>
          <input type="number" min="1" max={batchMax} style={{ width: 90 }} value={s.copies ?? '1'} onChange={(e) => set({ copies: e.target.value })} />
          <small>{t('batchCopiesNote')}</small>
        </div>
        {total > 1 && (
          <p><strong>{t('batchTotal').replace('{n}', String(total))}</strong>
            {seconds > 0 && <> · {t('estTotal')}: {duration(seconds * total, t)}</>}</p>
        )}
      </details>
      {error && <p className="error">{error}</p>}
      <div className="actions">
        <button type="button" className="primary" disabled={busy || !!need || missing.length > 0} onClick={submit}>{total > 1 ? t('goN').replace('{n}', String(total)) : t('go')}</button>
        <button type="button" onClick={openAdvanced}>{t('openAdvanced')}</button>
        <span className="need">{missing.length ? t('needModels') : need}</span>
      </div>
      {!need && !missing.length && seconds > 0 && <p className="muted">{t('estTotal')}: {duration(seconds, t)} · {t('estNote')}</p>}
      </>}
    </>
  )
}
