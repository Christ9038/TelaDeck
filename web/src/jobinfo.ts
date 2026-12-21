// What a job is about, in words a person would use, and how long one like it takes.
import { enhanceSummary } from './enhance'
import { baseName, kindOf, type Job } from './lib'

const tags = /<\/?(?:d|scenetrans|cutoff)>/g
const labels = /<((?:Subject|Picture|Video|Audio|Scene) \d+)>/g

/** The first sentence of a structured H3 prompt's summary, else the prompt itself. */
export function promptTitle(prompt: string) {
  const body = (/(?:^|\n)summary:\s*([^\n]+)/.exec(prompt)?.[1]
    ?? /(?:^|\n)integrated_multimodal_description:\s*([^\n]+)/.exec(prompt)?.[1]
    ?? prompt.split('\n').find((l) => l.trim()) ?? '')
    .replace(/^\s*\[[^\]]*\]\s*/, '') // "[reference generation]"
    .replace(/^\[Shot \d+\]\s*/, '')
    .replace(tags, '')
    .replace(labels, '$1')
    .trim()
  return body
}

export function jobTitle(j: Job) {
  const { type, params } = j.request
  if (type === 'enhance') return enhanceSummary(params)
  if (type === 'pull') return `tela pull ${params.recipe?.[0] ?? ''}`
  const prompt = params.prompt?.[0]
  if (prompt) return promptTitle(prompt)
  return params.output?.[0] ? baseName(params.output[0]) : j.id
}

/** video, image or enhance: what the gallery filters on. */
/** A matting result with alpha. Upscaling or interpolating one would drop its transparency. */
export const isTransparent = (path: string) => /\/result_transparent\.\w+$/.test(path)

/**
 * A job's outputs with the one to show first. A matting job may also leave the clip it cut from
 * (result.*), which looks as if nothing happened; .mov comes last, as browsers cannot play it.
 */
export function shownOutputs(j: Job) {
  if (j.request.params.matte?.[0] !== 'on') return j.outputs
  const rank = (p: string) => (/result_transparent\.(png|webm)$/.test(p) ? 0 : /result_green\./.test(p) ? 1 : p.endsWith('.mov') ? 3 : 2)
  return [...j.outputs].sort((a, b) => rank(a) - rank(b))
}

export function jobKind(j: Job): 'video' | 'image' | 'enhance' | 'other' {
  if (j.request.type === 'enhance') return 'enhance'
  if (j.request.type === 'pull') return 'other'
  const out = j.outputs[0]
  return out ? (kindOf(out) === 'video' ? 'video' : kindOf(out) === 'image' ? 'image' : 'other') : j.request.params.format?.[0] === 'png' ? 'image' : 'video'
}

const clock = new Intl.DateTimeFormat(undefined, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
export const shortTime = (unix: number) => clock.format(new Date(unix * 1000))

/** "1344x768" or "0.92mp" as pixels per frame; 0 when it cannot tell. */
export function pixelsOf(size: string | undefined) {
  if (!size) return 0
  const wh = /^(\d+)x(\d+)$/.exec(size)
  if (wh) return +wh[1] * +wh[2]
  const mp = /^([\d.]+)mp$/i.exec(size)
  return mp ? +mp[1] * 1e6 : 0
}

/** What a render costs, in seconds per frame-pixel, from finished jobs on the same model when there are any. */
export function renderRate(history: Job[] | undefined, checkpoint?: string) {
  const rates = (same: boolean) => (history ?? [])
    .filter((j) => j.status === 'completed' && j.request.type === 'render' && j.started && j.finished && !j.request.params.guides
      && (!same || j.request.params.checkpoint?.[0] === checkpoint))
    .map((j) => {
      const frames = +(j.request.params.frames?.[0] ?? 0)
      const px = pixelsOf(j.request.params.size?.[0])
      return frames > 0 && px > 0 ? ((j.finished! - j.started!) / (frames * px)) : 0
    })
    .filter((r) => r > 0)
    .sort((a, b) => a - b)
  const pick = (r: number[]) => (r.length ? r[Math.floor(r.length / 2)] : 0)
  return pick(rates(true)) || pick(rates(false))
}

/** Seconds a render of this size is likely to take, or 0 without history. */
export function estimateRender(history: Job[] | undefined, params: Record<string, string[] | string | undefined>) {
  const one = (k: string) => (Array.isArray(params[k]) ? (params[k] as string[])[0] : (params[k] as string | undefined))
  const frames = +(one('frames') ?? 0)
  const px = pixelsOf(one('size'))
  const rate = renderRate(history, one('checkpoint'))
  return frames > 0 && px > 0 && rate > 0 ? rate * frames * px : 0
}

const starKey = 'teladeck.stars'
export const readStars = (): Set<string> => {
  try { return new Set(JSON.parse(localStorage.getItem(starKey) ?? '[]') as string[]) } catch { return new Set() }
}
export const writeStars = (s: Set<string>) => { try { localStorage.setItem(starKey, JSON.stringify([...s])) } catch { /* ignore */ } }
