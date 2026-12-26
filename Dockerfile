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

FROM node:26.15.1-trixie-slim AS javascript
WORKDIR /out/javascript
COPY analyzers/javascript/ ./
# The lock file fixes the exact packages, and no install script runs.
RUN npm ci --ignore-scripts --no-audit --no-fund

FROM maven:3.10.3-eclipse-temurin-21 AS java
WORKDIR /src/java
COPY analyzers/java/pom.xml ./
RUN mvn -B -q dependency:copy-dependencies -DincludeScope=runtime -DoutputDirectory=/out/java/lib
# Only the runtime is kept, without compiler and tools.
RUN jlink --add-modules java.se,jdk.unsupported,jdk.zipfs --strip-debug --no-header-files --no-man-pages --compress zip-6 --output /out/java/runtime
COPY analyzers/java/src/ src/
RUN javac -d /tmp/classes -cp '/out/java/lib/*' src/*.java && jar cf /out/java/lib/analyzer.jar -C /tmp/classes .

FROM python:3.14.11-slim-trixie AS analyzer
# Libraries that the programs below need to start.
RUN apt-get update && apt-get install -y --no-install-recommends libatomic1 && rm -rf /var/lib/apt/lists/*
COPY --from=javascript /usr/local/bin/node /usr/local/bin/node
COPY --from=javascript /out/javascript /app/analyzers/javascript
COPY --from=java /out/java /app/analyzers/java
COPY --from=build /out/repomind /app/repomind
COPY --from=build --chown=10001:10001 /out/run/repomind /run/repomind
USER 10001:10001
ENTRYPOINT ["/app/repomind"]
CMD ["analyzer"]
