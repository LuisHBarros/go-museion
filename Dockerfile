FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
WORKDIR /app
ARG TARGETOS TARGETARCH

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /app/server .
RUN mkdir /data

FROM gcr.io/distroless/static:nonroot
COPY --from=builder /app/server /server
# Owned by the user below: a new volume gets the owner of the folder it covers.
COPY --from=builder --chown=nonroot:nonroot /data /data
ENV DATA_DIR=/data
VOLUME /data
EXPOSE 8000
USER nonroot:nonroot
ENTRYPOINT ["/server"]