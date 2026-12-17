#!/usr/bin/env python3
"""Claude Code hook -> jurnal Google Drive "0. AI ASSISTANT/8. LOGS".

Dipasang sebagai hook Stop di ~/.claude/settings.json. Setiap kali satu giliran
Claude Code selesai, skrip ini membaca bagian baru transkrip sesi (pesan
pengguna, jawaban/keputusan Claude, perintah terminal/tool) lalu mengirimnya ke
panel POST /api/bridge/journal agar ditambahkan ke LOG-YYYY-MM-DD.md di Drive.

Best-effort dan selalu exit 0: kegagalan jaringan disimpan ke antrean lokal
(journal-pending.jsonl) dan dicoba lagi pada giliran berikutnya.
"""
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("VPSDASH_BRIDGE_URL", "http://127.0.0.1:24817").rstrip("/")
STATE_DIR = os.path.expanduser("~/.local/state/vpsdash-assistant")
TOKEN_FILE = os.path.join(STATE_DIR, "token")
OFFSETS_FILE = os.path.join(STATE_DIR, "journal-offsets.json")
PENDING_FILE = os.path.join(STATE_DIR, "journal-pending.jsonl")
CHUNK_CHARS = 12000


def clip(text, n):
    text = (text or "").strip()
    return text if len(text) <= n else text[: n - 1] + "…"


def get_token():
    tok = os.environ.get("VPSDASH_BRIDGE_TOKEN", "").strip()
    if tok:
        return tok
    try:
        with open(TOKEN_FILE) as f:
            tok = f.read().strip()
            if tok:
                return tok
    except OSError:
        pass
    try:
        out = subprocess.run(
            ["docker", "run", "--rm", "-v", "vpsdash_panel-data:/data",
             "--entrypoint", "cat", "alpine:3", "/data/bridge-token"],
            capture_output=True, text=True, timeout=20,
        )
        tok = out.stdout.strip()
        if out.returncode == 0 and tok:
            os.makedirs(STATE_DIR, exist_ok=True)
            with open(TOKEN_FILE, "w") as f:
                f.write(tok + "\n")
            os.chmod(TOKEN_FILE, 0o600)
            return tok
    except Exception:
        pass
    return ""


def post_journal(payload, token):
    data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(
        BASE + "/api/bridge/journal", data=data, method="POST",
        headers={"Content-Type": "application/json", "Authorization": "Bearer " + token},
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status == 200
    except urllib.error.HTTPError as e:
        if e.code == 401:
            return False
        return False
    except Exception:
        return False


def flush_pending(token):
    try:
        lines = [ln.strip() for ln in open(PENDING_FILE, encoding="utf-8") if ln.strip()]
    except OSError:
        return
    if not lines:
        return
    keep = []
    for ln in lines:
        try:
            payload = json.loads(ln)
        except Exception:
            continue
        if not post_journal(payload, token):
            keep.append(ln)
    try:
        if keep:
            with open(PENDING_FILE, "w", encoding="utf-8") as f:
                f.write("\n".join(keep) + "\n")
        else:
            os.remove(PENDING_FILE)
    except OSError:
        pass


def add_pending(payload):
    try:
        os.makedirs(STATE_DIR, exist_ok=True)
        with open(PENDING_FILE, "a", encoding="utf-8") as f:
            f.write(json.dumps(payload, ensure_ascii=False) + "\n")
    except OSError:
        pass


def summarize_tool(name, inp):
    inp = inp if isinstance(inp, dict) else {}
    if name == "Bash":
        cmd = clip(inp.get("command", ""), 1200)
        return f"- Perintah terminal: `{cmd}`"
    keys = ("file_path", "path", "pattern", "query", "url", "description",
            "old_string", "new_string", "content", "prompt", "tool_name")
    for k in keys:
        v = inp.get(k)
        if isinstance(v, str) and v.strip():
            return f"- Alat {name}: {k}={clip(v, 240)}"
    return f"- Alat {name}"


def build_text(lines):
    """Ekstrak aktivitas baru dari baris JSONL transkrip Claude Code."""
    out = []
    for raw in lines:
        raw = raw.strip()
        if not raw:
            continue
        try:
            d = json.loads(raw)
        except Exception:
            continue
        typ = d.get("type")
        msg = d.get("message") if isinstance(d.get("message"), dict) else {}
        content = msg.get("content")
        if typ == "user":
            if isinstance(content, str):
                t = content.strip()
                if t:
                    out.append(f"**Pengguna:** {clip(t, 3000)}")
            elif isinstance(content, list):
                for b in content:
                    if not isinstance(b, dict):
                        continue
                    if b.get("type") == "text":
                        t = (b.get("text") or "").strip()
                        if t:
                            out.append(f"**Pengguna:** {clip(t, 3000)}")
                    elif b.get("type") == "tool_result":
                        if b.get("is_error"):
                            c = b.get("content")
                            if isinstance(c, list):
                                c = " ".join(
                                    (x.get("text") or "") for x in c if isinstance(x, dict)
                                )
                            c = (c or "").strip()
                            if c:
                                out.append(f"- Galat alat: {clip(c, 300)}")
        elif typ == "assistant":
            if isinstance(content, list):
                for b in content:
                    if not isinstance(b, dict):
                        continue
                    bt = b.get("type")
                    if bt == "text":
                        t = (b.get("text") or "").strip()
                        if t:
                            out.append(f"**Claude:** {clip(t, 3000)}")
                    elif bt == "tool_use":
                        out.append(summarize_tool(b.get("name", ""), b.get("input")))
    return "\n".join(out)


def chunk_text(text):
    chunks = []
    cur = []
    size = 0
    for line in text.splitlines():
        if len(line) > CHUNK_CHARS:
            line = line[:CHUNK_CHARS]
        if cur and size + len(line) + 1 > CHUNK_CHARS:
            chunks.append("\n".join(cur))
            cur, size = [], 0
        cur.append(line)
        size += len(line) + 1
    if cur:
        chunks.append("\n".join(cur))
    return chunks


def main():
    try:
        payload = json.loads(sys.stdin.read() or "{}")
    except Exception:
        return
    transcript = payload.get("transcript_path") or ""
    session_id = payload.get("session_id") or ""
    cwd = payload.get("cwd") or ""
    if not transcript or not session_id:
        return
    try:
        size = os.path.getsize(transcript)
    except OSError:
        return

    offsets = {}
    try:
        with open(OFFSETS_FILE, encoding="utf-8") as f:
            offsets = json.load(f)
            if not isinstance(offsets, dict):
                offsets = {}
    except Exception:
        offsets = {}
    off = offsets.get(session_id, 0)
    if not isinstance(off, int) or off < 0 or off > size:
        off = 0

    lines = []
    try:
        with open(transcript, "rb") as f:
            f.seek(off)
            data = f.read().decode("utf-8", errors="replace")
        lines = data.splitlines()
    except OSError:
        return

    token = get_token()
    if token:
        flush_pending(token)

    text = build_text(lines).strip()
    if text and token:
        chunks = chunk_text(text)
        for i, ch in enumerate(chunks):
            req = {
                "source": "terminal", "actor": "Claude Code",
                "session": session_id, "cwd": cwd, "time": int(time.time()),
                "text": ch,
            }
            if not post_journal(req, token):
                add_pending(req)
    elif text:
        add_pending({
            "source": "terminal", "actor": "Claude Code",
            "session": session_id, "cwd": cwd, "time": int(time.time()),
            "text": text[:CHUNK_CHARS],
        })

    offsets[session_id] = size
    try:
        os.makedirs(STATE_DIR, exist_ok=True)
        tmp = OFFSETS_FILE + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(offsets, f)
        os.replace(tmp, OFFSETS_FILE)
    except OSError:
        pass


if __name__ == "__main__":
    try:
        main()
    except Exception:
        pass
    sys.exit(0)
