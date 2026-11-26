#!/usr/bin/env bash
# Fail when production Go inserts into org-scoped RLS tables omit org_id.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
python3 - <<'PY'
import re, subprocess, os, sys
raw = subprocess.check_output(
    ["rg", "-o", r"create policy org_isolation on flutics\.[a-z_]+", "internal/db/migrations"],
    text=True,
)
tables = {ln.split("flutics.")[-1] for ln in raw.strip().splitlines() if ln}
violations = []
for root in [
    "internal/core",
    "internal/storage",
    "internal/server",
    "internal/vault",
    "internal/bootstrap",
    "internal/rbac",
    "internal/cell",
]:
    for dirpath, _, files in os.walk(root):
        for f in files:
            if not f.endswith(".go") or f.endswith("_test.go"):
                continue
            p = os.path.join(dirpath, f)
            body = open(p).read()
            for m in re.finditer(r"`insert into flutics\.(\w+)[^`]*`", body, re.I | re.S):
                sql, tbl = m.group(0), m.group(1).lower()
                if tbl not in tables:
                    continue
                if "org_id" in sql.lower():
                    continue
                line = body[: m.start()].count("\n") + 1
                violations.append(f"{p}:{line}: {tbl}")
if violations:
    print("\n".join(violations))
    sys.exit(1)
PY