#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(git rev-parse --show-toplevel 2>/dev/null || (cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd))"
cd "$ROOT_DIR"

FAIL=0

report_fail() {
  echo "[privacy-lint] FAIL: $1" >&2
  FAIL=1
}

# 1. Verify git commit author/committer email hygiene (prevent corporate email leaks)
LOCAL_DENYLIST="${VIBEFUEL_PRIVACY_DENYLIST:-$HOME/.config/vibefuel/privacy-denylist.local}"
if git rev-parse --git-dir >/dev/null 2>&1; then
  CFG_EMAIL="$(git config user.email || true)"
  if [[ -n "$CFG_EMAIL" ]] && [[ ! "$CFG_EMAIL" =~ @(users\.noreply\.github\.com|vibefuel\.(app|dev)|example\.com|gmail\.com)$ ]]; then
    report_fail "git config user.email ($CFG_EMAIL) is not an approved public/personal address"
  fi
  if [[ -n "$CFG_EMAIL" ]] && [[ -f "$LOCAL_DENYLIST" ]] && printf '%s\n' "$CFG_EMAIL" | grep -qEf "$LOCAL_DENYLIST"; then
    report_fail "git config user.email ($CFG_EMAIL) matched local privacy denylist"
  fi

  if git rev-parse --verify HEAD >/dev/null 2>&1; then
    BAD_COMMITS="$(git log --format='%h %ae %ce' | grep -Ev '@(users\.noreply\.github\.com|vibefuel\.(app|dev)|example\.com|gmail\.com)( |$)' || true)"
    if [[ -n "$BAD_COMMITS" ]]; then
      report_fail "commit history contains non-public/corporate email addresses:\n$BAD_COMMITS"
    fi
    if [[ -f "$LOCAL_DENYLIST" ]]; then
      DENY_COMMITS="$(git log --format='%h %an %ae %cn %ce' | grep -Ef "$LOCAL_DENYLIST" || true)"
      if [[ -n "$DENY_COMMITS" ]]; then
        report_fail "commit history metadata matched local privacy denylist:\n$DENY_COMMITS"
      fi
    fi
  fi
fi

# Collect tracked + untracked non-ignored text files (compatible with macOS Bash 3.2 & Linux Bash 5+)
FILES=()
while IFS= read -r line; do
  [[ -n "$line" ]] && FILES+=("$line")
done < <(
  find . -type f \
    -not -path './.git/*' \
    -not -path './bin/*' \
    -not -path './dist/*' \
    -not -name '*.png' \
    -not -name '*.icns' \
    -not -name '*.ico'
)

if [[ ${#FILES[@]} -eq 0 ]]; then
  echo "[privacy-lint] No files to scan."
  exit 0
fi

# 2. Hardcoded host/user filesystem paths (allow scripts/privacy-lint.sh itself to declare patterns)
SCAN_FILES=()
for f in "${FILES[@]}"; do
  if [[ "$f" != "./scripts/privacy-lint.sh" ]]; then
    SCAN_FILES+=("$f")
  fi
done

if [[ ${#SCAN_FILES[@]} -gt 0 ]]; then
  PATH_HITS="$(grep -nHI -E '(/root/|/data/(cache|quota)|/usr/local/go1\.[0-9]+|/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/)' "${SCAN_FILES[@]}" | grep -Ev '(/Users/(alice|you|demo)/|/home/(alice|you|demo)/)' || true)"
  if [[ -n "$PATH_HITS" ]]; then
    report_fail "hardcoded host/user paths detected:\n$PATH_HITS"
  fi

  # 3. Secret / API token prefixes
  SECRET_HITS="$(grep -nHI -E '(sk-ant-[A-Za-z0-9_-]{8,}|sk-proj-[A-Za-z0-9_-]{8,}|ghp_[A-Za-z0-9]{16,}|glpat-[A-Za-z0-9_-]{12,}|[a-z]{2,6}_pat_[A-Za-z0-9_-]{6,})' "${SCAN_FILES[@]}" || true)"
  if [[ -n "$SECRET_HITS" ]]; then
    report_fail "potential API token or secret detected:\n$SECRET_HITS"
  fi

  # 4. Non-example email literals
  EMAIL_HITS="$(grep -nHI -Eo '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}' "${SCAN_FILES[@]}" | grep -Ev '@(example\.(com|org)|users\.noreply\.github\.com|vibefuel\.(app|dev)|localhost)' || true)"
  if [[ -n "$EMAIL_HITS" ]]; then
    report_fail "non-placeholder email literal detected:\n$EMAIL_HITS"
  fi

  # 5. Unreleased / internal model codename patterns
  MODEL_HITS="$(grep -nHI -E '(gemini-4-(carbon|neon|hydrogen)|gpt-6\.[0-9]+-(sol|astra)|claude-(opus|sonnet)-5\.5|[a-z0-9-]+-ioa\b)' "${SCAN_FILES[@]}" || true)"
  if [[ -n "$MODEL_HITS" ]]; then
    report_fail "non-public/internal model codename detected:\n$MODEL_HITS"
  fi

  # 6. Optional machine-local denylist (never committed to public git)
  LOCAL_DENYLIST="${VIBEFUEL_PRIVACY_DENYLIST:-$HOME/.config/vibefuel/privacy-denylist.local}"
  if [[ -f "$LOCAL_DENYLIST" ]]; then
    LOCAL_HITS="$(grep -nHI -Ef "$LOCAL_DENYLIST" "${SCAN_FILES[@]}" || true)"
    if [[ -n "$LOCAL_HITS" ]]; then
      report_fail "matched local privacy denylist ($LOCAL_DENYLIST):\n$LOCAL_HITS"
    fi
  fi
fi

if [[ "$FAIL" -ne 0 ]]; then
  exit 1
fi

echo "[privacy-lint] PASS (${#SCAN_FILES[@]} files verified clean)"
