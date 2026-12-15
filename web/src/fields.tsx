import { useEffect, useRef, useState } from 'react'
import type { Key } from './i18n'
import { baseName, bytes, errorText, fileURL, kindOf, quantSupported, thumbURL, uploadFiles, useApi, useApp, type Entry, type Field, type Job } from './lib'

/** A picture, or a video that shows its first frame and plays while hovered. */
function Thumb({ path, kind }: { path: string; kind: string }) {
  if (kind === 'image') return <img src={fileURL(path)} loading="lazy" alt="" />
  if (kind === 'video') {
    return (
      <video poster={thumbURL(path)} preload="none" muted loop playsInline
        onMouseEnter={(e) => {
          const v = e.currentTarget
          if (!v.src) v.src = fileURL(path)
          v.play().catch(() => {})
        }}
        onMouseLeave={(e) => { e.currentTarget.pause(); e.currentTarget.currentTime = 0 }} />
    )
  }
  return <span className="icon">{kind === 'audio' ? '🎵' : '📄'}</span>
}

type Tab = 'results' | 'uploads' | 'server'

/** Browses finished results, uploads and other allowed directories on the server. */
function Browser({ accept, onPick, onClose }: { accept?: string; onPick: (path: string) => void; onClose: () => void }) {
  const { t, system, lang } = useApp()
  const wanted = accept?.split(',')
  const jobs = useApi<Job[]>('/api/jobs')
  // Everything finished and of a wanted kind, newest first.
  const results = (jobs.data ?? []).filter((j) => j.status === 'completed').sort((a, b) => b.created - a.created)
    .flatMap((j) => j.outputs.filter((o) => !wanted || wanted.includes(kindOf(o))).map((o) => ({ path: o, kind: kindOf(o), note: j.request.params.prompt?.[0] ?? (j.request.params.input?.[0] ? `↳ ${baseName(j.request.params.input[0])}` : '') })))
    .slice(0, 60)
  const [tab, setTab] = useState<Tab | ''>('')
  const shown: Tab = tab || (results.length || !jobs.data ? 'results' : 'uploads')
  const [dir, setDir] = useState(system.uploads)
  const { data, error, reload } = useApi<{ dir: string; entries: Entry[] }>(`/api/files?dir=${encodeURIComponent(dir)}`)
  const entries = data?.entries.filter((e) => e.dir || !wanted || wanted.includes(e.kind)) ?? []
  const remove = async (path: string) => {
    if (!confirm(t('confirmDelete'))) return
    await fetch(`/api/files?path=${encodeURIComponent(path)}`, { method: 'DELETE' })
    reload()
  }
  const go = (next: Tab, to?: string) => { setTab(next); if (to) setDir(to) }
  return (
    <div className="modal" onClick={onClose}>
      <div className="panel" onClick={(e) => e.stopPropagation()}>
        <div className="row wrap">
          <div className="segmented grow">
            <button type="button" className={shown === 'results' ? 'primary' : ''} onClick={() => go('results')}>{t('generated')}</button>
            <button type="button" className={shown === 'uploads' ? 'primary' : ''} onClick={() => go('uploads', system.uploads)}>{t('uploaded')}</button>
            <button type="button" className={shown === 'server' ? 'primary' : ''} onClick={() => go('server')}>{t('folders')}</button>
          </div>
          <button type="button" onClick={onClose}>{t('close')}</button>
        </div>
        {shown === 'results' ? (
          <div className="files">
            {results.map((r) => (
              <div className="file" key={r.path}>
                <button type="button" className="pick" title={r.note} onClick={() => onPick(r.path)}>
                  <Thumb path={r.path} kind={r.kind} />
                  <span>{r.note || baseName(r.path)}</span>
                </button>
              </div>
            ))}
            {!results.length && <p className="muted">{t('noResults')}</p>}
          </div>
        ) : (
          <>
            {shown === 'server' && (
              <div className="row">
                <select value="" onChange={(e) => setDir(e.target.value)}>
                  <option value="">{dir}</option>
                  {system.roots.map((r, i) => <option key={i} value={r}>{r}</option>)}
                </select>
                <button type="button" onClick={() => setDir(dir.replace(/\/[^/]+$/, '') || '/')}>{t('up')}</button>
              </div>
            )}
            {error ? <p className="error">{errorText(error, lang)}</p> : null}
            <div className="files">
              {entries.map((e) => (
                <div className="file" key={e.path}>
                  <button type="button" className="pick" onClick={() => (e.dir ? go('server', e.path) : onPick(e.path))}>
                    {e.dir ? <span className="icon">📁</span> : <Thumb path={e.path} kind={e.kind} />}
                    <span>{e.name}</span>
                    {!e.dir && <small>{bytes(e.size)}</small>}
                  </button>
                  {dir === system.uploads && !e.dir && <button type="button" className="x" title={t('delete')} onClick={() => remove(e.path)}>×</button>}
                </div>
              ))}
              {!entries.length && !error && <p className="muted">{t('empty')}</p>}
            </div>
            {shown === 'server' && dir !== system.uploads && <button type="button" onClick={() => onPick(dir)}>{t('choose')} {baseName(dir)}/</button>}
          </>
        )}
      </div>
    </div>
  )
}

/** A path input with upload and server browsing. */
export function PathInput({ value, onChange, accept, list, placeholder }: {
  value: string; onChange: (v: string) => void; accept?: string; list?: string[]; placeholder?: string
}) {
  const { t, lang } = useApp()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  const id = useRef(`dl-${Math.random().toString(36).slice(2)}`).current
  const upload = async (files: FileList | null) => {
    if (!files?.length) return
    setBusy(true)
    try {
      onChange((await uploadFiles(files))[0].path)
    } catch (e) {
      alert(errorText(e, lang))
    }
    setBusy(false)
  }
  return (
    <div className="row path" onDragOver={(e) => e.preventDefault()} onDrop={(e) => { e.preventDefault(); upload(e.dataTransfer.files) }}>
      <input value={value} list={list ? id : undefined} placeholder={placeholder ?? t('path')} onChange={(e) => onChange(e.target.value)} title={value} />
      {list && <datalist id={id}>{list.map((v) => <option key={v} value={v} />)}</datalist>}
      <button type="button" disabled={busy} onClick={() => input.current?.click()}>{busy ? t('uploading') : t('upload')}</button>
      <button type="button" onClick={() => setOpen(true)}>{t('browse')}</button>
      <input ref={input} type="file" hidden onChange={(e) => { upload(e.target.files); e.target.value = '' }} />
      {open && <Browser accept={accept} onClose={() => setOpen(false)} onPick={(p) => { onChange(p); setOpen(false) }} />}
    </div>
  )
}

const split = (v: string) => v.split(':')

/** Editor for one "path[:suffix...]" entry of a repeatable flag. */
function Item({ field, value, onChange }: { field: Field; value: string; onChange: (v: string) => void }) {
  const { t, schema, models, cc } = useApp()
  const [path, ...rest] = split(value)
  const join = (parts: string[]) => onChange(parts.join(':').replace(/:+$/, ''))
  const names = (folder: string) => models.filter((m) => m.folder === folder).map((m) => m.name)

  if (field.t === 'quant') {
    const [part, ...type] = value.split('=')
    const choice = type.join('=')
    return (
      <div className="row">
        <select value={part} onChange={(e) => onChange(`${e.target.value}=${schema.quantParts[e.target.value][0]}`)}>
          {Object.keys(schema.quantParts).map((k) => <option key={k}>{k}</option>)}
        </select>
        <select value={choice} onChange={(e) => onChange(`${part}=${e.target.value}`)}>
          {(schema.quantParts[part] ?? []).map((k) => (
            <option key={k} value={k} disabled={!quantSupported(cc, part, k)}>{k}{quantSupported(cc, part, k) ? '' : ` (✕ sm_${cc})`}</option>
          ))}
        </select>
      </div>
    )
  }
  if (field.t === 'ref') {
    const promptOnly = rest.includes('prompt')
    const size = rest.find((s) => !/^w/i.test(s) && s !== 'prompt') ?? ''
    const win = rest.find((s) => /^w/i.test(s)) ?? ''
    const kind = kindOf(path)
    const build = (s: string, w: string, only: boolean) => join([path, ...[s, w, only ? 'prompt' : ''].filter(Boolean)])
    return (
      <div className="item">
        <PathInput value={path} accept="image,video,audio" onChange={(p) => join([p, ...rest])} />
        <div className="row">
          {kind && kind !== 'audio' && (
            <>
              <input placeholder={`${t('size')} (${kind === 'video' ? '0.23mp' : '0.92mp / 512x512 / match / max'})`} value={size} onChange={(e) => build(e.target.value, win, promptOnly)} />
              <input placeholder={`${t('windows')} (w0-2)`} value={win} onChange={(e) => build(size, e.target.value, promptOnly)} />
              <label className="check" title={t('promptOnlyHint')}><input type="checkbox" checked={promptOnly} onChange={(e) => build(size, win, e.target.checked)} />{t('promptOnly')}</label>
            </>
          )}
          {kind === 'image' && <img className="thumb" src={fileURL(path)} alt="" />}
          {kind === 'audio' && <audio src={fileURL(path)} controls preload="metadata" />}
        </div>
      </div>
    )
  }
  if (field.t === 'extend') {
    const frames = rest.find((s) => /^\d+$/.test(s)) ?? ''
    const at = rest.find((s) => s.startsWith('at='))?.slice(3) ?? ''
    const noAudio = rest.includes('no-audio')
    const soft = rest.includes('soft')
    const build = (f: string, a: string, na: boolean, so: boolean) =>
      join([path, ...[f, a ? `at=${a}` : '', na ? 'no-audio' : '', so ? 'soft' : ''].filter(Boolean)])
    return (
      <div className="item">
        <PathInput value={path} accept="video" onChange={(p) => join([p, ...rest])} />
        <div className="row wrap">
          <input type="number" min="1" placeholder={`${t('extendFrames')} (5+17k / 39+51k)`} value={frames} onChange={(e) => build(e.target.value, at, noAudio, soft)} />
          <input type="number" placeholder={`${t('extendAt')} (0, -1…)`} value={at} onChange={(e) => build(frames, e.target.value, noAudio, soft)} />
          <label className="check"><input type="checkbox" checked={noAudio} onChange={(e) => build(frames, at, e.target.checked, soft)} />{t('extendNoAudio')}</label>
          <label className="check" title={t('extendSoftHint')}><input type="checkbox" checked={soft} onChange={(e) => build(frames, at, noAudio, e.target.checked)} />{t('extendSoft')}</label>
        </div>
        {kindOf(path) === 'video' && <video className="thumb" src={fileURL(path)} controls muted preload="metadata" />}
      </div>
    )
  }
  if (field.t === 'lora' || field.t === 'refmod' || field.t === 'dial') {
    const lora = field.t === 'lora'
    const dial = field.t === 'dial'
    const [a = '', b = ''] = rest
    const set = (x: string, y: string) => join(y ? [path, x || '1', y] : [path, x])
    // tela looks bare dial names up in dials/ and then in loras/dials/.
    const choices = dial
      ? [...names('dials'), ...names('loras').filter((n) => n.startsWith('dials/')).map((n) => n.slice(6))]
      : names(lora ? 'loras' : 'refmods')
    return (
      <div className="item">
        <PathInput value={path} list={[...choices, 'none']} onChange={(p) => join([p, ...rest])} />
        <div className="row">
          <input placeholder={`${t('strength')} (1.0)`} value={a} onChange={(e) => set(e.target.value, b)} />
          {dial ? (
            <select value={b} onChange={(e) => set(a, e.target.value)} title={t('dialHoldHint')}>
              <option value="">{t('dialHold')}: {t('default')}</option>
              <option value="hold">hold</option>
            </select>
          ) : lora ? (
            <select value={b} onChange={(e) => set(a, e.target.value)}>
              <option value="">{t('mode')}: {t('default')}</option>
              {['fold', 'branch', 'ref'].map((m) => <option key={m}>{m}</option>)}
            </select>
          ) : (
            <input placeholder={`${t('copies')} (1)`} value={b} onChange={(e) => set(a, e.target.value)} />
          )}
        </div>
      </div>
    )
  }
  return <PathInput value={value} accept={field.t === 'guides' ? 'video' : field.accept} onChange={onChange} />
}

function MaskInput({ value, onChange, accept }: { value: string; onChange: (v: string) => void; accept?: string }) {
  const { t } = useApp()
  const [path, ...mods] = split(value)
  const num = (k: string) => mods.find((m) => m.startsWith(`${k}=`))?.split('=')[1] ?? ''
  const invert = mods.includes('invert') || mods.includes('inv')
  const build = (p: string, inv: boolean, grow: string, feather: string) =>
    onChange([p, inv ? 'invert' : '', grow ? `grow=${grow}` : '', feather ? `feather=${feather}` : ''].filter(Boolean).join(':'))
  return (
    <div className="item">
      <PathInput value={path} accept={accept} onChange={(p) => build(p, invert, num('grow'), num('feather'))} />
      <div className="row">
        <label className="check"><input type="checkbox" checked={invert} onChange={(e) => build(path, e.target.checked, num('grow'), num('feather'))} />{t('invert')}</label>
        <input type="number" min="0" placeholder={t('grow')} value={num('grow')} onChange={(e) => build(path, invert, e.target.value, num('feather'))} />
        <input type="number" min="0" placeholder={t('feather')} value={num('feather')} onChange={(e) => build(path, invert, num('grow'), e.target.value)} />
      </div>
    </div>
  )
}

export function List({ field, values, onChange }: { field: Field; values: string[]; onChange: (v: string[]) => void }) {
  const { t, schema } = useApp()
  // Rows keep an empty entry while the user fills it in; empties are dropped on submit.
  const blank = field.t === 'quant' ? `dit=${schema.quantParts.dit[1]}` : ''
  return (
    <div className="list">
      {values.map((v, i) => (
        <div className="row top" key={i}>
          <div className="grow"><Item field={field} value={v} onChange={(n) => onChange(values.map((x, j) => (i === j ? n : x)))} /></div>
          <button type="button" className="x" title={t('remove')} onClick={() => onChange(values.filter((_, j) => j !== i))}>×</button>
        </div>
      ))}
      <button type="button" onClick={() => onChange([...values, blank])}>+ {t('add')}</button>
    </div>
  )
}

const audioModes = ['', 'generate', 'forced', 'none'] as const

/** Audio handling: a mode word, or an audio file used as the soundtrack. */
function AudioMode({ value, accept, voiceRef, onChange }: { value: string; accept?: string; voiceRef: boolean; onChange: (v: string) => void }) {
  const { t } = useApp()
  const [file, setFile] = useState(false)
  // "<mode|file>[:<start>-<end>]": the window locks only that part of the track.
  const [base, ...spanParts] = value.split(':')
  const [from = '', to = ''] = spanParts.join(':').split('-')
  const isMode = (audioModes as readonly string[]).includes(base)
  const shown = !isMode || file ? 'file' : base
  const withSpan = (b: string, f: string, e: string) => onChange(b && (f || e) ? `${b}:${f}-${e}` : b)
  const labels: Record<string, Key> = { '': 'audioDefault', generate: 'audioGenerate', forced: 'audioForced', none: 'audioNone', file: 'audioFile' }
  return (
    <>
      <select value={shown} onChange={(e) => {
        const v = e.target.value
        setFile(v === 'file')
        onChange(v === 'file' ? '' : v)
      }}>
        {[...audioModes, 'file'].map((m) => <option key={m} value={m}>{t(labels[m])}</option>)}
      </select>
      {shown === 'file' && <PathInput value={isMode ? '' : base} accept={accept} onChange={(p) => withSpan(p, from, to)} />}
      {(shown === 'file' ? !isMode : shown === 'forced') && (
        <div className="row" title={t('audioWindowHint')}>
          <input placeholder={`${t('audioFrom')} (0.4s)`} value={from} onChange={(e) => withSpan(base, e.target.value, to)} />
          <input placeholder={`${t('audioTo')} (2.8s)`} value={to} onChange={(e) => withSpan(base, from, e.target.value)} />
        </div>
      )}
      {voiceRef && (shown === '' || shown === 'forced') && (
        <div className="error">
          {t('voiceWarn')} <button type="button" onClick={() => { setFile(false); onChange('generate') }}>{t('voiceSet')}</button>
        </div>
      )}
      {voiceRef && shown === 'generate' && <small>{t('voiceOk')}</small>}
    </>
  )
}

export function FieldInput({ field, value, onChange, voiceRef }: { field: Field; value: string | string[] | undefined; onChange: (v: string | string[]) => void; voiceRef?: boolean }) {
  const { t, p, models } = useApp()
  const one = typeof value === 'string' ? value : ''
  const names = models.filter((m) => m.folder === field.dir).map((m) => m.name)
  const hint = field.d ? `${t('default')}: ${field.d}` : ''
  const id = `f-${field.k}`
  let input
  if (field.repeat) {
    input = <List field={field} values={Array.isArray(value) ? value : []} onChange={onChange} />
  } else if (field.t === 'text') {
    input = <textarea id={id} rows={field.k === 'prompt' ? 6 : 2} value={one} onChange={(e) => onChange(e.target.value)} />
  } else if (field.t === 'enum' || field.t === 'onoff') {
    input = (
      <select id={id} value={one} onChange={(e) => onChange(e.target.value)}>
        <option value="">{field.d ? `${t('default')} (${field.d})` : t('unset')}</option>
        {(field.t === 'onoff' ? ['on', 'off'] : field.o!).map((o) => <option key={o}>{o}</option>)}
      </select>
    )
  } else if (field.t === 'mask') {
    input = <MaskInput value={one} accept={field.accept} onChange={onChange} />
  } else if (field.t === 'file' || field.t === 'path') {
    input = <PathInput value={one} accept={field.accept} onChange={onChange} />
  } else if (field.t === 'model') {
    input = <PathInput value={one} list={names} onChange={onChange} />
  } else if (field.t === 'audio') {
    input = <AudioMode value={one} accept={field.accept} voiceRef={!!voiceRef} onChange={onChange} />
  } else if (field.t === 'combo') {
    input = (
      <>
        <input id={id} list={`${id}-list`} value={one} placeholder={hint} onChange={(e) => onChange(e.target.value)} />
        <datalist id={`${id}-list`}>{field.o!.map((o) => <option key={o} value={o} />)}</datalist>
      </>
    )
  } else {
    const numeric = field.t === 'int' || field.t === 'float'
    input = <input id={id} type={numeric ? 'number' : 'text'} step={field.t === 'float' ? 'any' : 1} min={field.min} max={field.max} value={one} placeholder={hint} onChange={(e) => onChange(e.target.value)} />
  }
  return (
    <div className={`field ${field.repeat || field.t === 'text' || field.t === 'mask' ? 'wide' : ''}`}>
      <label htmlFor={id}>{p(field.l)} <code>{field.k === 'output' ? '-o' : `--${field.k}`}</code></label>
      {input}
      {field.h && <small>{p(field.h)}</small>}
    </div>
  )
}

/** Paints a black/white mask over an image or the first frame of a video. */
export function MaskEditor({ source, onMask }: { source: string; onMask: (path: string) => void }) {
  const { t, lang } = useApp()
  const media = useRef<HTMLImageElement & HTMLVideoElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const last = useRef<[number, number] | null>(null)
  const [brush, setBrush] = useState(40)
  const [erase, setErase] = useState(false)
  const video = kindOf(source) === 'video'
  const [size, setSize] = useState<[number, number]>([0, 0])
  useEffect(() => setSize([0, 0]), [source])
  const paint = (e: React.PointerEvent) => {
    const c = canvas.current!
    const r = c.getBoundingClientRect()
    const at: [number, number] = [((e.clientX - r.left) * c.width) / r.width, ((e.clientY - r.top) * c.height) / r.height]
    const g = c.getContext('2d')!
    g.globalCompositeOperation = erase ? 'destination-out' : 'source-over'
    g.strokeStyle = '#fff'
    g.lineWidth = (brush * c.width) / r.width
    g.lineCap = 'round'
    g.beginPath()
    g.moveTo(...(last.current ?? at))
    g.lineTo(...at)
    g.stroke()
    last.current = at
  }
  const save = () => {
    const out = document.createElement('canvas')
    ;[out.width, out.height] = size
    const g = out.getContext('2d')!
    g.fillStyle = '#000'
    g.fillRect(0, 0, out.width, out.height)
    g.drawImage(canvas.current!, 0, 0)
    out.toBlob(async (blob) => {
      try {
        onMask((await uploadFiles([new File([blob!], 'mask.png', { type: 'image/png' })]))[0].path)
      } catch (e) {
        alert(errorText(e, lang))
      }
    }, 'image/png')
  }
  return (
    <div>
      <div className="row">
        <label>{t('brush')} <input type="range" min="4" max="200" value={brush} onChange={(e) => setBrush(+e.target.value)} /></label>
        <label className="check"><input type="checkbox" checked={erase} onChange={(e) => setErase(e.target.checked)} />{t('erase')}</label>
        <button type="button" onClick={() => canvas.current?.getContext('2d')!.clearRect(0, 0, ...size)}>{t('clear')}</button>
        <button type="button" className="primary" disabled={!size[0]} onClick={save}>{t('useMask')}</button>
      </div>
      <div className="paint">
        {video ? (
          <video key={source} ref={media} src={fileURL(source)} muted preload="auto" onLoadedData={() => setSize([media.current!.videoWidth, media.current!.videoHeight])} />
        ) : (
          <img key={source} ref={media} src={fileURL(source)} alt="" onLoad={() => setSize([media.current!.naturalWidth, media.current!.naturalHeight])} />
        )}
        <canvas
          key={`c-${source}`} ref={canvas} width={size[0]} height={size[1]}
          onPointerDown={(e) => { e.currentTarget.setPointerCapture(e.pointerId); last.current = null; paint(e) }}
          onPointerMove={(e) => { if (e.buttons & 1) paint(e) }}
        />
      </div>
    </div>
  )
}
