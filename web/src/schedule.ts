// ComfyUI's "beta" scheduler, which tela lacks, expressed as tela --knots.
import type { Values } from './lib'

function lgamma(x: number): number {
  // Lanczos approximation, g = 7.
  const c = [0.99999999999980993, 676.5203681218851, -1259.1392167224028, 771.32342877765313, -176.61502916214059,
    12.507343278686905, -0.13857109526572012, 9.9843695780195716e-6, 1.5056327351493116e-7]
  if (x < 0.5) return Math.log(Math.PI / Math.abs(Math.sin(Math.PI * x))) - lgamma(1 - x)
  x -= 1
  let a = c[0]
  const t = x + 7.5
  for (let i = 1; i < 9; i++) a += c[i] / (x + i)
  return 0.5 * Math.log(2 * Math.PI) + (x + 0.5) * Math.log(t) - t + Math.log(a)
}

/** Continued fraction for the incomplete beta function (Numerical Recipes betacf). */
function betacf(x: number, a: number, b: number): number {
  const tiny = 1e-300
  let c = 1
  let d = 1 - ((a + b) * x) / (a + 1)
  if (Math.abs(d) < tiny) d = tiny
  d = 1 / d
  let h = d
  for (let m = 1; m <= 300; m++) {
    const m2 = 2 * m
    let aa = (m * (b - m) * x) / ((a + m2 - 1) * (a + m2))
    d = 1 + aa * d; if (Math.abs(d) < tiny) d = tiny
    c = 1 + aa / c; if (Math.abs(c) < tiny) c = tiny
    d = 1 / d
    h *= d * c
    aa = (-(a + m) * (a + b + m) * x) / ((a + m2) * (a + m2 + 1))
    d = 1 + aa * d; if (Math.abs(d) < tiny) d = tiny
    c = 1 + aa / c; if (Math.abs(c) < tiny) c = tiny
    d = 1 / d
    const del = d * c
    h *= del
    if (Math.abs(del - 1) < 1e-15) break
  }
  return h
}

/** The regularized incomplete beta function I_x(a, b): the beta distribution's CDF. */
function betaCDF(x: number, a: number, b: number): number {
  if (x <= 0) return 0
  if (x >= 1) return 1
  const front = Math.exp(lgamma(a + b) - lgamma(a) - lgamma(b) + a * Math.log(x) + b * Math.log(1 - x))
  return x < (a + 1) / (a + b + 2) ? (front * betacf(x, a, b)) / a : 1 - (front * betacf(1 - x, b, a)) / b
}

/** The beta distribution's quantile function, by bisection. */
function betaPPF(p: number, a: number, b: number): number {
  if (p <= 0) return 0
  if (p >= 1) return 1
  let lo = 0
  let hi = 1
  for (let i = 0; i < 200 && hi - lo > 1e-15; i++) {
    const mid = (lo + hi) / 2
    if (betaCDF(mid, a, b) < p) lo = mid
    else hi = mid
  }
  return (lo + hi) / 2
}

/** numpy.rint: round half to even, after settling floating-point noise. */
function rint(v: number): number {
  const x = Math.round(v * 1e6) / 1e6
  const r = Math.round(x)
  return Math.abs(x % 1) === 0.5 ? 2 * Math.round(x / 2) : r
}

/**
 * The sigma ladder of ComfyUI's beta scheduler (alpha = beta = 0.6) on a flow
 * model with 1000 timesteps and the given video shift. Repeated timesteps are
 * dropped, as ComfyUI does, so very long schedules may come out shorter.
 */
export function betaKnots(steps: number, shift: number, alpha = 0.6, beta = 0.6): number[] {
  const sigma = (i: number) => { const t = (i + 1) / 1000; return (shift * t) / (1 + (shift - 1) * t) }
  const out: number[] = []
  let last = -1
  for (let i = 0; i < steps; i++) {
    const t = rint(betaPPF(1 - i / steps, alpha, beta) * 999)
    if (t !== last) out.push(sigma(t))
    last = t
  }
  return [...out, 0]
}

/** The video part of a "video/audio" shift value. */
export const videoShift = (shift: string | undefined, fallback = 12) => {
  const v = Number((shift ?? '').split('/')[0])
  return v > 0 ? v : fallback
}

export const formatKnots = (knots: number[]) => knots.map((k) => k.toFixed(6)).join(',')

/** Default step count of the beta schedule when none is given. */
export const betaDefaultSteps = 25

/**
 * "schedule" is TelaDeck's own setting: tela has no beta scheduler, so it is
 * sent as the equivalent --knots. tela lets --steps and --knots override each
 * other by position, hence steps go into the ladder and are not sent.
 */
export function applySchedule(values: Values): Values {
  const { schedule, ...rest } = values
  if (schedule !== 'beta') return rest
  const steps = Number(rest.steps) > 0 ? Number(rest.steps) : betaDefaultSteps
  const { steps: _, ...out } = rest
  return { ...out, knots: formatKnots(betaKnots(steps, videoShift(rest.shift as string | undefined))) }
}
