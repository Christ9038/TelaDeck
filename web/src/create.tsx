// Pages that submit work: generate, inpaint, storyboard, batch, refmod, quantize.
import { useRef } from 'react'
import { List, MaskEditor, PathInput } from './fields'
import { emptyForm, JobForm, type FormState } from './form'
import { api, baseName, bytes, useApi, useApp, useDraft, type ModelFile, type Values } from './lib'
import type { Key } from './i18n'

const common = { 'quant': ['dit=w4a8', 'vae-video-dec=int8'] }
const pika = ['pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:branch']
const lightx = {
  checkpoint: 'minimax_h3_fl2va_pruned_int8_convrot.safetensors', quant: ['dit=int8', 'vae-video-dec=int8'],
  lora: ['minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0'], sampler: 'euler', cfg: '1.0', shift: '6/3',
  knots: '1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0', audio: 'generate',
}

const int8For: Record<string, string> = {
  'minimax-h3-ref2va-int4.safetensors': 'minimax_h3_ref2va_pruned_int8_convrot.safetensors',
  'minimax-h3-image-int4.safetensors': 'minimax_h3_image_pruned_int8_convrot.safetensors',
  'viggle-remake-swap-int4.safetensors': 'viggle_remake_swap_pruned_int8_convrot.safetensors',
}

// Taken from the CLI recipes in tela's docs/cli.md.
const recipes: [Key, Values][] = [
  ['ref2va', { ...common, checkpoint: 'minimax-h3-ref2va-int4.safetensors', lora: pika, spark: 'on', ref: [''] }],
  ['t2v', { ...lightx, size: '1280x704', frames: '73' }],
  ['fl2va', { ...lightx, frames: '124', 'first-frame': '', 'last-frame': '' }],
  ['t2i', { checkpoint: 'minimax-h3-ref2va-int4.safetensors', quant: ['dit=w4a8'], lora: pika, format: 'png', size: '1216x1664', seed: '-1' }],
  ['hiRes', { checkpoint: 'minimax-h3-image-int4.safetensors', quant: ['dit=w4a8'], lora: ['none'], 'image-vae': 'auto', format: 'png', size: '3552x4736', seed: '-1' }],
  ['remake', { preset: 'viggle-remake', checkpoint: 'viggle-remake-swap-int4.safetensors', quant: ['dit=w4a8'], size: '0.57mp', ref: ['', ''] }],
]

/** Swaps a recipe's INT4 checkpoint for the INT8 one when only that is installed. */
function fit(values: Values, installed: string[]): Values {
  const want = values.checkpoint as string
  const alt = int8For[want]
  if (!alt || installed.includes(want) || !installed.includes(alt)) return values
  const lora = (values.lora as string[] | undefined)?.map((l) => l.replace(/:branch$/, ''))
  const quant = (values.quant as string[]).map((q) => (q.startsWith('dit=') ? 'dit=int8' : q))
  return { ...values, checkpoint: alt, quant, ...(lora && { lora }) }
}

export function Generate() {
  const { t, models } = useApp()
  const installed = models.filter((m) => m.folder === 'diffusion_models').map((m) => m.name)
  const [state, setState] = useDraft<FormState>('generate', emptyForm)
  return (
    <>
      <h1>{t('generate')}</h1>
      <div className="card">
        <strong>{t('recipes')}</strong>
        <div className="row wrap">
          {recipes.map(([key, values]) => (
            <button type="button" key={key} onClick={() => setState({ extra: '', values: { prompt: state.values.prompt ?? '', ...fit(values, installed) } })}>{t(key)}</button>
          ))}
        </div>
        <small>{t('recipeNote')}</small>
      </div>
      <JobForm type="render" state={state} setState={setState} open={['basic', 'refs', 'size']} />
    </>
  )
}

export function Inpaint() {
  const { t } = useApp()
  const [state, setState] = useDraft<FormState>('inpaint', emptyForm)
  const canvas = typeof state.values.canvas === 'string' ? state.values.canvas : ''
  const set = (k: string, v: string) => setState({ ...state, values: { ...state.values, [k]: v } })
  return (
    <>
      <h1>{t('inpaint')}</h1>
      <div className="card">
        <strong>{t('maskTitle')}</strong>
        <p className="muted">{t('maskHint')}</p>
        <PathInput value={canvas} accept="image,video" onChange={(v) => set('canvas', v)} />
        {canvas && (
          <MaskEditor source={canvas} onMask={(path) => setState({
            ...state,
            values: { ...state.values, mask: `${path}:feather=12`, format: /\.(mp4|mov|mkv|webm|avi)$/i.test(canvas) ? 'mp4' : 'png' },
          })} />
        )}
      </div>
      <JobForm type="render" state={state} setState={setState} open={['basic', 'edit']} />
    </>
  )
}

type Shot = {
  prompt: string; prompt_neg?: string; frames?: number; seconds?: number; seed?: number; cfg?: number
  refmod?: string | string[]; ref?: string | string[]; first_frame?: string; last_frame?: string; chain?: boolean
}
const asList = (v?: string | string[]) => (v === undefined ? [] : Array.isArray(v) ? v : [v])

function ShotCard({ shot, index, onChange, onRemove }: { shot: Shot; index: number; onChange: (s: Shot) => void; onRemove: () => void }) {
  const { t, schema } = useApp()
  const field = (k: string) => schema.render.find((f) => f.k === k)!
  const set = (patch: Partial<Shot>) => onChange(Object.fromEntries(Object.entries({ ...shot, ...patch }).filter(([, v]) => v !== undefined && v !== '')) as Shot)
  const num = (k: 'frames' | 'seconds' | 'seed' | 'cfg') => (
    <label className="field">{t(k)}<input type="number" step="any" value={shot[k] ?? ''} onChange={(e) => set({ [k]: e.target.value === '' ? undefined : Number(e.target.value) })} /></label>
  )
  return (
    <div className="card">
      <div className="row"><strong className="grow">{t('shot')} {index + 1}</strong><button type="button" className="x" onClick={onRemove}>×</button></div>
      <label className="field">{t('prompt')}<textarea rows={3} value={shot.prompt ?? ''} onChange={(e) => onChange({ ...shot, prompt: e.target.value })} /></label>
      <label className="field">{t('negative')}<input value={shot.prompt_neg ?? ''} onChange={(e) => set({ prompt_neg: e.target.value })} /></label>
      <div className="grid">
        {num('seconds')}{num('frames')}{num('seed')}{num('cfg')}
        <label className="field">{t('chain')}
          <select value={shot.chain === undefined ? '' : String(shot.chain)} onChange={(e) => set({ chain: e.target.value === '' ? undefined : e.target.value === 'true' })}>
            <option value="">{t('auto')}</option><option value="true">{t('yes')}</option><option value="false">{t('no')}</option>
          </select>
        </label>
        <label className="field">{t('firstFrame')}<PathInput value={shot.first_frame ?? ''} accept="image" list={['prev', 'none']} onChange={(v) => set({ first_frame: v })} /></label>
        <label className="field">{t('lastFrame')}<PathInput value={shot.last_frame ?? ''} accept="image" list={['prev', 'none']} onChange={(v) => set({ last_frame: v })} /></label>
      </div>
      <div className="field"><span>{t('refs')}</span><List field={field('ref')} values={asList(shot.ref)} onChange={(v) => set({ ref: v.length ? v : undefined })} /></div>
      <div className="field"><span>{t('refmods')}</span><List field={field('refmod')} values={asList(shot.refmod)} onChange={(v) => set({ refmod: v.length ? v : undefined })} /></div>
    </div>
  )
}

export function Storyboard() {
  const { t } = useApp()
  const [state, setState] = useDraft<FormState>('storyboard', emptyForm)
  const [shots, setShots] = useDraft<Shot[]>('shots', [{ prompt: '' }])
  const file = useRef<HTMLInputElement>(null)
  const clean = shots.map((s) => {
    const out: Shot = { ...s }
    if (out.ref) out.ref = asList(out.ref).filter(Boolean)
    if (out.refmod) out.refmod = asList(out.refmod).filter(Boolean)
    return out
  })
  const importFile = async (f?: File) => {
    if (!f) return
    try {
      const doc = JSON.parse(await f.text())
      const list = Array.isArray(doc) ? doc : doc.shots
      if (!Array.isArray(list)) throw new Error('shots[]')
      setShots(list)
    } catch (e) {
      alert(String(e))
    }
  }
  const exportFile = () => {
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob([JSON.stringify({ shots: clean }, null, 2)], { type: 'application/json' }))
    a.download = 'storyboard.json'
    a.click()
    URL.revokeObjectURL(a.href)
  }
  return (
    <>
      <h1>{t('storyboard')}</h1>
      <div className="row">
        <button type="button" onClick={() => file.current?.click()}>{t('importJson')}</button>
        <button type="button" onClick={exportFile}>{t('exportJson')}</button>
        <input ref={file} type="file" accept=".json" hidden onChange={(e) => { importFile(e.target.files?.[0]); e.target.value = '' }} />
      </div>
      {shots.map((s, i) => (
        <ShotCard key={i} index={i} shot={s} onChange={(n) => setShots(shots.map((x, j) => (i === j ? n : x)))} onRemove={() => setShots(shots.filter((_, j) => j !== i))} />
      ))}
      <p><button type="button" onClick={() => setShots([...shots, { prompt: '' }])}>+ {t('addShot')}</button></p>
      <JobForm type="render" state={state} setState={setState} open={['model', 'size']} hide={['prompt', 'format', 'first-frame', 'last-frame', 'request']} merge={{ shots: JSON.stringify(clean) }} />
    </>
  )
}

export function Batch() {
  const { t, schema } = useApp()
  const [state, setState] = useDraft<FormState>('batch', emptyForm)
  const [guides, setGuides] = useDraft<string[]>('guides', [''])
  return (
    <>
      <h1>{t('batch')}</h1>
      <div className="card">
        <strong>{t('guides')} <code>--guides</code></strong>
        <List field={schema.render.find((f) => f.k === 'guides')!} values={guides} onChange={setGuides} />
      </div>
      <JobForm type="render" state={state} setState={setState} open={['basic', 'refs']} hide={['request']} merge={{ guides: guides.filter(Boolean) }} />
    </>
  )
}

export function RefMod() {
  const { t, refreshModels } = useApp()
  const [state, setState] = useDraft<FormState>('refmod', emptyForm)
  const { data, reload } = useApi<ModelFile[]>('/api/refmods', 5000)
  const remove = async (name: string) => {
    if (!confirm(t('confirmDelete'))) return
    await api(`/api/refmods?name=${encodeURIComponent(name)}`, 'DELETE').catch((e) => alert(e.message))
    reload()
    refreshModels()
  }
  return (
    <>
      <h1>{t('refmod')}</h1>
      <div className="card">
        <strong>{t('existing')}</strong>
        {data?.length ? (
          <table><tbody>{data.map((m) => (
            <tr key={m.path}><td>{baseName(m.name)}</td><td className="muted">{m.path}</td><td>{bytes(m.size)}</td>
              <td><button type="button" onClick={() => remove(m.name)}>{t('delete')}</button></td></tr>
          ))}</tbody></table>
        ) : <p className="muted">{t('empty')}</p>}
      </div>
      <JobForm type="refmod" state={state} setState={setState} open={['basic', 'refs', 'output']} />
    </>
  )
}

export function Quantize() {
  const { t } = useApp()
  const [state, setState] = useDraft<FormState>('quantize', emptyForm)
  return (
    <>
      <h1>{t('quantize')}</h1>
      <JobForm type="quantize" state={state} setState={setState} open={['model', 'output']} />
    </>
  )
}
