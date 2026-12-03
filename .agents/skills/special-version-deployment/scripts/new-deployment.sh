#!/usr/bin/env bash
# Create (or refresh) a school deployment worktree from a development branch,
# apply the branding profile, verify the build, and produce the container image.
#
# Usage:
#   scripts/new-deployment.sh [--base <ref>] [--profile <file>] [--worktree <dir>]
#                             [--branch <name>] [--image <name:tag>] [--force]
#                             [--skip-verify] [--skip-image] [--no-commit]
#
# The script is intentionally linear: any failing step aborts the run so a
# broken deployment is never published as an image.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../../.." && pwd)"

# Normalize a path to a form every tool understands (drive-letter + forward
# slashes on Git Bash, plain POSIX elsewhere). Node, git and the docker CLI
# all reject MSYS-style "/c/..." paths.
to_native() {
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -m "$1"
  else
    printf '%s' "$1"
  fi
}

BASE_REF=""
PROFILE=""
WORKTREE=""
BRANCH=""
IMAGE=""
FORCE="false"
SKIP_VERIFY="false"
SKIP_IMAGE="false"
DO_COMMIT="true"

while [ $# -gt 0 ]; do
  case "$1" in
    --base) BASE_REF="$2"; shift 2 ;;
    --profile) PROFILE="$2"; shift 2 ;;
    --worktree) WORKTREE="$2"; shift 2 ;;
    --branch) BRANCH="$2"; shift 2 ;;
    --image) IMAGE="$2"; shift 2 ;;
    --force) FORCE="true"; shift ;;
    --skip-verify) SKIP_VERIFY="true"; shift ;;
    --skip-image) SKIP_IMAGE="true"; shift ;;
    --no-commit) DO_COMMIT="false"; shift ;;
    -h|--help) sed -n '2,12p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

[ -n "$PROFILE" ] || PROFILE="$SCRIPT_DIR/../profiles/special-version-deployment-example.json"
PROFILE="$(cd "$(dirname "$PROFILE")" && pwd)/$(basename "$PROFILE")"
[ -f "$PROFILE" ] || { echo "profile not found: $PROFILE" >&2; exit 2; }

SCRIPT_DIR="$(to_native "$SCRIPT_DIR")"
REPO_ROOT="$(to_native "$REPO_ROOT")"
PROFILE="$(to_native "$PROFILE")"

PROFILE_ID="$(node -e "process.stdout.write(JSON.parse(require('fs').readFileSync(process.argv[1],'utf8')).id ?? 'custom')" "$PROFILE")"

if [ -z "$BASE_REF" ]; then
  BASE_REF="$(git -C "$REPO_ROOT" rev-parse --abbrev-ref HEAD)"
fi
if [ -z "$WORKTREE" ]; then
  WORKTREE="$(to_native "$(cd "$REPO_ROOT/.." && pwd)/new-api-$PROFILE_ID")"
fi
[ -z "$BRANCH" ] && BRANCH="deploy/$PROFILE_ID"
[ -z "$IMAGE" ] && IMAGE="new-api-$PROFILE_ID:latest"

step() { printf '\n\033[1m==> %s\033[0m\n' "$1"; }
info() { printf '    %s\n' "$1"; }

step "Deployment context"
info "repo root      : $REPO_ROOT"
info "base ref       : $BASE_REF"
info "profile        : $PROFILE"
info "worktree       : $WORKTREE"
info "branch         : $BRANCH"
info "image          : $IMAGE"

step "Preparing worktree"
if [ -e "$WORKTREE/.git" ]; then
  if [ "$FORCE" != "true" ]; then
    echo "worktree already exists: $WORKTREE" >&2
    echo "rerun with --force to reset it to $BASE_REF (discards local changes)" >&2
    exit 1
  fi
  info "resetting existing worktree to $BASE_REF"
  git -C "$WORKTREE" reset --hard "$BASE_REF"
  git -C "$WORKTREE" clean -fd
else
  if git -C "$REPO_ROOT" show-ref --verify --quiet "refs/heads/$BRANCH"; then
    info "branch $BRANCH exists, reusing it"
    git -C "$REPO_ROOT" worktree add --force "$WORKTREE" "$BRANCH"
    git -C "$WORKTREE" reset --hard "$BASE_REF"
    git -C "$WORKTREE" clean -fd
  else
    git -C "$REPO_ROOT" worktree add -b "$BRANCH" "$WORKTREE" "$BASE_REF"
  fi
fi
info "worktree ready at $(git -C "$WORKTREE" rev-parse --short HEAD)"

step "Applying branding"
node "$SCRIPT_DIR/apply-branding.mjs" --target "$WORKTREE" --profile "$PROFILE"

if [ "$SKIP_VERIFY" != "true" ]; then
  step "Building web bundle"
  (cd "$WORKTREE/web" && bun install --frozen-lockfile && bun run build)

  step "Building Go binary"
  (cd "$WORKTREE" && GOWORK=off go build -o "$WORKTREE/new-api-verify" .)
  rm -f "$WORKTREE/new-api-verify"
  info "go build ok"
fi

if [ "$DO_COMMIT" = "true" ]; then
  step "Committing deployment branch"
  git -C "$WORKTREE" add -A
  if git -C "$WORKTREE" diff --cached --quiet; then
    info "nothing to commit"
  else
    git -C "$WORKTREE" commit -q -m "chore(deploy): 定制为 $PROFILE_ID 部署版本"
    info "committed $(git -C "$WORKTREE" rev-parse --short HEAD)"
  fi
fi

if [ "$SKIP_IMAGE" != "true" ]; then
  step "Building container image"
# docker 内访问不到 proxy.golang.org 时（国内网络），透传 host 的 GOPROXY；
  # 未配置则回退 goproxy.cn。Dockerfile 已声明 ARG GOPROXY。
  BUILD_PROXY="$(go env GOPROXY 2>/dev/null || true)"
  [ -n "$BUILD_PROXY" ] || BUILD_PROXY="https://goproxy.cn,https://proxy.golang.org,direct"
  docker build --build-arg GOPROXY="$BUILD_PROXY" -t "$IMAGE" "$WORKTREE"
  info "image ready: $IMAGE"
fi

step "Done"
info "worktree : $WORKTREE (branch $BRANCH)"
info "image    : $IMAGE"
info "next     : docker run --rm -p 3000:3000 -v \$(pwd)/data:/data $IMAGE"
