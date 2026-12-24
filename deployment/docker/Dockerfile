# Econumo backend: one static Go binary serving the JSON API + SPA on a single port, SPA embedded via go:embed.
# Build context is the repo root:
#   docker build -f deployment/docker/Dockerfile -t ghcr.io/econumo/econumo:latest .
# DATABASE_URL comes from the environment (.env), not baked in. Mount a volume
# under /app/var to persist the sqlite db. Migrations run inside the binary on boot.

# Both build stages run natively on the build host ($BUILDPLATFORM) — the SPA
# output is platform-independent and Go cross-compiles — so a multi-arch build
# never runs the heavy toolchains under QEMU emulation.

# --- 1. Frontend build ---
FROM --platform=$BUILDPLATFORM node:26-alpine AS frontend
WORKDIR /build/web
RUN npm install -g pnpm@11
# pnpm-workspace.yaml carries allowBuilds; without it pnpm 11 fails the
# install on unapproved build scripts.
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
# web/src/app/i18n.ts imports ../../../locales/*.json (and web/src/lib/icons.ts
# ../../../icons/icons.json), so they must land one level above WORKDIR,
# mirroring the repo-root layout.
COPY locales/ /build/locales/
COPY icons/ /build/icons/
# `tsc -b` type-checks the app tests too, and they import docs/apps/econumo-app.js.
COPY docs/apps/ /build/docs/apps/
# Vite inlines ECONUMO_VERSION (`define` in vite.config.ts) as the UI version label.
# Pass --build-arg ECONUMO_VERSION=v1.2.3 to set it; defaults to "dev".
# ECONUMO_COMMIT is the source revision (the build has no .git to read it from).
ARG ECONUMO_VERSION=""
ARG ECONUMO_COMMIT=""
RUN ECONUMO_VERSION="${ECONUMO_VERSION:-dev}" ECONUMO_COMMIT="${ECONUMO_COMMIT}" pnpm run build

# --- 2. Go build (CGO off -> fully static binary) ---
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS gobuild
WORKDIR /src
# Module files first for layer-cached `go mod download`.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
# internal/infra/i18n imports github.com/econumo/econumo/locales, which lives
# at the module root alongside cmd/ and internal/; internal/onboarding imports
# the icons package and the prompts package the same way.
COPY locales/ ./locales/
COPY icons/ ./icons/
COPY prompts/ ./prompts/
# The built SPA is embedded into the binary (web/embed.go, go:embed): the
# image and the downloadable release binary share one code path, and the
# runtime stage no longer carries a separate /app/web.
COPY web/embed.go ./web/embed.go
COPY --from=frontend /build/web/dist ./web/dist
ARG TARGETOS TARGETARCH
ARG ECONUMO_VERSION=""
ARG ECONUMO_COMMIT=""
# "on" only from the release workflow: a self-built image sends no analytics.
ARG ECONUMO_ANALYTICS_BUILD=""
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X github.com/econumo/econumo/internal/version.Version=${ECONUMO_VERSION:-dev} -X github.com/econumo/econumo/internal/version.Commit=${ECONUMO_COMMIT} -X github.com/econumo/econumo/internal/version.Analytics=${ECONUMO_ANALYTICS_BUILD}" \
    -o /app/econumo ./cmd/econumo
# Pre-create runtime dirs owned by the non-root user (distroless can't mkdir on boot).
RUN mkdir -p /out/var/db

# --- 3. Runtime (distroless: no shell, minimal surface) ---
FROM gcr.io/distroless/static-debian12 AS prod
COPY --from=gobuild /app/econumo /app/econumo
# Runtime data dir (sqlite db); mount a volume here to persist.
COPY --from=gobuild --chown=nonroot:nonroot /out/var /app/var

ENV PORT=80

EXPOSE 80
WORKDIR /app
USER nonroot:nonroot

# `serve` is explicit: the binary prints usage when invoked with no command.
ENTRYPOINT ["/app/econumo", "serve"]
