# syntax=docker/dockerfile:1

# ---- build stage -----------------------------------------------------------
# The Go version matches go.mod (go 1.23.0). The app has no third-party
# dependencies, so no `apk add` is needed.
FROM golang:1.23-alpine AS build

WORKDIR /src

# Cache module resolution separately from the source. There is no go.sum today
# (zero dependencies), but this keeps the layer correct if one is ever added.
COPY go.mod ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

# Static binary: the final image has no libc or shell. -trimpath and -s -w keep
# the binary (and therefore the image) small; -buildvcs=false keeps the build
# reproducible when the build context has no .git directory.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -buildvcs=false \
    -ldflags="-s -w" \
    -o /out/server \
    ./cmd/server

# ---- runtime stage ---------------------------------------------------------
# distroless/static is ~2 MB, runs as nonroot (uid 65532), and includes the CA
# certificates (Garmin over HTTPS) and tzdata (TZ) that the server needs. It has
# no shell, package manager, or other unnecessary binaries. Its /tmp is
# world-writable (1777), which is where the best-effort token cache lives.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/server /server

# Non-secret defaults. Never put GARMIN_PERSONAL_API_KEY here — on Fly.io it is
# a secret: `fly secrets set GARMIN_PERSONAL_API_KEY=...`.
ENV PORT=8080 \
    GARMIN_TOKEN_FILE=/tmp/garmin-token.json

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/server"]
