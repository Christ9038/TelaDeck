#!/usr/bin/env python3
"""Command line helper for a TelaDeck server. Standard library only.

  teladeck.py status
  teladeck.py upload FILE...
  teladeck.py image "prompt" [--ref FILE]... [--size 1024x1024] [--seed N] [--keep-background|--no-keep-background] [--out DIR]
  teladeck.py job '<json params>' [--type render|enhance] [--out DIR]
  teladeck.py wait JOB_ID [--out DIR]
  teladeck.py jobs [--status running|queued|completed|failed|canceled] [--limit N]
  teladeck.py log JOB_ID [--tail N]
  teladeck.py cancel JOB_ID
  teladeck.py api METHOD PATH [JSON_BODY]
  teladeck.py prompt "idea" [--seconds N] [--mode t2va|i2va|fl2va|l2va|ref2va] [--ref FILE]... [--first FILE] [--last FILE]

The server is read from $TELADECK_URL (default http://192.168.0.200:8080).
Every command prints what it did; the last lines are the local result paths.
"""
import argparse
import json
import re
import mimetypes
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

BASE = os.environ.get("TELADECK_URL", "http://192.168.0.200:8080").rstrip("/")
IDEOGRAM = {"checkpoint": "ideogram_4.6_int8_convrot.safetensors", "steps": "12", "format": "png"}
TERMINAL = ("completed", "failed", "canceled")


def say(*a):
    print(*a, file=sys.stderr, flush=True)


def call(method, path, body=None, raw=False, headers=None):
    req = urllib.request.Request(BASE + path, method=method, headers=headers or {})
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, data, timeout=60) as r:
            out = r.read()
            return out if raw else json.loads(out or b"null")
    except urllib.error.HTTPError as e:
        try:
            err = json.loads(e.read())["error"]
            msg = err.get("message_zh") or err.get("message") or err
        except Exception:
            msg = e.reason
        sys.exit(f"error: {method} {path}: {e.code} {msg}")
    except urllib.error.URLError as e:
        sys.exit(f"error: cannot reach {BASE}: {e.reason}")


def upload(path):
    """Uploads a local file and returns the path the server knows it by."""
    boundary = uuid.uuid4().hex
    name = os.path.basename(path)
    kind = mimetypes.guess_type(name)[0] or "application/octet-stream"
    with open(path, "rb") as f:
        payload = f.read()
    body = (f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{name}"\r\n'
            f"Content-Type: {kind}\r\n\r\n").encode() + payload + f"\r\n--{boundary}--\r\n".encode()
    req = urllib.request.Request(BASE + "/api/files", data=body, method="POST",
                                 headers={"Content-Type": f"multipart/form-data; boundary={boundary}"})
    try:
        with urllib.request.urlopen(req, timeout=300) as resp:
            r = json.loads(resp.read())
    except urllib.error.HTTPError as e:
        sys.exit(f"error: upload {name}: {e.code} {e.read().decode(errors='replace')[:200]}")
    return r[0]["path"]


def server_path(ref):
    """A local file is uploaded; anything else is taken to be a path on the server."""
    if os.path.isfile(ref):
        p = upload(ref)
        say(f"uploaded {ref} -> {p}")
        return p
    return ref


def wait(job_id, timeout=3600):
    start, last = time.time(), None
    while True:
        j = call("GET", f"/api/jobs/{job_id}")
        shown = (j["status"], j.get("step"), j.get("steps"))
        if shown != last:
            say(f"{job_id}: {j['status']}" + (f" step {j['step']}/{j['steps']}" if j.get("steps") else ""))
            last = shown
        if j["status"] in TERMINAL:
            return j
        if time.time() - start > timeout:
            sys.exit(f"error: {job_id} still {j['status']} after {timeout}s (it keeps running on the server)")
        time.sleep(2)


def clean_log(text):
    """tela draws progress with colour codes, carriage returns and block-character previews; keep the words."""
    lines = []
    for raw in text.replace("\r", "\n").splitlines():
        line = re.sub(r"\x1b\[[0-9;?]*[A-Za-z]", "", raw)
        line = re.sub(r"\x1b?\[[0-9;]*$", "", line)  # an escape cut off at the end of the log
        line = re.sub(r"[▀▄█░▒▓]{3,}", "", line).strip()
        if line:
            lines.append(line)
    return lines


def fetch(job, out):
    os.makedirs(out, exist_ok=True)
    paths = []
    for o in job["outputs"]:
        if o.endswith(".json"):
            continue
        # Two jobs both write result.*, so keep the job id in the name.
        dest = os.path.join(out, f"{job['id']}_{os.path.basename(o)}")
        q = urllib.parse.urlencode({"path": o, "download": "1"})
        with open(dest, "wb") as f:
            f.write(call("GET", f"/api/file?{q}", raw=True))
        paths.append(dest)
    return paths


def write_prompt(body):
    """Asks the server's LLM for an H3 video prompt; the reply is a stream of data: lines."""
    req = urllib.request.Request(BASE + "/api/prompt", data=json.dumps(body).encode(), method="POST",
                                 headers={"Content-Type": "application/json"})
    result = error = None
    try:
        with urllib.request.urlopen(req, timeout=300) as r:
            for raw in r:
                line = raw.decode(errors="replace").strip()
                if not line.startswith("data:"):
                    continue
                ev = json.loads(line[5:])
                result = ev.get("result", result)
                error = ev.get("error", error)
    except urllib.error.HTTPError as e:
        try:
            err = json.loads(e.read())["error"]
            sys.exit(f"error: prompt: {e.code} {err.get('message_zh') or err.get('message')}")
        except ValueError:
            sys.exit(f"error: prompt: {e.code} {e.reason}")
    if error:
        sys.exit(f"error: prompt: {error.get('message_zh') or error.get('message')}")
    return result or {}


def finish(job, out):
    if job["status"] != "completed":
        sys.exit(f"error: job {job['id']} {job['status']}: {job.get('error') or 'no reason given'}")
    for p in fetch(job, out):
        print(p)


def submit(kind, params):
    s = call("GET", "/api/system")
    if s["queued"] + s["running"] > 3:
        say(f"note: the server already has {s['running']} running and {s['queued']} queued")
    job = call("POST", "/api/jobs", {"type": kind, "params": params})
    say(f"queued {job['id']}")
    return job["id"]


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("status")
    p = sub.add_parser("upload"); p.add_argument("files", nargs="+")
    p = sub.add_parser("image")
    p.add_argument("prompt"); p.add_argument("--ref", action="append", default=[]); p.add_argument("--size")
    p.add_argument("--seed"); p.add_argument("--out", default="teladeck-out")
    p.add_argument("--keep-background", dest="keep", action="store_true", default=None)
    p.add_argument("--no-keep-background", dest="keep", action="store_false")
    p = sub.add_parser("job"); p.add_argument("params"); p.add_argument("--type", default="render"); p.add_argument("--out", default="teladeck-out")
    p = sub.add_parser("wait"); p.add_argument("id"); p.add_argument("--out", default="teladeck-out")
    p = sub.add_parser("jobs"); p.add_argument("--status"); p.add_argument("--limit", type=int, default=15)
    p = sub.add_parser("log"); p.add_argument("id"); p.add_argument("--tail", type=int, default=40)
    p = sub.add_parser("cancel"); p.add_argument("id")
    p = sub.add_parser("prompt"); p.add_argument("idea"); p.add_argument("--seconds", type=float, default=0)
    p.add_argument("--mode", default=""); p.add_argument("--ref", action="append", default=[])
    p.add_argument("--first", default=""); p.add_argument("--last", default="")
    p = sub.add_parser("api"); p.add_argument("method"); p.add_argument("path"); p.add_argument("body", nargs="?")
    a = ap.parse_args()

    if a.cmd == "status":
        s = call("GET", "/api/system")
        m = call("GET", "/api/models")
        have = sorted({x["name"] for x in m["installed"] if x["folder"] == "diffusion_models"})
        print(json.dumps({"server": BASE, "tela": s["tela"], "ok": s["telaOK"], "running": s["running"],
                          "queued": s["queued"], "checkpoints": have}, ensure_ascii=False, indent=2))
    elif a.cmd == "upload":
        for f in a.files:
            print(upload(f))
    elif a.cmd == "image":
        refs = [server_path(r) for r in a.ref]
        params = {**IDEOGRAM, "prompt": a.prompt, "seed": a.seed or "-1"}
        if refs:
            params["ref"] = refs
        if len(refs) > 3:
            sys.exit("error: Ideogram takes at most three reference pictures")
        if len(refs) == 1:
            # One picture is edited at its own size; the background stays unless told otherwise.
            if a.size:
                params["size"] = a.size
            if a.keep is False:
                params["snapback"] = "off"
        else:
            params["size"] = a.size or "1024x1024"
            if len(refs) > 1:
                params["snapback"] = "off"  # a fusion must not paste the first picture's background back
        finish(wait(submit("render", params)), a.out)
    elif a.cmd == "job":
        try:
            params = json.loads(a.params)
        except json.JSONDecodeError as e:
            sys.exit(f"error: params is not JSON: {e}")
        finish(wait(submit(a.type, params)), a.out)
    elif a.cmd == "wait":
        finish(wait(a.id), a.out)
    elif a.cmd == "jobs":
        rows = call("GET", "/api/jobs")
        rows = [j for j in rows if not a.status or j["status"] == a.status]
        rows.sort(key=lambda j: j["created"], reverse=True)
        for j in rows[: a.limit]:
            r = j["request"]
            ps = r.get("params") or {}
            what = next((ps[k][0] if isinstance(ps[k], list) else ps[k] for k in ("prompt", "input", "output") if ps.get(k)), "")
            print(f"{j['id']}  {j['status']:<9} {r['type']:<8} {str(what).replace(chr(10), ' ')[:70]}")
    elif a.cmd == "log":
        text = call("GET", f"/api/jobs/{a.id}/log", raw=True).decode(errors="replace")
        print("\n".join(clean_log(text)[-a.tail:]))
    elif a.cmd == "cancel":
        call("POST", f"/api/jobs/{a.id}/cancel")
        print(f"cancel requested for {a.id}")
    elif a.cmd == "prompt":
        body = {"idea": a.idea, "seconds": a.seconds, "mode": a.mode,
                "refs": [server_path(r) for r in a.ref],
                "firstFrame": server_path(a.first) if a.first else "", "lastFrame": server_path(a.last) if a.last else ""}
        res = write_prompt(body)
        for w in (res.get("warnings") or []) + [i.get("en", str(i)) if isinstance(i, dict) else str(i) for i in (res.get("issues") or [])]:
            say("note:", w)
        say("mode:", res.get("mode"))
        print(res.get("text", ""))
    elif a.cmd == "api":
        body = json.loads(a.body) if a.body else None
        out = call(a.method.upper(), a.path, body, raw=True)
        try:
            print(json.dumps(json.loads(out), ensure_ascii=False, indent=2))
        except ValueError:
            sys.stdout.buffer.write(out)


if __name__ == "__main__":
    main()
