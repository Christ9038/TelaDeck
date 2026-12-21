# Parameter reference

Generated from TelaDeck's schema for tela 0.5.26. Do not edit by hand: run `UPDATE_SKILLS=1 go test ./skills`.

Every key below is a field of `params` in `POST /api/jobs` with the job `type` of its section. Values are strings (numbers and booleans are accepted and converted); a list field takes a JSON array. `on|off` flags take `"on"` or `"off"`. Unset fields use tela's own default. `file` fields take a path on the server (upload with `POST /api/files` first). Fields marked *advanced* only show up in the Advanced and Expert UI, the API accepts all of them.

## Generate pictures and videos (`type: "render"`)

### Prompt

| key | type | meaning |
|---|---|---|
| `prompt` | text | Prompt. Use <Picture N>, <Video K>, <Audio N> to refer to references. Split window beats with " \|\| ". *(advanced)* |
| `prompt-neg` | text | Negative prompt. Only used when CFG > 1. *(advanced)* |

### Model & precision

| key | type | meaning |
|---|---|---|
| `preset` | one of default \| anyflow2-ref2va \| anyflow2-t2va \| viggle-remake | Preset. Preset name or key=value file path. |
| `models` | path | Models root. Use only this directory (no ComfyUI fallback). |
| `checkpoint` | model in `diffusion_models/` | Checkpoint (DiT). Defaults to the preset's checkpoint. *(advanced)* |
| `text-encoder` | model in `text_encoders/` | Text encoder. Auto-selected when empty. *(advanced)* |
| `plato-key` | file | Plato key. A Plato key projection (.safetensors) for the text encoder; leave empty unless you have one. |
| `lora` | lora (list) | LoRA. file[:strength[:fold\|branch\|ref]]. Add "none" first to clear preset LoRAs. *(advanced)* |
| `dial` | dial (list) | Dial. name\|file[:strength[:hold]]. A training-free steering vector for models that support dials; hold keeps other dials orthogonal to this one. Add "none" first to clear. *(advanced)* |
| `controlnet` | model in `model_patches/` | ControlNet. file[:strength[:start[:end]]] (defaults 1.0:0.0:1.0). Needs a control image or video; H3 video only, not with windows, canvas/mask or FaceFix. *(advanced)* |
| `video-vae` | model in `vae/` | Video VAE. Auto-selected when empty. *(advanced)* |
| `video-vae-decode` | model in `vae/` | Video VAE for decoding *(advanced)* |
| `audio-vae` | model in `vae/` | Audio VAE *(advanced)* |
| `image-vae` | one of auto \| off, default `auto` | Image VAE *(advanced)* |
| `vae` | model in `vae/` | VAE. For model families that name their own VAE, such as the Flux.2 VAE of Ideogram 4.6. Normally found by itself. |
| `quant` | quant (list) | Quantization. dit nvfp4* and attn fp4 need Blackwell (text nvfp4* also runs on Ampere/Ada); w4a4 and vae-video-dec int4 need Ampere/Ada. |
| `device` | int [0..], default `0` | GPU index |

### References & conditioning

| key | type | meaning |
|---|---|---|
| `ref` | ref (list) | References. Image, video or audio. Size: WxH or 0.5mp (video: mp only), or match / max for images. Windows: w0, w0-2, w0,2. Prompt only skips the picture latents. *(advanced)* |
| `refmod` | refmod (list) | RefMods. name[:strength 0..1[:copies 1..10]] *(advanced)* |
| `first-frame` | file | First frame. Opening keyframe. Can be combined with references and pins on other frames. *(advanced)* |
| `last-frame` | file | Last frame. Use the same image as the first frame for a seamless loop. *(advanced)* |
| `extend` | extend (list) | Extend a video. Continue a clip with its video and audio locked at the start. Frames: 5+17k or 39+51k; at: frame offset (negative counts from the end); soft allows any frame count. *(advanced)* |
| `control` | file | Control media. Depth, pose or Canny image or video for --controlnet. It is center-cropped to the render size. *(advanced)* |
| `pins` | string | Pinned frames. Frame index per image reference, e.g. 12,184 or none,0. |
| `keyframe-until` | float [0..1], default `0.0` | Keyframe release sigma |
| `remake` | onoff, default `off` | Viggle Remake. Needs an explicit checkpoint, one guide video and at least one image or RefMod. |
| `ref-tokens` | one of full \| codec \| pcrg, default `full` | Reference token pruning. full, codec[:drop], pcrg[:drop[:sigma]]. codec needs the CodecOPSD :ref LoRA. |
| `ref-mask` | file | Reference keep-mask |
| `ref-vlm-drop` | onoff, default `on` | VLM-side pruning |
| `ref-cache` | one of off \| auto \| dna, default `off` | Reference KV cache. off, auto, dna, dna:0,3 |
| `snapback` | onoff | Keep the background (Ideogram). Ideogram 4.6 edits: on keeps the untouched pixels of the first picture exactly as they are (the default). Turn it off for a new scene or when mixing several pictures. *(advanced)* |

### Size, length & seed

| key | type | meaning |
|---|---|---|
| `size` | one of 1344x768 \| 768x1344 \| 1920x1088 \| 1088x1920 \| 2560x1440 \| 3840x2176 \| 3552x4736 \| 0.38mp \| 0.57mp \| 0.92mp \| 736x1312 \| 1312x736 \| 1280x704 \| 16mp, default `0.92mp` | Size. WxH or megapixels such as 0.92mp. *(advanced)* |
| `width` | int [32..] | Width. Set both width and height; multiples of 32. *(advanced)* |
| `height` | int [32..] | Height *(advanced)* |
| `latent-upscaler` | model in `latent_upscale_models/` | Latent upscaler. name\|file[:S1+S2][:size=WxH][:x<scale>][:split=<sigma>][:denoise=<d>][:steps=<n>]. Two-stage generation: S1 steps at the render size, then a latent lift, then S2 steps at the larger size. S1+S2 must equal the steps. A TaoMate-RefVSR upsampler (e.g. upsampler.safetensors:x2, :steps=1 or 2) is detected by itself; add a canvas video to upscale an existing clip to 2K. |
| `frames` | int [0..] | Frames. 1 for stills; video uses 17k+5 at 24 fps: 124 = 5 s, 362 = 15 s, 1450 = 60 s. No fixed maximum. Empty = auto. *(advanced)* |
| `seed` | int [-1..], default `0` | Seed. -1 picks a random seed. *(advanced)* |

### Sampling

| key | type | meaning |
|---|---|---|
| `sampler` | one of lcm \| euler \| piflow \| euler_ancestral \| res_multistep \| res_2s \| dpmpp_2m \| dpmpp_2m_sde \| er_sde \| dpmpp_3m_sde, default `lcm` | Sampler *(advanced)* |
| `steps` | int [1..] | Steps *(advanced)* |
| `cfg` | float [0..] | CFG scale *(advanced)* |
| `guidance` | string | Guidance. Comma-separated CFG stages: linear, zero-star[:zero-init], apg[:eta[:thresh[:momentum]]], tcfg, norm=<f>[:pre\|:post]. Needs CFG > 1. *(advanced)* |
| `slg` | string | Skip-layer guidance. DiT blocks 0..49, e.g. 7,8,9 or 7..9, then :scale=3.0 :range=0.01..0.15 :rescale=0. off disables. |
| `shift` | string, default `12/3` | Shift (video/audio) |
| `stop-after-step` | int [1..] | Stop after step. H3 video or still, single pass. Saves the half-finished latent and a short preview, so you can look before spending the remaining steps; then continue from the job page. Not with windows, a latent upscaler or spectral tracing. *(advanced)* |
| `resume-step` | int [0..], default `0` | Resume from step. Set by the Continue button: needs the stopped run's latent (.safetensors) as the canvas and the same step number, with all other settings unchanged. *(advanced)* |
| `knots` | string | Sigma knots. Comma-separated ladder ending in 0.0. |
| `spectral` | string | Spectral Tracing. Coarse-to-fine latent sizes for latent sides up to 512: on, on:<delta>:<min_scale> (delta above 0, at most 0.25), or on:30x52@0,46x80@2 / on:0.65@0,1.0@2. speed does the same and also shrinks dense references on the coarse steps. Works with lcm, euler, piflow, res_multistep and dpmpp_2m. off disables. The older fixed:<schedule> is still read. |

### Audio

| key | type | meaning |
|---|---|---|
| `audio` | one of forced \| generate \| none | Audio. forced keeps the single input soundtrack; generate makes new sound and treats audio files in the references as voice references; or pick an audio file as the soundtrack. A window such as 0.4s-2.8s locks only that part of the track and regenerates the rest. *(advanced)* |
| `dub` | file | Dub a video. Generates new sound for this video and puts it back losslessly; the picture is not re-rendered. Set the file type to wav, flac or mp3 to get only the audio. *(advanced)* |

### Inpainting & FaceFix

| key | type | meaning |
|---|---|---|
| `canvas` | file | Canvas. Image or video to edit, or an H3 video latent (.safetensors). *(advanced)* |
| `mask` | mask | Mask. White = edit, black = keep. Suffixes: :invert :grow=8 :feather=12 *(advanced)* |
| `denoise` | float [0..1], default `1.0` | Denoise strength *(advanced)* |
| `diff-diffusion` | one of auto \| on \| off, default `auto` | Differential diffusion |
| `facefix` | onoff, default `off` | FaceFix. Needs canvas and mask; not with Remake, first/last frame or pins. *(advanced)* |

### Long video windows

| key | type | meaning |
|---|---|---|
| `window-frames` | int [0..], default `0` | Window length. 0 = single pass when VRAM allows. |
| `window-overlap` | int [0..], default `0` | Window overlap |
| `window-blend` | one of auto \| average \| pin \| warmup:4:5, default `auto` | Window blend. auto, average, pin[:carry], warmup[:steps[:carry]] |
| `window-rope` | one of local \| global, default `local` | Window RoPE |

### Performance & memory

| key | type | meaning |
|---|---|---|
| `vram-budget` | one of auto \| 3gb \| 4gb \| 6gb \| 8gb \| 12gb \| 16gb \| 24gb, default `auto` | VRAM budget |
| `ram-budget` | one of auto \| 6gb \| 8gb \| 12gb \| 16gb, default `auto` | Host RAM budget. Weights that do not fit are spilled to the spill directory. |
| `spill-dir` | path | Spill directory. On a local NVMe SSD with 20-30 GB free, not a RAM disk. |
| `gpu-limit` | string, default `100` | GPU duty limit. 10..100, off or auto. |
| `spark` | onoff | Spark sparse attention |
| `spark-topk` | float | Spark top-k |
| `spark-warmup` | float | Spark warmup |
| `spark-min-rows` | int, default `12288` | Spark min rows |
| `spark-tau` | float | Spark tau |
| `spark-reblock-reuse` | onoff | Reuse Spark block order. Default on. Turn it off for few-step distilled runs, and with windows on a 4-step schedule. |
| `swiglu-quant` | onoff | Fused SwiGLU quantization. Default on. Off keeps the SwiGLU activation in BF16 for finer skin and grain, at some cost in speed. |
| `step-cache` | one of off \| reuse \| tea \| taylor \| reuse+tea \| reuse+taylor \| liteca, default `off` | Step cache. liteca speeds up deterministic ODE samplers (euler, res_multistep, dpmpp_2m, piflow) with 10 or more steps and needs no other setting. tela turns it off silently for fewer steps or a random sampler. |
| `step-cache-thresh` | float | Step cache threshold |
| `strict-fastpath` | onoff | Strict fast path. Fail instead of quietly falling back when a fast kernel or CUDA graph cannot start. |
| `cuda-graph` | one of off \| on \| auto, default `off` | CUDA graph |
| `qkv-chunk` | string, default `auto` | QKV chunk. auto, off or a multiple of 64. |
| `preload-codecs` | onoff | Preload codecs |
| `residency` | string | Residency |
| `refiner-residency` | one of auto \| host, default `auto` | Refiner residency. H3 only. host keeps the text refiner in about 1.5 GiB of system RAM and frees VRAM. |
| `encode-cache` | string | Encode cache |

### Output

| key | type | meaning |
|---|---|---|
| `format` | one of mp4 \| png \| jpg \| webp \| wav \| flac \| mp3, default `mp4` | File type. Image types render a single frame; wav, flac and mp3 only work with Dub a video. *(advanced)* |
| `name` | string | Filename template. %date:yyyy-MM-dd% %counter% %prompt% %guide% %ref% %seed% %model% %quant% %w% %h% %frames% |
| `metadata` | one of embed \| sidecar \| none, default `embed` | Metadata. embed writes a replayable copy of the settings into the file, sidecar writes a .json beside it, none leaves the file clean. |
| `from` | file | Replay from a result. Re-create a render from a file made by tela (PNG, MP4, latent or the .json sidecar). Anything you set here overrides the saved value. *(advanced)* |
| `preview-scale` | float [0.5..4], default `1` | Live preview scale |
| `crf` | int [0..51], default `16` | CRF quality. 0 is lossless. |
| `pix-fmt` | one of yuv420p \| yuv444p, default `yuv420p` | Pixel format |
| `video-codec` | one of libx264 \| h264_nvenc \| auto, default `libx264` | Video encoder. h264_nvenc encodes on the GPU and is much faster; auto picks it when available. |
| `video-preset` | string | Encoder preset. libx264: ultrafast to placebo. h264_nvenc: p1 (fastest) to p7. Empty keeps tela's default. |

### Advanced

| key | type | meaning |
|---|---|---|
| `dwd-adapter` | model in `loras/` | pi-H3 DWD adapter |
| `act-scales` | file | Activation scales |
| `capture-hessians` | path | Capture Hessians to |
| `offline` | onoff | Offline. Blocks tela's automatic download of models from Hugging Face or Civitai URLs. |
| `tokenizer` | file | Tokenizer |
| `save-request` | onoff | Save the encoded request. Writes request.safetensors beside the result: the prompt and references already encoded. Replay it with the captured request field to skip the text encoder. *(advanced)* |
| `request` | file | Captured DiT request. Writes a latent .safetensors instead of media. |

### Built by the page (set directly through the API)

| key | type | meaning |
|---|---|---|
| `shots` | shots | Storyboard |
| `guides` | guides (list) | Batch guide videos |

## Reference modules (`type: "refmod"`)

### References & conditioning

| key | type | meaning |
|---|---|---|
| `ref` | ref (list) | Sources. At least one image, video or audio file. |
| `mask` | file | Background mask |

### Output

| key | type | meaning |
|---|---|---|
| `output` | outname | Module name. Saved to the refmods folder. |
| `dtype` | one of f32 \| f16 \| bf16, default `f32` | Precision |

### Prompt

| key | type | meaning |
|---|---|---|
| `name` | string | Label |
| `concept` | one of character | Concept type |
| `description` | text | Description |
| `retention` | one of fully_preserved \| partially_preserved \| attribute_transfer \| weak_reference | Retention. A preset or 0..1. |

### Size, length & seed

| key | type | meaning |
|---|---|---|
| `max-seconds` | float [0..], default `30` | Max audio seconds |
| `frames` | int [0..] | Max video frames |
| `size` | string | Bake size. WxH or 1mp |

### Model & precision

| key | type | meaning |
|---|---|---|
| `models` | path | Models root |
| `device` | int [0..], default `0` | GPU index |

## Quantize a model (`type: "quantize"`)

### Model & precision

| key | type | meaning |
|---|---|---|
| `in` | model in `diffusion_models/` | Source checkpoint |
| `format` | one of int4 \| nvfp4 | Target format |
| `lora` | lora (list) | Bake LoRA |
| `models` | path | Models root |
| `device` | int [0..], default `0` | GPU index |

### Output

| key | type | meaning |
|---|---|---|
| `output` | outname | Output name. Saved to diffusion_models. |

### Advanced

| key | type | meaning |
|---|---|---|
| `act-scales` | file | Activation scales |
| `hessians` | path | Hessian directory. Enables full-Hessian GPTQ. |
| `hadamard` | one of none \| 16 | Hadamard |
| `av-lambda` | float [0..] | Audio/video balance. Weights audio against video in the Hessian and SmoothQuant steps so audio does not collapse. Default 0.25 for INT4, 0.35 for NVFP4. |
| `keep-int8-blocks` | string | Keep blocks in INT8. Block numbers or ranges kept in INT8 inside an INT4 or NVFP4 checkpoint, e.g. 0,1,48,49 or 1,31-37. |

## Upscale and interpolate (`type: "enhance"`)

### Prompt

| key | type | meaning |
|---|---|---|
| `input` | file | Source. A video, or an image for upscaling only. |
| `fps` | float [0..240], default `0` | Interpolate to fps. Frames per second; 0 keeps the frame rate. |
| `matte` | onoff, default `off` | Remove the background. Cuts the subject out with BiRefNet, after any upscaling and interpolation. |

### Size, length & seed

| key | type | meaning |
|---|---|---|
| `up-height` | int [0..4096], default `0` | Upscale to height. Pixels high; 0 keeps the size. The width follows the source aspect ratio, so for a portrait video 2160 is the long side: use height = short side x height / width (4K for a 768x1344 portrait is 3780). |

### Model & precision

| key | type | meaning |
|---|---|---|
| `up-model` | one of relayvsr \| 7b \| 7b-sharp \| 3b, default `relayvsr` | Upscaler model. RelayVSR is the fast one. SeedVR2 is slower and adds natural texture: 7B is the most natural, 7B Sharp crisper, 3B lighter. |
| `up-detail` | float [0..1], default `1` | RelayVSR detail. Residual sharpness from 0 to 1; lower is softer. RelayVSR only. |
| `up-color-fix` | one of lab \| wavelet \| adain \| off, default `lab` | SeedVR2 color fix. Keeps the colors of the source. SeedVR2 only. |
| `rife-model` | string, default `rife-v4.26` | RIFE model. A model folder of the RIFE package. |

### Performance & memory

| key | type | meaning |
|---|---|---|
| `up-vram` | one of auto \| 3gb \| 4gb \| 6gb \| 8gb \| 12gb \| 16gb \| 24gb, default `auto` | VRAM budget. Lower budgets fit smaller cards and run slower. |
| `up-batch` | int [0..129], default `0` | SeedVR2 chunk (frames). 0 = automatic; otherwise 4n+1 frames per chunk (5, 9, 13, 17 ...). SeedVR2 only. |
| `up-overlap` | int [0..16], default `0` | SeedVR2 chunk overlap. Overlap between chunks; 0 keeps tela's own. SeedVR2 only. |
| `up-tile` | string, default `auto` | SeedVR2 tile size (px). auto, off, or a size such as 512. Tiling saves memory at 4K. SeedVR2 only. |
| `up-seed` | int [0..], default `42` | Upscaler seed |
| `rife-uhd` | onoff, default `off` | RIFE UHD mode. Better for 4K sources. |
| `rife-tta` | onoff, default `off` | RIFE test-time augmentation. Slightly better, about 2x slower. |
| `gpu` | int [0..], default `0` | GPU index |

### Output

| key | type | meaning |
|---|---|---|
| `matte-bg` | string, default `#00FF00` | Key color. The flat color of the green-screen output, as #RRGGBB. |
| `matte-out` | string, default `green,webm` | Matte outputs. Comma list of green (MP4 over the key color), webm (transparent VP9) and prores (transparent 4444 .mov). A picture gives PNG files. |
| `crf` | int [0..51], default `16` | Quality (CRF). Lower is better and larger. |
| `preset` | one of ultrafast \| superfast \| veryfast \| faster \| fast \| medium \| slow \| slower \| veryslow, default `medium` | Encoder speed |
| `keep-audio` | onoff, default `on` | Keep the original audio |

## Download a recipe (tela pull) (`type: "pull"`)

### Prompt

| key | type | meaning |
|---|---|---|
| `recipe` | string | Recipe. A name from tela pull --list, e.g. ref2va. |
| `gpu` | one of auto \| off, default `auto` | Weights for. auto picks the weight files that suit this GPU; off keeps the recipe's defaults. |
| `quant` | string (list) | Another weight file. component=format, e.g. dit=bf16. Overrides the choice above for that component. |

### Advanced

| key | type | meaning |
|---|---|---|
| `models` | path | Models root |

## `quant` parts

`quant` takes `part=type` entries, for example `dit=int8`.

| part | types |
|---|---|
| `attn` | fp4, fp8, int8 |
| `attn-dense` | f16, fp4, fp8, int8 |
| `attn-sparse` | fp4, fp8, int8 |
| `dit` | bf16, int8, w4a4, w4a8, nvfp4, nvfp4a8 |
| `text` | auto, int8, int4, w4a8, w4a16, nvfp4, nvfp4a8, bf16 |
| `vae-video-dec` | int8, int8:bf16, int4, fp16 |
| `vae-video-enc` | int8, fp16 |

## Server environment (Settings page, `PUT /api/settings`)

| variable | meaning |
|---|---|
| `TELA_MODELS` | Primary model root |
| `COMFYUI_MODELS` | ComfyUI fallback root (off to disable) |
| `HF_HUB_CACHE` | Hugging Face cache (read-only fallback, off to disable) |
| `HF_HOME` | Hugging Face home (hub/ is a read-only fallback, off to disable) |
| `TELA_VIDEO_CODEC` | Default video encoder |
| `TELA_VIDEO_PRESET` | Default encoder preset |
| `TELA_CACHE` | Calibration cache |
| `TELA_OUTPUT_DIR` | CLI output folder |
| `TELA_OUTPUT_NAME` | Default filename template |
| `TELA_OVERWRITE` | Overwrite existing files (1) |
| `TELA_CRF` | Default CRF |
| `TELA_VRAM_BUDGET` | VRAM ceiling |
| `TELA_RAM_BUDGET` | Host RAM budget |
| `TELA_SPILL_DIR` | Weight spill directory |
| `TELA_GPU_LIMIT` | GPU duty limit |
| `TELA_PRELOAD_CODECS` | Preload codecs (on) |
| `H3_HOST_RAM_MB` | Override host RAM (MiB) |
| `H3_HOST_PIN_LIMIT_MB` | Pinned memory ceiling (MiB) |
| `H3_CODEC_FFMPEG` | FFmpeg for CodecOPSD |
| `TELADECK_RIFE` | rife-ncnn-vulkan program (interpolation) |
| `TELADECK_ORT` | libonnxruntime.so (background removal) |
| `TELADECK_UPSCALERS` | Upscaler weights folder |
| `H3_DATA` | Auxiliary tools root |
| `TMPDIR` | Temp directory |
| `H3_SKILL_ENDPOINT` | H3 prompt skill download URL |
| `HF_ENDPOINT` | Hugging Face endpoint (mirror) |
| `MODELSCOPE_ENDPOINT` | ModelScope endpoint |
| `HF_TOKEN` | Hugging Face token |
