# syntax=docker/dockerfile:1
# Two images: "app" (migrate, api, worker) and "analyzer" (isolated parsing).

FROM node:26.15.1-trixie-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.5-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY migrations/ migrations/
# A static binary, so it runs in an image that contains nothing else.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/repomind ./cmd/repomind
# New volumes copy the owner of the directory they are mounted on.
RUN mkdir -p /out/run/repomind /out/downloads

FROM scratch AS app
COPY --from=build /out/repomind /app/repomind
COPY --from=web /src/web/dist /app/web
COPY --from=build --chown=10001:10001 /out/run/repomind /run/repomind
COPY --from=build --chown=10001:10001 /out/downloads /downloads
# To check that the other side of a connection really is GitHub.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
ENV REPOMIND_WEB_DIR=/app/web REPOMIND_DOWNLOAD_DIR=/downloads
USER 10001:10001
ENTRYPOINT ["/app/repomind"]
CMD ["serve"]

FROM python:3.14.11-slim-trixie AS analyzer
COPY --from=build /out/repomind /app/repomind
COPY --from=build --chown=10001:10001 /out/run/repomind /run/repomind
USER 10001:10001
ENTRYPOINT ["/app/repomind"]
CMD ["analyzer"]
