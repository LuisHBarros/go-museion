FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --ignore-scripts
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder
WORKDIR /app
ARG TARGETOS TARGETARCH

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /web/dist ./web/dist
ARG VERSION=dev COMMIT= DATE=
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$DATE" -o /app/server .
RUN mkdir /data

# Only the server, for the binaries of a release, so they come from the same build as the
# image: docker build --target binary --output type=local,dest=dist .
FROM scratch AS binary
COPY --from=builder /app/server /museion

# Last, so it is what a build without --target makes.
FROM gcr.io/distroless/static:nonroot
COPY --from=builder /app/server /server
# Owned by the user below: a new volume gets the owner of the folder it covers.
COPY --from=builder --chown=nonroot:nonroot /data /data
# A relative DB_NAME, as in .env.example, is then in the volume too.
WORKDIR /data
ENV PORT=8000 DATA_DIR=/data DB_DRIVER=sqlite DB_NAME=/data/museion.db
VOLUME /data
EXPOSE 8000
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/server", "healthcheck"]
ENTRYPOINT ["/server"]
ARG VERSION=dev COMMIT= DATE=
LABEL org.opencontainers.image.title="go-museion" \
      org.opencontainers.image.description="Self-hosted library server for e-books and comics" \
      org.opencontainers.image.source="https://github.com/LuisHBarros/go-museion" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$COMMIT" \
      org.opencontainers.image.created="$DATE"
