// Quick-start recipes, shared by the beginner page and the full form.
import type { Key } from './i18n'
import type { Values } from './lib'

const common = { 'quant': ['dit=w4a8', 'vae-video-dec=int8'] }
const pika = ['pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:branch']
const lightx = {
  checkpoint: 'minimax_h3_fl2va_pruned_int8_convrot.safetensors', quant: ['dit=int8', 'vae-video-dec=int8'],
  lora: ['minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0'], sampler: 'euler', cfg: '1.0', shift: '6/3',
  knots: '1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0', audio: 'generate',
}
const reference = { ...common, checkpoint: 'minimax-h3-ref2va-int4.safetensors', lora: pika, spark: 'on' }
const stillImage = { checkpoint: 'minimax-h3-ref2va-int4.safetensors', quant: ['dit=w4a8'], lora: pika, format: 'png' }
const swap = { preset: 'viggle-remake', checkpoint: 'viggle-remake-swap-int4.safetensors', quant: ['dit=w4a8'] }

const int8For: Record<string, string> = {
  'minimax-h3-ref2va-int4.safetensors': 'minimax_h3_ref2va_pruned_int8_convrot.safetensors',
  'minimax-h3-image-int4.safetensors': 'minimax_h3_image_pruned_int8_convrot.safetensors',
  'viggle-remake-swap-int4.safetensors': 'viggle_remake_swap_pruned_int8_convrot.safetensors',
}

// Taken from the CLI recipes in tela's docs/cli.md.
export const recipes: [Key, Values][] = [
  ['ref2va', { ...reference, ref: [''] }],
  ['t2v', { ...lightx, size: '1280x704', frames: '73' }],
  ['fl2va', { ...lightx, frames: '124', 'first-frame': '', 'last-frame': '' }],
  ['t2i', { ...stillImage, size: '1216x1664', seed: '-1' }],
  ['hiRes', { checkpoint: 'minimax-h3-image-int4.safetensors', quant: ['dit=w4a8'], lora: ['none'], 'image-vae': 'auto', format: 'png', size: '3552x4736', seed: '-1' }],
  ['remake', { ...swap, size: '0.57mp', ref: ['', ''] }],
  // FastH3 Omni sets euler and cfg 1.0 itself; the audio comes from the model's own head.
  ['omni', { checkpoint: 'fasth3_omniref_8step_pruned_int8_convrot.safetensors', quant: ['dit=int8', 'vae-video-dec=int8'], spark: 'on', ref: [''], size: '736x1312', frames: '73', steps: '8', shift: '6/3', audio: 'generate' }],
]

// Ideogram 4.6 dev names its own checkpoint, text encoder and VAE; it ships INT8 and tela finds the other two itself.
const ideogramFiles = ['ideogram_4.6_int8_convrot.safetensors', 'qwen3vl_8b_int8_convrot.safetensors', 'flux2-vae.safetensors']
const ideogram = { checkpoint: ideogramFiles[0], steps: '12', format: 'png' }

const toInt8 = (values: Values): Values => {
  const alt = int8For[values.checkpoint as string]
  if (!alt) return values
  const lora = (values.lora as string[] | undefined)?.map((l) => l.replace(/:branch$/, ''))
  const quant = (values.quant as string[]).map((q) => (q.startsWith('dit=') ? 'dit=int8' : q))
  return { ...values, checkpoint: alt, quant, ...(lora && { lora }) }
}

/** Swaps a recipe's INT4 checkpoint for the INT8 one when only that is installed. */
export function fit(values: Values, installed: string[]): Values {
  const want = values.checkpoint as string
  return !installed.includes(want) && installed.includes(int8For[want]) ? toInt8(values) : values
}

export type Feature = 't2v' | 'i2v' | 'fl2va' | 'ref2va' | 't2i' | 'remake' | 'avatar' | 'extend' | 'dub' | 'ideogram'
export const features: { id: Feature; icon: string; values: Values }[] = [
  { id: 't2v', icon: '🎬', values: lightx },
  { id: 'i2v', icon: '🖼️', values: lightx },
  { id: 'fl2va', icon: '↔️', values: lightx },
  { id: 'ref2va', icon: '🧩', values: reference },
  { id: 't2i', icon: '📷', values: stillImage },
  { id: 'remake', icon: '🎭', values: swap },
  { id: 'avatar', icon: '🗣️', values: lightx },
  // Both take a clip: the size and length come from it, so neither sets them.
  { id: 'extend', icon: '⏩', values: lightx },
  { id: 'dub', icon: '🔊', values: reference },
  { id: 'ideogram', icon: '🖌️', values: ideogram },
]

/** The step count each feature's distilled model or LoRA is made for; 25 for the base model without one. */
export const defaultSteps = (feature: Feature, noTurbo = false) => (feature === 'ideogram' ? 12 : noTurbo ? 25 : ['ref2va', 't2i', 'remake', 'dub'].includes(feature) ? 6 : 8)
export const stepChoices = [4, 6, 8, 10, 12, 16, 25, 32]

/**
 * Turns a feature's values into a run of the base model without its speed-up
 * LoRA: euler with ComfyUI's beta schedule, the way LoRAs trained on plain
 * Ref2VA are meant to run. Only the LoRAs given are kept.
 */
export function withoutTurbo(values: Values, steps: string, loras: string[]): Values {
  const { knots: _, spark: __, lora: ___, ...rest } = values
  return { ...rest, lora: ['none', ...loras], sampler: 'euler', cfg: '1.0', shift: '12/3', steps, schedule: 'beta' }
}

const textEncoder = /^qwen3vl_32b_minimax_h3_.*\.safetensors$/

/**
 * The values and model files one feature needs. An installed checkpoint wins;
 * otherwise ModelScope gets INT8, which is the set it has complete.
 */
export function resolve(feature: Feature, installed: string[], source: string, large = false, noTurbo = false) {
  if (feature === 'ideogram') return { values: ideogram as Values, missing: ideogramFiles.filter((f) => !installed.includes(f)) }
  const preset = large ? recipes.find(([key]) => key === 'hiRes')![1] : features.find((f) => f.id === feature)!.values
  const want = preset.checkpoint as string
  const alt = int8For[want]
  const int8 = !!alt && !installed.includes(want) && (installed.includes(alt) || source === 'modelscope')
  const { size: _, seed: __, ...base } = preset
  const values = int8 ? toInt8(base) : base
  const files = [
    values.checkpoint as string,
    ...(noTurbo ? [] : ((values.lora as string[] | undefined) ?? []).map((l) => l.split(':')[0]).filter((l) => l !== 'none')),
    ...(large ? ['ostris_h3_image_vae_fp16.safetensors'] : []),
    'minimax_h3_video_vae_int8_convrot.safetensors', 'minimax_h3_audio_vae_fp32.safetensors',
  ]
  if (!installed.some((n) => textEncoder.test(n))) {
    files.push(source === 'modelscope' || int8 ? 'qwen3vl_32b_minimax_h3_int8_convrot.safetensors' : 'qwen3vl_32b_minimax_h3_int4.safetensors')
  }
  return { values, missing: files.filter((f) => !installed.includes(f)) }
}

export const ratios = ['16:9', '9:16', '1:1', '4:3', '3:4', '21:9']

// H3-Base is trained at 768p (1344x768 at 16:9). tela itself only asks for
// multiples of 32, so larger sizes work as far as memory and time allow. Each
// tier is [short side, long side at 16:9].
const tiers = {
  '480p': [480, 832], '576p': [576, 1024], '720p': [704, 1280], '768p': [768, 1344],
  '1080p': [1088, 1920], '1440p': [1440, 2560], '2160p': [2176, 3840],
} as const
export type Quality = keyof typeof tiers
export const qualities = Object.keys(tiers) as Quality[]
const imageArea = { '1MP': 1e6, '2MP': 2e6, '4MP': 4e6, '8MP': 8e6, '16MP': 16.82e6 }
export type ImageSize = keyof typeof imageArea
export const imageSizes = Object.keys(imageArea) as ImageSize[]
/** Above 4 MP stills use the MiniMax-H3-Image checkpoint. */
export const isLargeImage = (width: number, height: number) => width * height > 4.5e6

const snap = (v: number) => Math.round(v / 32) * 32
const shape = (ratio: string) => { const [a, b] = ratio.split(':').map(Number); return a / b }

/** WxH in multiples of 32, with the tier's short side unless that exceeds its pixel budget. */
export function videoSize(ratio: string, quality: Quality) {
  const [short, long] = tiers[quality]
  if (ratio === '16:9') return `${long}x${short}`
  if (ratio === '9:16') return `${short}x${long}`
  const r = shape(ratio)
  let w = r >= 1 ? short * r : short
  let h = r >= 1 ? short : short / r
  const scale = Math.min(1, Math.sqrt((short * long) / (w * h)))
  w *= scale
  h *= scale
  return `${snap(w)}x${snap(h)}`
}
export function imageSize(ratio: string, size: ImageSize) {
  const r = shape(ratio)
  return `${snap(Math.sqrt(imageArea[size] * r))}x${snap(Math.sqrt(imageArea[size] / r))}`
}
// A swap keeps the source's shape, so tela takes megapixels.
export const remakeSize = (quality: Quality) => `${((tiers[quality][0] * tiers[quality][1]) / 1048576).toFixed(2)}mp`

export const nearestRatio = (width: number, height: number) =>
  ratios.reduce((best, r) => {
    const off = (x: string) => { const [a, b] = x.split(':').map(Number); return Math.abs(Math.log(width / height / (a / b))) }
    return off(r) < off(best) ? r : best
  })
export const lengths = [3, 4, 5, 8, 10, 15, 20, 30, 45, 60]
/** tela's video lengths are 17k+5 frames at 24 fps; rounds up like tela does. */
export const framesFor = (seconds: number) => {
  const n = Math.max(5, Math.round(seconds * 24))
  return n + ((((5 - n) % 17) + 17) % 17)
}
