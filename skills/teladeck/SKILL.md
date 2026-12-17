---
name: teladeck
description: Generate and edit pictures (Ideogram 4.6) and make videos (MiniMax H3: text to video, continue a clip, dub a clip, upscale) on the GPU machine through its TelaDeck HTTP API. Use when asked to make, edit or combine an image with text in it, to continue or dub or upscale a video, or to check what the TelaDeck/tela server is doing.
---

# TelaDeck: image and video generation on the GPU box

TelaDeck is a web UI and API in front of the `tela` generator. One GPU does one job at a time and TelaDeck queues the rest, so **always go through its API; never run `tela` over ssh**, which would fight the queue for GPU memory.

- Server: `http://192.168.0.200:8080` (override with `TELADECK_URL`). No login.
- Helper: `teladeck.py` in this folder. Python 3, standard library only. It uploads files, queues a job, waits, downloads the results and prints their local paths.

## Quick start

```bash
python3 teladeck.py status            # server, tela version, queue, installed checkpoints
python3 teladeck.py image "A poster reading \"MILANO DESIGN WEEK\" in bold black type on cream paper" --out ./out
python3 teladeck.py image "Change the jacket to a charcoal blazer, keep the face and background" --ref photo.png --out ./out
python3 teladeck.py image "The woman from the first image wearing the jacket from the second image" --ref a.png --ref b.png --size 1024x1280
```

Each call prints progress to stderr and the saved file paths to stdout (`<out>/<jobid>_result.png`). Exit code 1 and an `error:` line mean the job failed or was refused; read the message, fix the cause, do not just retry. A picture takes about 5 to 15 seconds once it starts.

`--ref` takes a local file (uploaded for you) or a path that already exists on the server. Up to three references.

### The three picture modes

| Mode | Call | What happens |
|---|---|---|
| New picture | `image "prompt" [--size WxH]` | Default 1024x1024. Sides are multiples of 32, at most 4096, aspect at most 6:1. |
| Edit one picture | `image "prompt" --ref a.png` | Output has the picture's own size. The untouched background is kept pixel for pixel. Add `--no-keep-background` to change the whole scene or the light. |
| Combine 2 or 3 pictures | `image "prompt" --ref a.png --ref b.png [--size WxH]` | Name what to take from each: "the woman from the first image", "the coat from the second image". Background keeping is turned off for you. |

Prompt tips for Ideogram 4.6: put exact visible text in double quotes, describe layout and lighting in plain sentences, and for edits say what must stay unchanged. It is CFG-free: do not send a negative prompt or `cfg` above 1.

## Anything else: `job`

`teladeck.py job '<json params>' [--type render|enhance]` queues any job and waits for it. Params are strings or lists of strings; `GET /api/schema` lists every field. Validation runs first, so a mistake queues nothing and the reply says what is wrong.

Video recipes (checkpoints are on the server; `status` lists them). Replace the quoted values.

```bash
# Text to video: 73 frames = 3 s at 24 fps. Frames must be 17k+5 (73, 124, 141, ...).
python3 teladeck.py job '{"checkpoint":"minimax_h3_fl2va_pruned_int8_convrot.safetensors","quant":["dit=int8","vae-video-dec=int8"],"lora":["minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors:1.0"],"sampler":"euler","cfg":"1.0","shift":"6/3","knots":"1.0,0.976744,0.947368,0.909091,0.857143,0.782609,0.666667,0.461538,0.0","audio":"generate","spark":"on","size":"1280x704","frames":"73","seed":"-1","prompt":"..."}'

# Continue a clip (keeps its size; frames is the TOTAL length and must exceed the clip's)
#   same params as above, minus size, plus:  "extend":["/server/path/clip.mp4"],"frames":"124"
#   add ":no-audio" after the path to drop the clip's own sound.

# Dub a silent clip: picture untouched, new sound. "format":"wav" gives the sound only.
python3 teladeck.py job '{"checkpoint":"minimax_h3_ref2va_pruned_int8_convrot.safetensors","quant":["dit=int8","text=int8"],"spark":"on","lora":["pika_h3_flex_ref2va_v1_bf16.safetensors:1.0:fold"],"dub":"/server/path/clip.mp4","seed":"42","prompt":"Steady rain on cobblestones, distant traffic."}'

# Upscale a video or picture (RelayVSR, up to 4x). Add "fps":"48" to interpolate frames as well.
python3 teladeck.py job --type enhance '{"input":"/server/path/clip.mp4","up-height":"1080","up-model":"relayvsr"}'
```

Upload a local clip first to get its server path: `python3 teladeck.py upload clip.mp4`.

## Rules

1. **One job at a time.** Wait for `completed` before queuing the next. `status` shows `running` and `queued`; if others are waiting, tell the user how long it may take instead of piling on. Do not queue batches above a handful without asking.
2. **Read errors, do not loop.** A `failed` job carries a reason (`out of memory`, a missing model, a refused combination). Fix the parameter, or report it. Retrying the same request will fail the same way.
3. **Do not change the server.** No restarting, no `POST /api/models/download`, no deleting jobs or files that you did not create, no `PUT /api/settings`. If a checkpoint is missing, say so and ask.
4. **Ideogram 4.6 is licensed for non-commercial use only.** Say so if the pictures are meant for a product, an ad or sale. The H3 models have their own terms.
5. **There is no login.** Anyone on the network can use this server. Do not put private pictures through it unless the user wants that, and do not expose the address outside the user's network.
6. Results stay on the server under the job's folder too. `teladeck.py` downloads copies; give the user the local paths.

## Raw API (when Python is not available)

All JSON; errors come back as `{"error":{"message","message_zh"}}`.

```bash
B=http://192.168.0.200:8080
curl -s $B/api/system                                          # running, queued, tela, telaOK
curl -s -F file=@photo.png $B/api/files                        # -> [{"path": "/server/path.png", ...}]
curl -s -X POST $B/api/jobs -H 'Content-Type: application/json' \
  -d '{"type":"render","params":{"checkpoint":"ideogram_4.6_int8_convrot.safetensors","steps":"12","format":"png","size":"1024x1024","seed":"-1","prompt":"..."}}'   # 202 -> job with "id"
curl -s $B/api/jobs/$ID                                        # status: queued|running|completed|failed|canceled; step, steps, outputs, error
curl -s "$B/api/file?path=/server/path/result.png&download=1" -o result.png
curl -s -X POST $B/api/jobs/$ID/cancel                         # only for a job you started
curl -s -X POST $B/api/preview -H 'Content-Type: application/json' -d '{...same body...}'   # shows the tela command without running it
```

Single-picture edit adds `"ref":["/server/path.png"]` and no `size`; combining adds `"ref":[a,b]`, `"size"` and `"snapback":"off"`.
