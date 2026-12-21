---
name: teladeck-video
description: Make videos with MiniMax H3 on the TelaDeck server. Text to video, image to video, first and last frame, reference pictures/videos/voices (Ref2VA, Omni), character swap (Remake), talking avatar from a picture and a speech file, continue a clip, dub a silent clip, long videos in windows, multi-shot storyboards, batches over many guide clips, and how to write the H3 prompt. Use for any request whose result is an MP4 or a soundtrack.
---

# Video

Hub rules and the helper are in the `teladeck` skill. Recipes are `params` of a `render` job: `python3 teladeck.py job '<json>'`. Every recipe below is checked against the schema by the repository's tests. Paths such as `/server/uploads/clip.mp4` stand for files you uploaded (`teladeck.py upload`), use the paths it printed.

Video runs at 24 fps, frames `17k+5` (73 = 3 s, 124 = 5 s, 209, 362 = 15 s). Native size is 1344x768 or 768x1344, up to about 1920x1088 works; above 768p is much slower and may run out of memory. A 3 second 1280x704 clip takes about 20 s once it starts, longer clips and larger sizes scale roughly with frames times pixels. A model download or an `enhance` job follows the same queue.

Two building blocks:

```text
LIGHTX  (text, image, first/last frame, talking head, continue)
  checkpoint minimax_h3_fl2va_pruned_int8_convrot.safetensors, quant dit=int8 + vae-video-dec=int8,
  lora minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0, sampler euler, cfg 1.0, shift 6/3,
  the 8-step knots, audio generate

REF     (references, character swap, dub)
  checkpoint minimax_h3_ref2va_pruned_int8_convrot.safetensors, quant dit=int8 + vae-video-dec=int8,
  lora pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold, spark on, 6 steps (the default)
```

## Writing the prompt

H3 prompts have a fixed shape. The server has an LLM assistant that knows it:

```bash
python3 teladeck.py prompt "a paper boat drifts down a rainy street at dusk" --seconds 3
python3 teladeck.py prompt "the woman waves" --mode i2va --first still.png --seconds 4
python3 teladeck.py prompt "she wears the coat" --mode ref2va --ref woman.png --ref coat.png --seconds 5
```

It prints the finished prompt (an `integrated_multimodal_description`, an `overall_soundscape` and a `non_diegetic_music` section) to paste into `prompt`. It needs an LLM profile on the server (`GET /api/llm`, see `teladeck-admin`); without one, write the prompt yourself in the same three-part shape. Modes: `t2va` text only, `i2va` first frame, `fl2va` first and last frame, `l2va` last frame only, `ref2va` references. It does not cover extend and dub.

Rules of thumb: describe shots in order (`[Shot 1]`), say what the camera does and how fast, describe sound separately from picture, put spoken lines in `<d>[English] ...</d>` tags, refer to inputs as `<Picture 1>`, `<Video 1>`, `<Audio 1>` consistently in every section, and for keyframes say how the first or last frame connects to the timeline.

## Text to video (`feature:t2v`, `recipe:t2v`)

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","audio":"generate","spark":"on","size":"1280x704","frames":"73","seed":"-1","prompt":"A paper boat drifts down a rainy street at dusk, soft rain on pavement."}
```

`audio` is `generate` (new sound), `none` (silent) or a file (below). Add `"spark":"on"` for the faster sparse attention shown here.

## Image to video (`feature:i2v`)

`first-frame` is the opening picture, center-cropped to the `size` aspect, so pick a `size` with the picture's shape.

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","audio":"generate","spark":"on","size":"1280x704","frames":"73","seed":"-1","first-frame":"/server/uploads/still.png","prompt":"The woman turns to the window and smiles, the curtain moves in the breeze."}
```

## First and last frame (`feature:fl2va`, `recipe:fl2va`)

Both pictures are pinned; the model invents the path between them. The same picture for both gives a seamless loop.

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","audio":"generate","spark":"on","size":"1280x704","frames":"124","seed":"-1","first-frame":"/server/uploads/start.png","last-frame":"/server/uploads/end.png","prompt":"The camera pulls back as the door opens and the street fills with morning light."}
```

tela allows reference pictures or videos with the first and last frame (`ref`), `pins` to pin each reference picture at a frame (`"12,184"`, `none` leaves one a plain sheet) and `keyframe-until` (a sigma, `0..1`, after which the keyframes are released). Not with FaceFix. tela documents this combination; it was not run on this server, so check the result.

## Reference to video, Ref2VA (`feature:ref2va`, `recipe:ref2va`)

Pictures define who and what, videos give motion or scene, audio files give voices. Name them in the prompt as `<Picture 1>`, `<Video 1>`, `<Audio 1>` in the order of the `ref` list of each kind. Size suffix on a reference: `:0.92mp`, `:512x512`, pictures also `:match` and `:max`, `:prompt` for "use only through the prompt".

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"spark":"on","audio":"generate","size":"736x1024","frames":"73","seed":"-1","ref":["/server/uploads/woman.png:0.92mp","/server/uploads/sunglasses.png:512x512"],"prompt":"The woman from <Picture 1> wears the sunglasses from <Picture 2> and lifts an espresso cup at a sunlit Milanese cafe."}
```

- More videos: `ref: [sheet.png:0.92mp, motion.mp4, camera_scene.mp4:0.23mp]`: `<Video 1>` is the performance, `<Video 2>` the scene or camera. Several videos default to `audio: generate`; each soundtrack enters as `<Audio j>`.
- Voice: add an audio file to `ref` with `"audio":"generate"`; the model speaks with that voice instead of playing it. Up to 16 audio tracks (`<Audio 1..N>`).
- `refmod`: `name[:strength 0..1[:copies 1..10]]`, modules you built with the `refmod` job (`teladeck-admin`).
- `lora` with more entries adds styles: `file[:strength[:fold|branch|ref]]`, `"none"` first clears the preset's LoRA. Without the turbo LoRA use `steps: "25"`, `sampler: "euler"`, `shift: "12/3"`, `schedule: "beta"` and drop `knots`.
- `ref-tokens` (`full`, `codec[:drop]`, `pcrg[:drop[:sigma]]`; `codec` needs the CodecOPSD `:ref` LoRA), `ref-cache`, `ref-mask`, `ref-vlm-drop` tune what the references cost. Details in `reference/flags.md`.

### Omni (`recipe:omni`)

The FastH3 Omni checkpoint is an 8-step reference model that makes its own audio. Needs `fasth3_omniref_8step_pruned_int8_convrot.safetensors` (22 GB, catalog set `omni`, not installed unless `status` lists it).

```json render
{"checkpoint":"fasth3_omniref_8step_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"spark":"on","ref":["/server/uploads/portrait.png"],"size":"736x1312","frames":"73","steps":"8","shift":"6/3","audio":"generate","seed":"-1","prompt":"The woman from <Picture 1> looks into the camera and says hello, soft room light."}
```

## Character swap, Remake (`feature:remake`, `recipe:remake`)

Replaces the person in a guide video with a character picture, keeping motion, camera and background. One guide video and at least one picture (or a refmod). The aspect and length follow the guide video, so no `frames` (the length rounds down to `17k+5` frames: a 50 frame guide gives 39). `size` is the pixel budget, for example `0.57mp` made a 1024x576 clip from a 1344x768 guide.

```json render
{"preset":"viggle-remake","checkpoint":"viggle_remake_swap_pruned_int8_convrot.safetensors","quant":["dit=int8"],"size":"0.57mp","seed":"-1","ref":["/server/uploads/guide.mp4","/server/uploads/character.png"],"prompt":"The person in <Video 1> is replaced by the character in <Picture 1>, keeping the original motion, camera and background."}
```

The `viggle_remake_edit_pruned_int8_convrot.safetensors` checkpoint is the edit variant (change parts of the guide video). Sizes 0.38mp, 0.57mp (768p) and 0.92mp are the usual ones. The guide's own sound is kept; `audio: generate` makes new sound.

## Talking avatar (`feature:avatar`)

A portrait plus a speech file. The video lasts as long as the speech. Give the speech 0.6 s of silence in front so the first word is not clipped, and set `frames` to the padded length times 24, rounded up to `17k+5`:

```bash
ffmpeg -i speech.wav -af "adelay=600:all=1" speech_lead.wav
ffprobe -v error -show_entries format=duration -of csv=p=0 speech_lead.wav   # seconds, e.g. 5.2 -> 125 frames -> 141
```

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","spark":"on","size":"768x1344","frames":"141","seed":"-1","first-frame":"/server/uploads/portrait.png","audio":"/server/uploads/speech_lead.wav","prompt":"The person looks at the camera and speaks, lips moving in sync with the speech, with natural facial expressions and slight head movements. The camera stays still."}
```

`audio` as a file is the soundtrack. A window such as `/server/uploads/speech.wav:0.4s-2.8s` (units `s` or `ms`; `forced:0.4s-2.8s` for the clip's own sound) locks only that part and regenerates the rest.

## Continue a clip (`feature:extend`)

Locks the clip at the start and writes on. `extend` is `<path>[:<frames>][:at=<idx>][:no-audio][:soft]`; the size comes from the clip, so no `size`. `frames` is the total length including the clip and must exceed it. `:no-audio` drops the clip's own sound.

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","audio":"generate","spark":"on","frames":"124","seed":"-1","extend":["/server/uploads/clip.mp4"],"prompt":"The boat reaches the end of the street and slips into the drain."}
```

## Dub a clip (`feature:dub`)

New sound for a clip. The picture is copied bit for bit (no re-encode), so size and length come from the clip and you set neither. `format: "wav"` (or `flac`, `mp3`) writes only the sound. The prompt describes the sound.

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","text=int8"],"spark":"on","lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"dub":"/server/uploads/clip.mp4","seed":"42","prompt":"Steady rain on cobblestones, distant traffic, soft footsteps."}
```

## Long videos in windows

When a video does not fit in VRAM or you want scripted beats, render in overlapping windows: `window-frames`, `window-overlap`, `window-blend` (`auto`, `average`, `pin[:carry]`, `warmup[:steps[:carry]]`), `window-rope` (`local`, `global`). Separate the beat of each window in the prompt with ` || ` (or ` | ` for single paragraph prompts). With steps at or below 4, add `"spark-reblock-reuse":"off"`. Reference scoping `:w0`, `:w0-2`, `:w0,2` on a `ref` limits it to windows.

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","text=int8"],"lora":["none"],"sampler":"euler","cfg":"1.0","shift":"6/3","size":"576x1024","frames":"141","audio":"generate","window-frames":"90","window-overlap":"22","window-blend":"pin","seed":"-1","prompt":"Handheld selfie in a sunlit room, a woman speaking warmly: <d>[English] Today we finally closed our first deal.</d> || Handheld selfie in the same room, she smiles excitedly: <d>[English] And it is all thanks to this team.</d>"}
```

## Stop at a step, look, then continue

For an expensive H3 render, set `stop-after-step` (1 up to steps minus 1; single pass, not with windows, a latent upscaler, spectral tracing, a storyboard or a batch). The job ends early and leaves `latent.safetensors` and, for video, `preview.mp4`. If the preview is good, submit the same params again without `stop-after-step`, plus `"canvas":"<path of latent.safetensors>"` and `"resume-step":"<the same k>"`; tela continues from that step with the original audio state. The job page has a Continue button that does exactly this. The seed is fixed when the job is submitted, so the second run matches the first. `save-request` set to `on` also writes `request.safetensors` beside the result: the encoded prompt and references, which the `request` field replays without running the text encoder again.

## Storyboard (`page:storyboard`)

`shots` holds a JSON string: an array (or `{"shots":[...]}`) of shots rendered one after another on a warm engine and joined into one video. Per shot: `prompt` (required), `prompt_neg`, `frames` or `seconds`, `seed`, `cfg`, `refmod`, `ref`, `first_frame`, `last_frame` (`"prev"` chains from the previous shot, `"none"` disables), `chain` (default true after shot 1 when the shot has no picture `ref`). The other parameters apply to all shots. `prompt`, `format`, `first-frame` and `last-frame` stay unset at the top level.

```json render
{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","audio":"generate","spark":"on","size":"1280x704","seed":"-1","shots":"[{\"prompt\":\"A lighthouse at dusk, waves on the rocks.\",\"seconds\":3},{\"prompt\":\"The camera rises to the lamp as it lights.\",\"seconds\":3,\"chain\":true}]"}
```

## Batch over many guide clips (`page:batch`)

`guides` is a list of guide videos; one output per clip with the same settings. It cannot be combined with a video in `ref`. The output name can use `%guide%` (`name` field).

```json render
{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"spark":"on","audio":"forced","seed":"1489","ref":["/server/uploads/sheet.png:0.92mp"],"guides":["/server/uploads/a.mp4","/server/uploads/b.mp4"],"prompt":"Replace the person in the guide video with the woman from <Picture 1>, matching camera motion, lighting and lip-sync."}
```

## Sound and output options

`audio`: `generate`, `none`, `forced` (keep the single input soundtrack), a file, or `file:<start>-<end>`. `format`: `mp4` (default), image types for one frame. `crf`, `pix-fmt` set the encode; `video-codec` (`libx264`, `h264_nvenc` to encode on the GPU, `auto`) and `video-preset` (`ultrafast`..`placebo`, or `p1`..`p7` for NVENC) pick the encoder and its speed; `name` is a filename template (`%date:yyyy-MM-dd%`, `%counter%`, `%prompt%`, `%seed%`, ...). `metadata` is `embed` (settings stored in the MP4 comment, default), `sidecar` or `none`. After a render, upscale or interpolate with `teladeck-enhance`.

Covers (checked by tests): `feature:t2v` `feature:i2v` `feature:fl2va` `feature:ref2va` `feature:remake` `feature:avatar` `feature:extend` `feature:dub` `recipe:t2v` `recipe:fl2va` `recipe:ref2va` `recipe:omni` `recipe:remake` `page:storyboard` `page:batch`
