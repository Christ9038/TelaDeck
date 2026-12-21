---
name: teladeck-edit
description: Change part of an existing picture or video on the TelaDeck server. Mask inpainting with a black and white mask (image or video canvas, denoise strength, differential diffusion), FaceFix, structure control with ControlNet, finer sampling control (guidance stages, skip-layer guidance, dials, spectral tracing, two-stage latent upscaling), and replaying a finished result with changes.
---

# Editing and advanced control

Hub rules and the helper are in the `teladeck` skill. Recipes are `params` of a `render` job. Placeholder paths such as `/server/uploads/scene.mp4` stand for uploaded files (`teladeck.py upload`).

## Inpaint (`page:inpaint`)

`canvas` is the picture or video to edit, `mask` says where. **White regenerates, black keeps, gray blends softly** (differential diffusion turns on by itself). Mask modifiers: `:invert`, `:grow=<px>` (widen), `:feather=<px>` (blur the edge), for example `/server/uploads/mask.png:grow=8:feather=12`. A video canvas takes a single picture mask (applied to every frame) or a mask video. The result length rounds to `17k+5` frames (a 77 frame clip came back as 73). `denoise` below 1 keeps more of the canvas (0.55 to 0.75 for gentle changes, 0.85 for a new object). Keep the canvas's own sound with `audio` set to the canvas file. `format` is `mp4` for video and `png` for a picture. Inpainting needs an INT8 or BF16 H3 video checkpoint and is not combined with windows, ControlNet, `step-cache`, `ref-cache` or the image-only checkpoint.

Make a mask without a browser: a rectangle with ffmpeg (size of the canvas, here 1024x1024):

```bash
ffmpeg -f lavfi -i color=black:s=1024x1024 -vf "drawbox=x=300:y=200:w=400:h=300:color=white:t=fill" -frames:v 1 mask.png
```

For shapes, draw it any way you like (PIL, OpenCV) as a grayscale PNG the same size as the canvas, then upload it.

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","text=int8","vae-video-dec=int8"],"spark":"on","lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"canvas":"/server/uploads/scene.mp4","mask":"/server/uploads/jacket_mask.png:grow=8:feather=12","denoise":"0.85","diff-diffusion":"auto","audio":"/server/uploads/scene.mp4","seed":"42","prompt":"Replace the jacket with a tailored dark crimson velvet coat matching the scene lighting."}
```

A still picture works the same with a PNG canvas, `"frames":"1"`, `"format":"png"` and `"image-vae":"auto"`.

## FaceFix

Re-renders only a crop around the mask at high detail, then feathers it back. Needs `canvas` and `mask`, a `refmod` or reference sheet helps keep the likeness, a `denoise` around 0.65. Not with Remake, first/last frame or pins. The crop is rendered at `size` or at least 0.26 MP, which makes it 3 to 7 times faster than a full-frame edit.

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","text=int8","vae-video-dec=int8"],"spark":"on","lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"canvas":"/server/uploads/base_swap.mp4","mask":"/server/uploads/face_mask.mp4:feather=12","facefix":"on","denoise":"0.65","refmod":["la_dama_1mp"],"audio":"/server/uploads/base_swap.mp4","seed":"42","prompt":"Sharp natural eyes, lips and skin texture matching her exact likeness."}
```

For a still, use `canvas` and `mask` as pictures with `"ref":["/server/uploads/face_sheet.png:0.92mp"]`, `"frames":"1"` and `"format":"png"`.

## ControlNet (structure control)

Makes an H3 video follow the structure of a depth, pose or Canny video or picture. `controlnet` is `file[:strength[:start[:end]]]` (defaults `1.0:0.0:1.0`; the file lives in `model_patches/`), `control` is the media, center-cropped to the render size. Only MiniMax H3 video with an INT8 or BF16 DiT, not with windows, canvas/mask, FaceFix, `step-cache`, `ref-cache` or the image-only checkpoint. `end` 0.75 on 20 steps runs the control for the first 16. It needs about 4.3 GB more VRAM. The ControlNet file is not in TelaDeck's download list: it has to be in `model_patches/` on the server already (check `GET /api/models`, `installed`), and the same goes for `dials/` and `latent_upscale_models/` files.

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"spark":"on","sampler":"euler","steps":"20","size":"640x1120","frames":"124","ref":["/server/uploads/dancer.png:640x1120","/server/uploads/stage.png:640x1120"],"controlnet":"minimax_h3_fun_controlnet_union_2.0_pruned_int8_convrot.safetensors:1.5:0:0.75","control":"/server/uploads/depth.mp4","seed":"-1","prompt":"The dancer from <Picture 1> performs on the stage from <Picture 2>."}
```

## Sampling control

| Want | Parameter |
|---|---|
| Stronger prompt following (needs `cfg` above 1; the turbo recipes keep it 1) | `cfg`, `guidance` (comma separated stages: `linear`, `zero-star[:zero-init]`, `apg[:eta[:thresh[:momentum]]]`, `tcfg`, `norm=<f>[:pre\|:post]`), `prompt-neg` |
| Skip-layer guidance on chosen DiT blocks | `slg`: blocks `0..49` such as `7,8,9` or `7..9`, then `:scale=3.0:range=0.01..0.15:rescale=0`; `off` disables |
| Steering vectors | `dial`: `name\|file[:strength[:hold]]` (files in `dials/`), `hold` keeps other dials orthogonal; `"none"` first clears |
| Fewer steps at coarse resolution first | `spectral`: `on`, `speed` (also shrinks dense references), `on:<delta>:<min_scale>`, or `on:30x52@0,46x80@2` (older `fixed:` is still read); latent sides up to 512; samplers lcm, euler, piflow, res_multistep, dpmpp_2m; not with windows, remake, dub, extend, guidance stages, slg, differential diffusion, canvas, mask, FaceFix, ControlNet, latent upscaler, `keyframe-until` above 0, `denoise` below 1 |
| Two-stage generation (render small, lift the latent, finish bigger) | `latent-upscaler`: `name\|file[:S1+S2][:size=WxH][:x<scale>][:split=<sigma>][:denoise=<d>][:steps=<n>]`, where S1+S2 equals `steps` (files in `latent_upscale_models/`). With the TaoMate-RefVSR upsampler (`upsampler.safetensors:x2`, `:steps=1` or `2`, catalog set `refvsr`, with its LoRA `adapter.safetensors`) and a `canvas` video, this upscales an existing clip to 2K; tela detects the checkpoint itself |
| Sampler and schedule | `sampler` (lcm, euler, piflow, euler_ancestral, res_multistep, res_2s, dpmpp_2m, dpmpp_2m_sde, er_sde, dpmpp_3m_sde), `steps`, `shift`, `knots`, `schedule` |
| Different quality or speed trade-offs, memory | `vram-budget`, `ram-budget`, `spill-dir`, `gpu-limit`, `spark*`, `step-cache*` (`liteca`: about 1.7x faster, needs 10+ steps and a deterministic sampler such as `euler`; otherwise tela switches it off silently, so TelaDeck refuses it), `strict-fastpath` (fail instead of quietly slowing down), `cuda-graph`, `qkv-chunk`, `residency`, `encode-cache`, `preload-codecs`, `swiglu-quant`, `refiner-residency`, `device` |

Every one of these is in `reference/flags.md` with its range and default. If a parameter exists in tela but not in the schema, `extra: ["--key=value"]` next to `params` passes it through.

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","spark":"on","spectral":"on","size":"1024x1024","format":"png","seed":"-1","prompt":"A cabin in a snowy forest at night, warm light in the windows."}
```

## Replay a result with changes

`from` re-creates a render from a file tela made (a PNG, JPG, WebP or MP4 result, a `.json` sidecar, or a latent). Results made with the default `metadata: embed` carry their settings inside the file. Whatever you set next to it overrides the saved value, and the prompt becomes optional. This is the way to "do that again with another seed or size". `format` is not restored from the file: replaying a picture needs `"format":"png"` (or jpg, webp), otherwise you get a one-frame mp4.

```json render
{"from":"/server/jobs/<job id>/out/result.png","seed":"-1","format":"png"}
```

`metadata` controls what a result stores about itself: `embed` (default: PNG text chunk or MP4 comment), `sidecar` (a `.json` file beside it) or `none`. `request` (with a path) writes the DiT request as a latent `.safetensors` instead of media; a latent can later be a `canvas`.

Covers (checked by tests): `page:inpaint`
