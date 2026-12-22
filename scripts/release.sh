#!/usr/bin/env bash
set -euo pipefail

# HostLens release helper:
# Runs tests & frontend build check, bumps SemVer from latest Git tag (baseline 0.4.0),
# creates an annotated Git tag vX.Y.Z, and pushes to origin to trigger GitHub Actions Release.

BASELINE_VERSION="0.4.0"
BUMP_OR_VERSION=""
DRY_RUN=0
NO_PUSH=0
SKIP_TESTS=0
ALLOW_BRANCH=0

usage() {
  cat <<'EOF'
Usage: ./scripts/release.sh [patch|minor|major|vX.Y.Z] [options]

Options:
  --dry-run       Show what would be done without creating or pushing tags
  --no-push       Create the git tag locally without pushing to origin
  --skip-tests    Skip `go test ./...` and frontend build validation
  --allow-branch  Allow releasing from a branch other than main
  -h, --help      Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run) DRY_RUN=1; shift ;;
    --no-push) NO_PUSH=1; shift ;;
    --skip-tests) SKIP_TESTS=1; shift ;;
    --allow-branch) ALLOW_BRANCH=1; shift ;;
    -h|--help) usage; exit 0 ;;
    -*) echo "Unknown option: $1" >&2; usage; exit 1 ;;
    *)
      if [[ -z "$BUMP_OR_VERSION" ]]; then
        BUMP_OR_VERSION="$1"
      else
        echo "Unexpected argument: $1" >&2
        usage
        exit 1
      fi
      shift
      ;;
  esac
done

BUMP_OR_VERSION="${BUMP_OR_VERSION:-patch}"

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

BRANCH="$(git rev-parse --abbrev-ref HEAD)"
if [[ "$ALLOW_BRANCH" -eq 0 && "$BRANCH" != "main" ]]; then
  echo "Error: current branch is '$BRANCH' (expected 'main'). Use --allow-branch to override." >&2
  exit 1
fi

if [[ -n "$(git status --porcelain)" ]]; then
  echo "Error: working tree is not clean. Commit or stash changes before releasing." >&2
  git status -sb >&2
  exit 1
fi

# Best-effort fetch of remote tags so version calculation is accurate
git fetch --tags origin >/dev/null 2>&1 || true

LATEST_TAG="$(git tag -l 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname | head -n 1 || true)"
if [[ -n "$LATEST_TAG" ]]; then
  CURRENT_VER="${LATEST_TAG#v}"
else
  CURRENT_VER="$BASELINE_VERSION"
fi

IFS='.' read -r MAJOR MINOR PATCH <<< "$CURRENT_VER"

case "$BUMP_OR_VERSION" in
  patch)
    NEXT_VER="${MAJOR}.${MINOR}.$((PATCH + 1))"
    ;;
  minor)
    NEXT_VER="${MAJOR}.$((MINOR + 1)).0"
    ;;
  major)
    NEXT_VER="$((MAJOR + 1)).0.0"
    ;;
  *)
    CLEAN="${BUMP_OR_VERSION#v}"
    if [[ ! "$CLEAN" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      echo "Error: invalid version or bump '$BUMP_OR_VERSION' (expected patch|minor|major|vX.Y.Z)" >&2
      exit 1
    fi
    NEXT_VER="$CLEAN"
    ;;
esac

NEXT_TAG="v${NEXT_VER}"
if git rev-parse -q --verify "refs/tags/${NEXT_TAG}" >/dev/null; then
  echo "Error: tag '${NEXT_TAG}' already exists." >&2
  exit 1
fi

echo "==> HostLens Release"
echo "    Branch:          ${BRANCH}"
echo "    Current version: ${LATEST_TAG:-"(none, baseline v${BASELINE_VERSION})"}"
echo "    Next version:    ${NEXT_TAG}"
echo "    HEAD commit:     $(git rev-parse --short HEAD) ($(git log -1 --pretty=%s))"

if [[ "$SKIP_TESTS" -eq 0 ]]; then
  echo "==> Running backend tests (go test ./...)..."
  go test ./...
  echo "==> Verifying frontend build (web && pnpm build)..."
  (cd web && pnpm build)
  # vite build clears internal/server/dist/, restore tracked .gitkeep if present
  git checkout -- internal/server/dist/.gitkeep >/dev/null 2>&1 || true
  if [[ -n "$(git status --porcelain)" ]]; then
    echo "Error: build modified tracked files. Please inspect git status." >&2
    git status -sb >&2
    exit 1
  fi
fi

if [[ "$DRY_RUN" -eq 1 ]]; then
  echo "==> [dry-run] Would create annotated tag '${NEXT_TAG}' and push to origin."
  exit 0
fi

echo "==> Creating annotated tag ${NEXT_TAG}..."
git tag -a "$NEXT_TAG" -m "Release ${NEXT_TAG}"

if [[ "$NO_PUSH" -eq 1 ]]; then
  echo "==> Created local tag ${NEXT_TAG} (--no-push set)."
  echo "    Push manually when ready: git push origin ${BRANCH} ${NEXT_TAG}"
  exit 0
fi

echo "==> Pushing ${BRANCH} and ${NEXT_TAG} to origin..."
git push origin "$BRANCH"
git push origin "$NEXT_TAG"

echo "==> Done! GitHub Actions will now build and publish Release ${NEXT_TAG}."
