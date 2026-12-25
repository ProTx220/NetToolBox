# NetToolBox server: the same binary as the desktop app, running `nettoolbox serve`.
#   docker build -t nettoolbox .
#   docker compose up -d        (see compose.yaml)

FROM node:24-alpine AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui/ ./
RUN mkdir -p ../internal/webui && npm run build

FROM golang:1.27-alpine AS go
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/ third_party/
RUN go mod download
COPY licenses.go LICENSE THIRD_PARTY_LICENSES.txt ./
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=ui /src/internal/webui/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/nettoolbox ./cmd/nettoolbox \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=go /out/nettoolbox /usr/local/bin/nettoolbox
COPY --from=go --chown=nonroot:nonroot /out/data /data
COPY LICENSE THIRD_PARTY_LICENSES.txt /usr/share/licenses/nettoolbox/
ENV NTB_LISTEN=:8080 NTB_DATA=/data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/usr/local/bin/nettoolbox", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/nettoolbox"]
CMD ["serve"]
