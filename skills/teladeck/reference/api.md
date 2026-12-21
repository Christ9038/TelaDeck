# TelaDeck HTTP API

Base URL `http://<host>:8080` (the helper reads `$TELADECK_URL`). JSON in, JSON out. Errors are `{"error":{"message","message_zh"}}` with a 4xx or 5xx status. There is no login unless the server runs with `--auth`, then send `Authorization: Bearer <token>`.

Every route the server has is listed here with the exact method and path, and a test keeps this file complete.

`teladeck.py api METHOD PATH [JSON]` calls any of them and prints the reply.

## Jobs

| Route | What it does |
|---|---|
| `POST /api/jobs` | Queue a job: `{"type":"render"\|"enhance"\|"refmod"\|"quantize","params":{...},"extra":["--key=value"]}`. Replies `202` with the job. Everything is validated first; a mistake queues nothing. `extra` is for tela flags the schema does not know yet. |
| `POST /api/preview` | Same body. Validates and returns `{"command":[...]}` (the tela command line) without queuing. Use it to check a recipe. |
| `GET /api/jobs` | Every job, newest first. Fields: `id status progress step steps stage created started finished error command outputs request source executor`. |
| `GET /api/jobs/{id}` | One job. `status` is `queued`, `running`, `completed`, `failed` or `canceled`. `outputs` lists the result files on the server. Each result carries its own settings (PNG text chunk, MP4 comment tag), so it can be replayed; with `metadata: sidecar` a `.json` is written beside it instead. |
| `GET /api/jobs/{id}/log` | The job's log text, with tela's colour codes. |
| `POST /api/jobs/{id}/cancel` | Cancel a queued or running job. |
| `DELETE /api/jobs/{id}` | Remove a finished job. `409` while it runs. |
| `GET /api/events` | Server-sent events for every job change. `?log=<id>` also streams that job's log. |

`render` is every picture or video generation: text, image, first/last frames, references, remake, extend, dub, inpaint, storyboard, batch. `enhance` is upscale, frame interpolation and background removal. `refmod` builds a reference module. `quantize` converts a model.

## Files

| Route | What it does |
|---|---|
| `POST /api/files` | Upload: multipart field `file`. Replies `[{"name","path","size","kind"}]`; use `path` wherever a file is wanted. |
| `GET /api/files` | List a folder: `?dir=<path>` gives `{"dir","entries":[{name,path,dir,size,mtime,kind}],"roots"}`. Without `dir`, the uploads folder. |
| `DELETE /api/files` | Delete an uploaded file: `?path=<path>`. |
| `GET /api/file` | Download or stream a file: `?path=<path>`, add `&download=1` for an attachment. Only paths under the allowed roots (see `GET /api/system` `roots`). |
| `GET /api/thumb` | A small preview picture: `?path=<path>`. |

## System and settings

| Route | What it does |
|---|---|
| `GET /api/system` | `{tela, telaOK, telaPath, teladeck, running, queued, dataDir, modelsDir, outputDir, uploads, roots}`. Check `running` and `queued` before queuing. |
| `GET /api/doctor` | `tela doctor` as JSON: GPU, driver, build, presets. `?device=<n>` picks a GPU, `?models=<dir>` a model root. |
| `GET /api/schema` | Every field of every job type with type, range, default and help text. The source of `reference/flags.md`. |
| `GET /api/settings` | `{env:{...}, resident:{enabled,port,args}}`. |
| `PUT /api/settings` | Replace the settings. Only the variables listed in `flags.md` ("Server environment") are accepted. Changing `resident` restarts that process. |
| `POST /api/login` | `{"token":"..."}`. Only when the server runs with `--auth`. |

## Resident renderer

A resident `tela serve` process keeps the model loaded between jobs. TelaDeck uses it for the requests it can translate and falls back to a one-off `tela` process for the rest.

| Route | What it does |
|---|---|
| `GET /api/resident` | `{running, ready, log}`. |
| `POST /api/resident/{action}` | `restart` or `free` (unload the model, freeing VRAM). `409` while a job runs. |

## Models

| Route | What it does |
|---|---|
| `GET /api/models` | `{dir, installed:[{folder,name,path,size}], catalog:[{id,file,set,size,state,done,total,...}]}`. `state` is `missing`, `downloading`, `installed` and so on. |
| `POST /api/models/download` | `{"id":"<catalog id>","source":"huggingface"\|"modelscope"}`, or `{"id":..,"cancel":true}`. Replies `202`; poll `GET /api/models`. Gated models (Ideogram) fail on Hugging Face without `HF_TOKEN`; use `modelscope`. |
| `GET /api/models/recipes` | `{supported, recipes:[{name,description,license,licenseUrl,components:[{name,variants:[{format,size,file,default}],auto}]}]}`: what `tela pull` can fetch. `supported` is false (and the list empty) for a tela from before 0.5.25. `auto` maps a GPU class (`ada`, `ampere`, ...) to the format `--gpu auto` picks. |
| `GET /api/refmods` | Installed reference modules. |
| `DELETE /api/refmods` | Delete one: `?name=<name>`. |

## Templates

| Route | What it does |
|---|---|
| `GET /api/templates` | All templates. |
| `GET /api/templates/{name}` | One template: `{name, type, params, updated}`; every parameter value is a list of strings. |
| `PUT /api/templates/{name}` | Save: `{"job":"<finished job id>"}` or `{"type":..,"params":{..}}`. The seed is left open. |
| `DELETE /api/templates/{name}` | Delete. |
| `POST /api/templates/{name}/run` | Run with overrides. Fields outside `runs` apply to every run, `runs` is a list of per-job overrides, `count` makes that many seeds of each, `null` removes a saved value, bare file names point to uploads. At most 200 jobs per call; all are validated before the first is queued. |

## Prompt assistant (needs an LLM configured on the server)

| Route | What it does |
|---|---|
| `GET /api/llm` | `{default, profiles:[{name,format,baseURL,model,maxTokens,vision,hasKey}]}`. Keys are never returned. |
| `PUT /api/llm` | Replace the profiles: `{default, profiles:[{name, format, baseURL, model, maxTokens, vision, apiKey}]}`. `format` is `openai` (a `/chat/completions` endpoint) or `anthropic`. `apiKey` is write-only; leaving it out keeps the stored key, `clearKey: true` removes it. |
| `POST /api/llm/test` | `{"name":"<profile>"}` asks the model for a short reply: `{"reply"}`. |
| `GET /api/skill` | Whether MiniMax's H3 prompt-writing skill is installed on the server: `{installed, missing, commit, license, source}`. |
| `POST /api/skill` | With an empty body downloads the three pinned files from GitHub; with a file body imports that copy. |
| `POST /api/prompt` | Streams server-sent `data:` lines (`{"delta":".."}` pieces, then `{"result":..}`, maybe `{"error":..}`). `teladeck.py prompt` reads it for you. Body: `{"profile","mode":"t2va\|i2va\|fl2va\|l2va\|ref2va\|"" (detect),"idea","seconds","refs":["path[:suffix]"],"refNotes":[".."],"refmods":[],"firstFrame","lastFrame","previous","feedback"}`. Replies `{mode, text, issues, warnings}`. |
| `GET /api/enhance/status` | What upscale, interpolation and background removal need: `{ffmpeg, rife, rifeModels, upscaler, weights:{...}, matte:{runtime,model}, toolsDir}`. |
| `GET /api/enhance/probe` | Size, frame rate and frame count of a media file: `?path=<path>` gives `{width,height,rate,fps,frames,image}`. |

## OpenAI-style routes (`tela serve` compatible)

Requests go through the same queue. They take OpenAI's fields plus tela's own names with underscores (`first_frame`, `window_frames`, `prompt_neg`, ...), `quant`, `model` (a checkpoint file name), and `options` (extra `key=value` tela flags). Images and files can be sent as multipart uploads, URLs, data URIs or server paths. Only `n=1` is supported.

| Route | What it does |
|---|---|
| `GET /health` | `{ok, status, version, gpu, vram_free_mb, vram_total_mb, jobs_in_progress, jobs_queued, ready}`. |
| `POST /free` | Release the resident model's VRAM. |
| `GET /v1/models` | Installed checkpoints. |
| `GET /v1/models/{id}` | One of them. |
| `POST /v1/images/generations` | Waits for the picture. `response_format` is `b64_json` or `url`. |
| `POST /v1/images/edits` | Same, with `image` (and `mask`) for editing. |
| `GET /v1/images/{id}/content` | The finished picture. |
| `POST /v1/videos` | Queues a video, replies `202` with a video object. `seconds` (1 to 120) or `frames`, `size`, `input_reference`. |
| `GET /v1/videos` | List. |
| `GET /v1/videos/{id}` | Status of one. |
| `GET /v1/videos/{id}/content` | The finished video. |
| `DELETE /v1/videos/{id}` | Delete (cancels a running one). |
| `POST /render` | Legacy tela route (deprecated): needs `prompt` and `out` (a media path under an allowed directory). |

Prefer `/api/jobs`: the `/v1` routes cover a subset of the parameters.

## Static files

| Route | What it does |
|---|---|
| `GET /` | The web UI (a single page app; every page lives under it). |
