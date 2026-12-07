# TelaDeck

English | [简体中文](README.zh-CN.md)

A bilingual (English / Chinese) web UI and API server for [sfumato-ai/tela](https://github.com/sfumato-ai/tela). One static binary on the GPU machine; no Node or Python needed there.

## Features

- **Generate**: text to image/video, reference to video, first/last frame, character swap; tela's flags grouped into forms, plus free-form extra arguments
- **Inpaint** with an in-browser mask painter and FaceFix
- **Storyboard** (`--shots`) and **batch** (`--guides`)
- **RefMod** building and management, checkpoint **quantization**
- **Jobs**: single-GPU queue, live terminal preview, cancel, gallery, reuse settings
- **Models**: list installed weights, resumable Hugging Face downloads
- **System**: `tela doctor`, tela environment variables
- **API**: `tela serve` compatible routes plus `/api/*`; optional resident mode keeps models loaded

## Deploy

Requires [tela](https://github.com/sfumato-ai/tela) on the GPU machine (with its NVIDIA driver, ffmpeg and ffprobe).

Build on a development machine (Go 1.25+, Node 20+):

```bash
make linux        # dist/teladeck-linux-amd64
```

Copy it to the GPU machine and run it. It listens on `0.0.0.0:8080`; an access token is generated on first start, printed to the log and stored in `~/.teladeck/token`.

| Flag | Meaning |
|---|---|
| `--listen host:port` | Listen address, default `0.0.0.0:8080` |
| `--tela <path>` | tela binary, default PATH then `~/.local/bin/tela` |
| `--data <dir>` | Uploads, jobs and settings, default `~/.teladeck` |
| `--root <dir>` | Extra directory the UI may read (repeatable) |
| `--no-auth` | No token: anyone who reaches the port controls the server |
| `--open-v1` | `/v1`, `/health`, `/free`, `/render` without a token (needed by the ComfyUI nodes) |
| `--tls-cert` / `--tls-key` | Serve HTTPS. Without it the token travels in clear text; use on trusted networks only |

## Notes

- With neither model nor preset set, tela uses its default preset, whose Singularity checkpoint is not in the official download list. Use a quick-start recipe or pick a checkpoint.
- By default each job starts tela afresh. Resident mode reuses loaded models for plain renders, without step preview; cancelling restarts the resident server.
- Flags follow tela 0.5.6. Newer ones can be passed as extra arguments.
- Not included: the ComfyUI nodes, tela's developer scripts, Windows support.
- tela is licensed under BSL 1.1; model weights have their own licenses.

## Develop

```bash
go build -o /tmp/faketela ./test/faketela     # stands in for tela without a GPU
go run ./cmd/teladeck --listen 127.0.0.1:8080 --tela /tmp/faketela
cd web && npm run dev                         # hot reload, proxies to :8080
make test
```

`internal/schema/schema.json` is the single source for every flag, used by both the forms and argv building.
