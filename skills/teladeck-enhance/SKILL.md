---
name: teladeck-enhance
description: Upscale, interpolate and remove backgrounds on the TelaDeck server. Raise the resolution of a video or picture (RelayVSR fast, SeedVR2 7B, 7B Sharp, 3B) up to 4x, and add frames with RIFE (24 to 48, 60 or 120 fps), alone or together. Cut a subject out to a green screen or a transparent video (matting, keying, alpha) with BiRefNet. Use after generating, or on any clip the user already has.
---

# Upscale, interpolate and remove the background

Hub rules and the helper are in the `teladeck` skill. These are `enhance` jobs: `python3 teladeck.py job --type enhance '<json>'`. A video goes in (upload it first), a video comes out. Audio is kept (`keep-audio`). Check what the server can do with `GET /api/enhance/status` (ffmpeg, RIFE and the model weights present) and a source's size and frame rate with `GET /api/enhance/probe?path=<path>`.

## Upscale (`page:upscale`)

`up-height` is the target **pixel height** (up to 4096; the target may be at most 4x the source height, done as one or two native 2x runs followed by an exact resize). The width follows the source's aspect ratio, and no side may pass 4096. A picture can be upscaled too.

**Portrait videos:** the common names 1080p, 1440p and 4K (2160) refer to the short side, so for a portrait source give `up-height` = target short side x source height / source width. 4K for a 768x1344 video is `3780` (result 2160x3780, two 2x runs); `2160` would only make 1234x2160. The web UI does this conversion for you; the API does not. Use `GET /api/enhance/probe` for the source size.

| Choice | `up-model` | When |
|---|---|---|
| Fast, the usual choice | `relayvsr` | 1080p to 1440p, about 10 to 20 s for a 3 s clip. `up-detail` 0..1 (default 1) sets sharpness. |
| Natural texture | `7b` | Slower, adds natural detail. |
| Crisper | `7b-sharp` | Slower, more texture. |
| Lighter | `3b` | Less memory than 7B. |

SeedVR2 models (`7b`, `7b-sharp`, `3b`) also take `up-color-fix` (`lab`, `wavelet`, `adain`, `off`), `up-batch` (chunk of 4n+1 frames), `up-overlap`, `up-tile` (`auto`, `off`, or e.g. `512`; saves memory at 4K) and `up-seed`. `up-vram` (`auto`, `3gb` to `24gb`) trades speed for memory on smaller cards. The target height must exceed the source height.

```json enhance
{"input":"/server/uploads/clip.mp4","up-height":"1080","up-model":"relayvsr"}
```

```json enhance
{"input":"/server/uploads/clip.mp4","up-height":"1440","up-model":"7b-sharp","up-color-fix":"lab"}
```

The UI's presets, for reference: Fast 1080p and Balanced 1440p (RelayVSR), Ultra 4K (RelayVSR, two 2x runs: `"up-height":"2160"`), Crisp 1440p (SeedVR2 7B Sharp).

## Interpolate (`page:interpolate`)

`fps` is the target frame rate and must exceed the source's. The model is RIFE (`rife-model`, default `rife-v4.26`; the server lists the others in `rifeModels`). Measured on a 3 s 1280x704 clip: 24 to 48 fps in about 10 s, 24 to 60 in 11 s, so interpolation is cheap. 48 fps (exactly twice the frames) is the safe choice, 60 fps for screens, 120 only for 120 Hz displays. `rife-uhd` helps 4K sources, `rife-tta` is slightly better and about twice as slow. Fast, large motion (waving hands, whip pans) can ghost, as with any interpolation.

```json enhance
{"input":"/server/uploads/clip.mp4","fps":"48","rife-model":"rife-v4.26"}
```

## Both at once

Give `up-height` and `fps` in one job: it upscales first and interpolates afterwards, which is cheaper than the other order.

```json enhance
{"input":"/server/uploads/clip.mp4","up-height":"1080","up-model":"relayvsr","fps":"48"}
```

Output quality: `crf` (0..51, default 16, lower is bigger and better) and `preset` (encoder speed, `ultrafast` to `veryslow`, default `medium`). `gpu` picks the card. (They also apply to the green-screen MP4.)

## Remove the background (`matte`)

Cuts the subject out with BiRefNet. Use it when the user wants a green screen, a transparent video, or a different background: a generated backdrop cannot be relied on to stay flat, so generate first and cut out afterwards. Any backdrop can be removed.

```bash
python3 teladeck.py upload clip.mp4        # prints the server path; skip for a file already on the server
python3 teladeck.py job --type enhance '{"input":"<server path>","matte":"on"}'
```

Without Python: `bash teladeck.sh upload clip.mp4`, then `bash teladeck.sh job '{"input":"<server path>","matte":"on"}' enhance` (see the `teladeck` skill).

```json enhance
{"input":"/server/uploads/clip.mp4","matte":"on"}
```

That writes a green-screen MP4 and a transparent WebM. Choose other outputs with `matte-out`, a comma list:

| `matte-out` | File | Use |
|---|---|---|
| `green` | `result_green.mp4` | Flat background in `matte-bg` (default `#00FF00`), plays anywhere. |
| `webm` | `result_transparent.webm` | Transparent VP9, small, for web pages. |
| `prores` | `result_transparent.mov` | Transparent ProRes 4444 for editing software. Large: about 1 MB per 768x1344 frame. |

A picture as `input` gives `result_green.png` and `result_transparent.png`. Audio is kept.

It runs after upscaling and interpolation, so one job can do all of them:

```json enhance
{"input":"/server/uploads/clip.mp4","up-height":"1920","matte":"on","matte-out":"prores"}
```

Time: about 0.2 s per 768x1344 frame on a 4080 SUPER (a 6 s clip takes about 35 s).

**If the job says something is missing:** `GET /api/enhance/status` shows `matte: {runtime, model}`. Both are downloads of set `matte` (see `teladeck-admin`; ask the user first). The server also needs Linux, an NVIDIA GPU, CUDA 13 and cuDNN 9 for CUDA 13, which TelaDeck cannot install.

**Check the result:** edges can keep a thin tint of the old background, and masks are made frame by frame, so fine hair may flicker. The `/v1` routes do not do matting.

Covers (checked by tests): `page:upscale` `page:interpolate`
