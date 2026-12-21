---
name: teladeck-admin
description: Manage the TelaDeck server itself. Check health and GPU (system, doctor, health), list and download models, build reference modules (RefMod), quantize checkpoints, change server settings and environment variables, control the resident renderer, save and run templates for repeated jobs, set up the LLM prompt assistant and the H3 prompt skill, manage jobs and uploaded files, and use the OpenAI-style /v1 routes. Only change things when the user asked for that change.
---

# Administration

Hub rules are in the `teladeck` skill. **Everything here except the read-only checks changes the shared server. Do it only when the user asked for exactly that**, and say what you changed. Several of these need the GPU idle: check `python3 teladeck.py status` (`running` 0, `queued` 0) first. `python3 teladeck.py api METHOD PATH [json]` calls every route below.

## Health (`page:system`)

```bash
python3 teladeck.py status                      # tela version, queue, installed checkpoints
python3 teladeck.py api GET /api/system         # paths, roots (the folders files can be read from), running, queued
python3 teladeck.py api GET /api/doctor         # tela doctor: GPU, driver, build, presets (?device=1 for another GPU)
python3 teladeck.py api GET /health             # tela serve style: vram_free_mb, vram_total_mb, jobs_in_progress, version
python3 teladeck.py api GET /api/enhance/status # ffmpeg, RIFE, upscaler and background removal files
```

`telaOK: false` means TelaDeck cannot run tela: report it, do not try to fix the machine.

## Models (`page:models`)

`GET /api/models` gives `installed` (folder, name, path, size) and `catalog` (every model TelaDeck knows how to fetch, with `id`, `file`, `set`, `size`, `state`, progress). Catalog sets: `base` (video VAE, audio VAE, text encoder), `int4`, `int8`, `image`, `pi-h3`, `anyflow2`, `codec`, `viggle` (Remake), `blackwell` (NVFP4, only for RTX 50 cards), `upscale`, `interpolate` (the RIFE program), `omni`, `turbo`, `singularity`, `optional`, `ideogram`, `matte` (background removal). Folders scanned: `diffusion_models`, `text_encoders`, `vae`, `loras`, `loras/dials`, `dials`, `model_patches`, `latent_upscale_models`, `refmods`, and the ComfyUI folders.

```bash
python3 teladeck.py api POST /api/models/download '{"id":"<catalog id>","source":"modelscope"}'
python3 teladeck.py api GET /api/models        # watch state, done and total
python3 teladeck.py api POST /api/models/download '{"id":"<catalog id>","cancel":true}'
```

Recipes (tela 0.5.25 and later): `GET /api/models/recipes` lists the named weight sets `tela pull` fetches and checks itself (today `ref2va`: DiT, text encoder, both VAEs). A download is a job of type `pull`, so it queues behind renders and its progress is the job's terminal log:

```bash
python3 teladeck.py api GET /api/models/recipes
python3 teladeck.py job --type pull '{"recipe":["ref2va"],"gpu":["auto"]}'   # gpu auto picks the files that suit this card; off keeps the defaults
python3 teladeck.py job --type pull '{"recipe":["ref2va"],"quant":["dit=bf16"]}'   # another file for one component
```

The recipe's license applies to the files; show `license` and `licenseUrl` to the user before downloading.

Background removal is set `matte`: the BiRefNet weights (0.5 GB, both sources) and ONNX Runtime for CUDA 13 (0.25 GB, always from GitHub). The GPU also needs CUDA 13 and cuDNN 9 (CUDA 13 build) installed on the system; TelaDeck does not download those. `TELADECK_ORT` points at another `libonnxruntime.so`.

Downloads are large (10 to 22 GB for checkpoints) and keep the disk and network busy. Ask the user first, name the files and sizes, and check free disk space (`GET /api/system`). `source` is `huggingface` (default) or `modelscope` (usually faster from China, complete for INT8 and Ideogram). Gated models (Ideogram) fail on Hugging Face without an `HF_TOKEN` in the server settings; use `modelscope`. Files are verified against their published sha256. ControlNet, dial and latent-upscaler files are not in the catalog: they have to be copied onto the server by hand.

## Reference modules (`page:refmod`)

A RefMod bakes a character, object or scene from pictures, video or audio into a small module (`refmod` list entries in `render`: `name[:strength[:copies]]`). Build one with a `refmod` job; it lands in the refmods folder.

```json refmod
{"ref":["/server/uploads/face_front.png","/server/uploads/face_side.png"],"output":"la_dama_1mp","concept":"character","retention":"fully_preserved","size":"1mp","description":"A woman with short silver hair and green eyes."}
```

Fields: `ref` (at least one source), `output` (module name), `name` (label), `concept` (`character`), `description`, `mask` (background mask), `retention` (`fully_preserved`, `partially_preserved`, `attribute_transfer`, `weak_reference`, or `0..1`), `max-seconds` (audio), `frames` (video), `size` (`WxH` or `1mp`), `dtype` (`f32`, `f16`, `bf16`), `models`, `device`. List with `GET /api/refmods`, delete with `DELETE /api/refmods?name=<name>`.

## Quantize (`page:quantize`)

Converts a checkpoint to INT4 or NVFP4, optionally baking in a LoRA. Slow and needs the GPU to itself; the output must not exist yet.

```json quantize
{"in":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","output":"my-ref2va-int4","format":"int4","hadamard":"16","av-lambda":"0.25","keep-int8-blocks":"0,1,48,49"}
```

Fields: `in` (source checkpoint), `output`, `format` (`int4`, `nvfp4`), `lora` (bake a LoRA), `act-scales`, `hessians` (directory; enables full-Hessian GPTQ), `hadamard` (`none`, `16`), `av-lambda` (audio against video weight, defaults 0.25 INT4 and 0.35 NVFP4), `keep-int8-blocks` (block numbers or ranges kept INT8 inside the INT4 or NVFP4 file, e.g. `0,1,48,49` or `1,31-37`), `models`, `device`. The `quant` parts accepted by renders (for example `text=w4a16`, `vae-video-dec=fp16`) are in `reference/flags.md`.

## Settings and the resident renderer (`page:service`)

A resident `tela serve` process keeps the model loaded between jobs, so the next render skips loading. TelaDeck uses it for requests it can translate and falls back to a one-off tela process for the rest.

```bash
python3 teladeck.py api GET /api/resident                 # running, ready, log
python3 teladeck.py api POST /api/resident/free           # unload the model and free VRAM (409 while a job runs)
python3 teladeck.py api POST /api/resident/restart
python3 teladeck.py api GET /api/settings                 # {env:{...}, resident:{enabled, port, args}}
python3 teladeck.py api PUT /api/settings '{"env":{"TELA_VRAM_BUDGET":"24gb"},"resident":{"enabled":true,"port":8765,"args":[]}}'
```

`PUT /api/settings` replaces the whole object, so read it first and send it back with your change. Only the environment variables in `reference/flags.md` ("Server environment") are accepted (model roots, cache, output dir, VRAM and RAM budgets, `HF_TOKEN`, `HF_ENDPOINT`, `MODELSCOPE_ENDPOINT`, the RIFE and upscaler program paths, and so on). Changing `resident` restarts that process. Server flags such as `--listen`, `--auth`, `--tls-cert` are command line options and cannot be changed through the API; tell the user to restart the server themselves.

`resident.args` are the start arguments of `tela serve`. Two are worth knowing (tela 0.5.26): `--start-free` starts the server without loading weights (the first request loads them, and TelaDeck already counts such a server as ready), and `--idle-unload-seconds=N` frees the GPU after N idle seconds. Both are checkboxes and a number on the Service page; add or remove their lines in `args`, and restart the resident server.

## Templates (`page:api`)

A template is a saved job: everything fixed once, only the prompt and files change per run. Best for repeated work.

```bash
python3 teladeck.py api PUT /api/templates/poster '{"job":"<finished job id>"}'          # the seed is left open
python3 teladeck.py api PUT /api/templates/poster '{"type":"render","params":{...}}'      # or from parameters
python3 teladeck.py api GET /api/templates
python3 teladeck.py api POST /api/templates/poster/run '{"runs":[{"prompt":"One"},{"prompt":"Two"}],"count":2}'
python3 teladeck.py api DELETE /api/templates/poster
```

`run` overrides any saved parameter. Fields outside `runs` apply to every run, `runs` has one object per job, `count` makes that many seeds of each (a fixed `seed` goes up by one), `null` removes a saved value, a bare file name points to an upload. At most 200 jobs per call, all validated before the first is queued: wait for them one at a time as in the hub rules.

## Prompt assistant

An LLM on the server that writes H3 prompts (`teladeck.py prompt`). It needs an LLM profile and MiniMax's prompt-writing skill files.

```bash
python3 teladeck.py api GET /api/llm                      # profiles (keys are never returned)
python3 teladeck.py api PUT /api/llm '{"default":"main","profiles":[{"name":"main","format":"openai","baseURL":"https://host/v1","model":"qwen","maxTokens":4096,"vision":false,"apiKey":"..."}]}'
python3 teladeck.py api POST /api/llm/test '{"name":"main"}'
python3 teladeck.py api GET /api/skill                    # installed? which commit
python3 teladeck.py api POST /api/skill                   # empty body: download the pinned files from GitHub
```

The API key you pass is the user's secret: take it from them, never print or store it elsewhere. `format` is `openai` (a `/chat/completions` endpoint) or `anthropic`; `vision: true` lets the model see reference pictures. The skill files are MiniMax's, under their licence.

## Jobs and files

```bash
python3 teladeck.py jobs --status failed --limit 10
python3 teladeck.py log <job id> --tail 60
python3 teladeck.py cancel <job id>                       # only jobs you started
python3 teladeck.py api DELETE /api/jobs/<job id>         # finished jobs only (409 while running)
python3 teladeck.py api GET '/api/files?dir=/path'        # list a folder under the allowed roots
python3 teladeck.py api DELETE '/api/files?path=/path'   # an uploaded file
python3 teladeck.py api GET '/api/events'                 # server-sent events for every job change
```

Do not delete other people's jobs or uploads. Jobs may belong to someone using the web UI at the same time.

## OpenAI-style routes

`/v1/models`, `/v1/images/generations`, `/v1/images/edits`, `/v1/videos` (and `/{id}`, `/{id}/content`), `/health`, `/free` and the legacy `/render` follow `tela serve` and go through the same queue, so existing OpenAI-compatible clients and the ComfyUI nodes work against TelaDeck. They accept a subset of the parameters; prefer `/api/jobs`. Details per route are in `reference/api.md`.

Covers (checked by tests): `page:models` `page:system` `page:service` `page:refmod` `page:quantize`
