---
name: teladeck
description: Start here for anything on the TelaDeck GPU server (the web UI and API in front of the tela generator for MiniMax H3 video and Ideogram 4.6 pictures). Covers how to reach it, how jobs work (upload, queue, wait, download, cancel), the shared rules for one GPU, the helper script and every API route. Then points to the skills for pictures, video, editing, upscaling and server administration.
---

# TelaDeck: the hub

TelaDeck queues jobs for one GPU and runs them through `tela`. **Always go through its HTTP API; never run `tela` over ssh**, which would fight the queue for GPU memory.

- Server: `http://127.0.0.1:8080` unless `TELADECK_URL` says otherwise; set it when TelaDeck runs on another machine, and ask the user for the address if you do not have it. There is no login unless the server runs with `--auth` (see `reference/api.md`); the helper sends no token.
- Helper: `teladeck.py` in this folder. Python 3, standard library only. Without Python, use `teladeck.sh` (bash and curl).

## Which skill

| You want | Skill |
|---|---|
| A new picture, edit a picture, combine pictures, text in pictures, high resolution stills | `teladeck-image` |
| Any video: text, image, first and last frame, references, character swap, talking head, continue, dub, long video, storyboard, batch, writing the prompt | `teladeck-video` |
| Change part of a picture or video: mask, FaceFix, ControlNet, replay a result | `teladeck-edit` |
| Higher resolution video or picture, more frames per second, background removed (green screen, transparent video) | `teladeck-enhance` |
| Models, downloads, reference modules, quantizing, settings, the resident renderer, templates, the prompt assistant, system checks | `teladeck-admin` |

Parameters for every job type are listed in `reference/flags.md` (generated from the server's schema, always complete). Every route is in `reference/api.md`.

## The helper

```bash
python3 teladeck.py status                       # server, tela version, queue, installed checkpoints
python3 teladeck.py upload clip.mp4 photo.png    # prints the server path of each
python3 teladeck.py image "prompt" [--ref a.png]... [--size WxH]    # Ideogram picture, see teladeck-image
python3 teladeck.py job '<params json>' [--type render|enhance|refmod|quantize|pull] [--out DIR]
python3 teladeck.py wait JOB_ID [--out DIR]      # wait for a job and download its results
python3 teladeck.py jobs [--status running|queued|completed|failed|canceled] [--limit N]
python3 teladeck.py log JOB_ID [--tail N]        # the job's log without colour codes
python3 teladeck.py cancel JOB_ID
python3 teladeck.py prompt "idea" [--seconds N] [--mode t2va|i2va|fl2va|l2va|ref2va] [--ref FILE]... [--first FILE] [--last FILE]
python3 teladeck.py api METHOD PATH ['{"json":"body"}']    # any route in reference/api.md
```

`job` and `image` print progress to stderr and the downloaded files' paths to stdout, one per line, as `<out>/<jobid>_<name>`. Exit code 1 plus an `error:` line means the request was refused or the job failed. The default `--out` is `./teladeck-out`.

## How a job works

1. **Files first.** Anything the job reads (pictures, clips, audio, masks) must be on the server. `upload` puts a local file there and returns its path; `image` and `prompt` do that for you. Files already on the server are used by path. A bare file name also works for files in the uploads folder.
2. **Queue.** `POST /api/jobs {"type":..., "params":{...}}`. Parameters are strings or lists of strings (numbers and booleans are converted). Everything is validated before it is queued, so a refused request costs nothing, and the error says what to change. `POST /api/preview` with the same body only validates and shows the tela command line; use it to check an unfamiliar combination.
3. **Wait.** `GET /api/jobs/{id}` until `status` is `completed`, `failed` or `canceled`. `step` and `steps` show progress. A failed job has `error`.
4. **Collect.** `outputs` lists result files on the server; `GET /api/file?path=...&download=1` fetches one. The result file itself carries its exact settings (see "replay" in `teladeck-edit`).

Common conventions:

- **Frames** for video are `17k+5` at 24 fps: 73 (3 s), 124 (5 s), 141, 209, 362 (15 s). tela rounds up when they do not fit. `frames` is a string: `"73"`.
- **Size** is `WxH` (multiples of 32) or megapixels such as `0.92mp`. Video is native at 1344x768 or 768x1344 and works up to about 1920x1088; pictures run up to 4096.
- **Seed**: `"-1"` is random. A fixed seed repeats the same result with the same settings.
- **Checkpoint names** are file names under `diffusion_models/` on the server; `status` lists the installed ones. A missing one is a download job (see `teladeck-admin`), not something to work around.
- **`<Picture 1>`, `<Video 1>`, `<Audio 1>`** in a prompt refer to the `ref` entries of that kind in order.

## Rules

1. **One job at a time.** Wait for `completed` before the next. `status` shows `running` and `queued`; if people are waiting, say how long it may take instead of piling on. Ask before queuing more than a handful.
2. **Read errors, do not loop.** A failed job gives a reason (out of memory, a missing model, a refused combination). Change the parameter or report it. The same request fails the same way.
3. **Do not change the server** (restart, delete jobs or files you did not create, download models, change settings, quantize) unless the user asked for exactly that. `teladeck-admin` says how once they have.
4. **Licences.** Ideogram 4.6 is non-commercial only. The H3 models have their own terms. Say so when the output is for a product or an ad.
5. **No login.** Do not send private material through unless the user wants that, and do not expose the address outside their network.
6. Results also stay on the server under the job's folder. Give the user the local paths the helper printed.

## When Python is not available

`teladeck.sh` in this folder does the same work with only bash and curl. Every recipe in these skills runs with it: the `params` JSON is identical.

| With Python | Without |
|---|---|
| `teladeck.py status` | `teladeck.sh status` (the server's full answer, without the checkpoint list; that is `teladeck.sh api GET /api/models`) |
| `teladeck.py upload a.png b.mp4` | `teladeck.sh upload a.png b.mp4` |
| `teladeck.py job '<json>' --type enhance --out DIR` | `teladeck.sh job '<json>' enhance DIR` (type defaults to `render`) |
| `teladeck.py wait ID --out DIR` | `teladeck.sh wait ID DIR` |
| `teladeck.py jobs`, `log ID`, `cancel ID` | the same names; `jobs` and `log` print the raw reply |
| `teladeck.py api METHOD PATH [BODY]` | the same |
| `teladeck.py prompt "idea"` | `teladeck.sh api POST /api/prompt '{"idea":"...","seconds":6}'`; take `result.text` from the last `data:` line |
| `teladeck.py image "prompt" --ref a.png` | upload the references, then `teladeck.sh job` with `{"checkpoint":"ideogram_4.6_int8_convrot.safetensors","steps":"12","format":"png","seed":"-1","prompt":"...","ref":[...]}`. With no reference add `"size":"1024x1024"`; with two or three add `"size"` and `"snapback":"off"` |

Exit code and output match the helper: progress on stderr, local result paths on stdout, `error:` and a non-zero exit on failure. Where bash is missing too (plain Windows), call the routes in `reference/api.md` with any HTTP client.

Covers (checked by tests): `page:simple` `page:generate` `page:api` `page:jobs`
