import { createContext, useCallback, useContext, useEffect, useState } from 'react'
import { dict, type Key, type Lang, type Pair } from './i18n'

export type Field = {
  adv?: boolean // shown at the advanced level
  k: string; g: string; t: string; o?: string[]; d?: string; dir?: string; accept?: string
  repeat?: boolean; min?: number; max?: number; l: Pair; h?: Pair
}
export type Schema = {
  telaVersion: string; groups: Record<string, Pair>; quantParts: Record<string, string[]>
  render: Field[]; refmod: Field[]; quantize: Field[]; env: { k: string; l: Pair }[]
}
/** How much of the UI is shown; it never limits the API. */
export const levels = ['basic', 'advanced', 'expert'] as const
export type Level = (typeof levels)[number]
export type Values = Record<string, string | string[]>
export type Job = {
  id: string; status: string; executor?: string; progress: number; step: number; steps: number
  stage?: string
  created: number; started?: number; finished?: number; error?: string; command?: string[]; outputs: string[]
  request: { type: string; params: Record<string, string[]>; extra?: string[] }
}
export type Entry = { name: string; path: string; dir: boolean; size: number; kind: string }
export type ModelFile = { folder: string; name: string; path: string; size: number }
export type System = {
  teladeck: string; tela: string; telaOK: boolean; telaPath: string; dataDir: string; uploads: string
  outputDir: string; modelsDir: string; roots: string[]; queued: number; running: number
}

export type App = {
  lang: Lang; t: (k: Key) => string; p: (pair: Pair) => string
  schema: Schema; models: ModelFile[]; refreshModels: () => void; system: System
  cc: number // GPU compute capability from tela doctor; 0 when unknown
  level: Level; setLevel: (l: Level) => void
}
/** tela's documented per-architecture limits on --quant. */
export function quantSupported(cc: number, part: string, type: string) {
  if (!cc) return true
  const blackwell = cc === 120 || cc === 121
  if (part === 'text' && type.startsWith('nvfp4')) return blackwell || cc === 86 || cc === 89
  if (type.startsWith('nvfp4') || (part.startsWith('attn') && type === 'fp4')) return blackwell
  if (type === 'w4a4' || (part === 'vae-video-dec' && type === 'int4')) return cc === 86 || cc === 89
  return true
}

export const Ctx = createContext<App>(null!)
export const useApp = () => useContext(Ctx)
export const translate = (lang: Lang) => ({
  p: (pair: Pair) => pair[lang === 'zh' ? 1 : 0],
  t: (k: Key) => dict[k][lang === 'zh' ? 1 : 0],
})

export class ApiError extends Error {
  constructor(public status: number, public en: string, public zh?: string) { super(en) }
}
export const errorText = (e: unknown, lang: Lang) =>
  e instanceof ApiError && lang === 'zh' && e.zh ? e.zh : e instanceof Error ? e.message : String(e)

export async function api<T = unknown>(path: string, method = 'GET', body?: unknown): Promise<T> {
  const form = body instanceof FormData
  const res = await fetch(path, {
    method,
    headers: body && !form ? { 'Content-Type': 'application/json' } : undefined,
    body: body ? (form ? body : JSON.stringify(body)) : undefined,
  })
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    if (res.status === 401 && path !== '/api/login') window.dispatchEvent(new Event('unauthorized'))
    throw new ApiError(res.status, data?.error?.message ?? res.statusText, data?.error?.message_zh)
  }
  return data as T
}

export async function uploadFiles(list: FileList | File[]) {
  const form = new FormData()
  for (const f of Array.from(list)) form.append('file', f, f.name)
  return api<Entry[]>('/api/files', 'POST', form)
}

/**
 * Speech with a quiet lead-in. The model keeps the portrait's closed mouth for
 * about half a second at the start, so speech that begins at 0 s goes unspoken
 * on screen; a short silence first lets the lips start together with the voice.
 */
export const speechLead = 0.6
export async function withLeadIn(path: string, lead = speechLead) {
  const bytes = await (await fetch(fileURL(path))).arrayBuffer()
  const ctx = new AudioContext()
  const audio = await ctx.decodeAudioData(bytes)
  await ctx.close()
  const rate = audio.sampleRate
  const pad = Math.round(lead * rate)
  const n = audio.length + pad
  const mono = new Float32Array(n)
  for (let c = 0; c < audio.numberOfChannels; c++) {
    const ch = audio.getChannelData(c)
    for (let i = 0; i < ch.length; i++) mono[pad + i] += ch[i] / audio.numberOfChannels
  }
  const wav = new DataView(new ArrayBuffer(44 + n * 2))
  const str = (o: number, s: string) => { for (let i = 0; i < s.length; i++) wav.setUint8(o + i, s.charCodeAt(i)) }
  str(0, 'RIFF'); wav.setUint32(4, 36 + n * 2, true); str(8, 'WAVEfmt '); wav.setUint32(16, 16, true)
  wav.setUint16(20, 1, true); wav.setUint16(22, 1, true); wav.setUint32(24, rate, true); wav.setUint32(28, rate * 2, true)
  wav.setUint16(32, 2, true); wav.setUint16(34, 16, true); str(36, 'data'); wav.setUint32(40, n * 2, true)
  for (let i = 0; i < n; i++) wav.setInt16(44 + i * 2, Math.max(-1, Math.min(1, mono[i])) * 0x7fff, true)
  const name = `${baseName(path).replace(/\.[^.]+$/, '')}-lead.wav`
  const [saved] = await uploadFiles([new File([wav.buffer], name, { type: 'audio/wav' })])
  return saved.path
}

export const fileURL = (path: string, download = false) =>
  `/api/file?path=${encodeURIComponent(path)}${download ? '&download=1' : ''}`
export const thumbURL = (path: string) => `/api/thumb?path=${encodeURIComponent(path)}`
export const kindOf = (path: string) => {
  const ext = path.split('.').pop()?.toLowerCase() ?? ''
  if (['png', 'jpg', 'jpeg', 'webp', 'bmp'].includes(ext)) return 'image'
  if (['mp4', 'mov', 'mkv', 'webm', 'avi'].includes(ext)) return 'video'
  if (['wav', 'mp3', 'flac', 'ogg', 'm4a'].includes(ext)) return 'audio'
  return ''
}
export const baseName = (p: string) => p.split('/').pop() ?? p
export const bytes = (n: number) => (n >= 1e9 ? `${(n / 1e9).toFixed(2)} GB` : `${(n / 1e6).toFixed(1)} MB`)

/** Polls a JSON endpoint; reload() refreshes immediately. */
export function useApi<T>(path: string, interval = 0) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<unknown>()
  const reload = useCallback(
    () => api<T>(path).then((d) => { setData(d); setError(undefined) }, setError),
    [path],
  )
  useEffect(() => {
    reload()
    if (!interval) return
    const id = setInterval(reload, interval)
    return () => clearInterval(id)
  }, [reload, interval])
  return { data, error, reload }
}

const drafts = new Map<string, unknown>()
const draftKey = (key: string) => `teladeck.draft.${key}`
const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

/** A draft from memory, else from the browser's storage, so a reload keeps what was typed. */
const readDraft = (key: string): unknown => {
  if (drafts.has(key)) return drafts.get(key)
  try {
    const raw = localStorage.getItem(draftKey(key))
    if (raw !== null) {
      const value = JSON.parse(raw)
      drafts.set(key, value)
      return value
    }
  } catch { /* unreadable or blocked: start fresh */ }
  return undefined
}
const keepDraft = (key: string, value: unknown) => {
  drafts.set(key, value)
  try { localStorage.setItem(draftKey(key), JSON.stringify(value)) } catch { /* storage full or blocked */ }
}

/** State that survives navigating between pages and reloading the tab. */
export function useDraft<T>(key: string, initial: T) {
  const [value, setValue] = useState<T>(() => {
    const saved = readDraft(key)
    if (saved === undefined) return initial
    // Fields added since the draft was saved take their defaults.
    return (isRecord(initial) && isRecord(saved) ? { ...initial, ...saved } : saved) as T
  })
  useEffect(() => {
    const id = setTimeout(() => keepDraft(key, value), 250)
    return () => { clearTimeout(id); drafts.set(key, value) }
  }, [key, value])
  return [value, setValue] as const
}
export const setDraft = (key: string, value: unknown) => keepDraft(key, value)
export const getDraft = <T,>(key: string) => readDraft(key) as T | undefined
