#!/bin/sh
# Copies this project's Claude Code session logs into agent-logs/ with paths,
# emails and account IDs removed, as the submission rules ask.
#
#   scripts/export-session-logs.sh ~/.claude/projects/<project-dir>
#
# Review the output before committing: the redaction is pattern-based.
set -eu
src=${1:?usage: export-session-logs.sh <claude project log directory>}
out=$(dirname "$0")/../agent-logs
mkdir -p "$out"
for f in "$src"/*.jsonl; do
  python3 - "$f" "$out/$(basename "$f")" "$HOME" "$(id -un)" <<'PY'
import json, re, sys
src, dst, home, user = sys.argv[1:5]
email = re.compile(r"[A-Za-z0-9._%+-]+@(?!anthropic\.com|users\.noreply\.github\.com|openai\.com)[A-Za-z0-9.-]+\.[A-Za-z]{2,}")
uuid = re.compile(r"\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b")

def clean(v):
    if isinstance(v, dict):
        if v.get("type") in ("image", "base64"):          # screenshots: large and may show the desktop
            return {"type": "image", "omitted": True}
        return {k: clean(x) for k, x in v.items()}
    if isinstance(v, list):
        return [clean(x) for x in v]
    if isinstance(v, str):
        v = v.replace(home, "~").replace("-" + home.strip("/").replace("/", "-"), "-HOME")
        v = re.sub(r"\b%s\b" % re.escape(user), "USER", v)
        return uuid.sub("ID", email.sub("EMAIL", v))
    return v

with open(src) as fin, open(dst, "w") as fout:
    for line in fin:
        if line.strip():
            fout.write(json.dumps(clean(json.loads(line)), ensure_ascii=False) + "\n")
PY
done
ls -la "$out"
