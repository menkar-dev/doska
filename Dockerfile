# Статический бинарь в distroless: в рантайме ни libc, ни shell.
# Версия Go — здесь и в go.mod (toolchain); как обновлять — docs/setup.ru.md, «Обновление Go и образов».
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
# Зависимости отдельным слоем: go.mod/go.sum меняются редко, исходники — часто.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG TARGETOS TARGETARCH
# empty: the binary tells its version itself (internal/view/version.go)
ARG VERSION
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags prod -trimpath -ldflags="-s -w -X github.com/menkar-dev/doska/internal/view.stamped=$VERSION" -o /doska ./cmd/doska \
 && mkdir -p /data /volumes/secrets/owner /volumes/secrets/app /volumes/tools \
 && chmod 750 /volumes/secrets/owner /volumes/secrets/app

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /doska /doska
# Каталог данных принадлежит nonroot: новый именованный том берёт uid и gid отсюда.
COPY --from=build --chown=65532:65532 /data /data
# The volumes of the compose service `secrets` (-prepare) take owner and mode from here; group 0 reads the passwords.
COPY --from=build --chown=65532:0 /volumes/secrets /secrets
COPY --from=build --chown=65532:0 /volumes/tools /tools
COPY scripts/pg-backup.sh scripts/pg-second.sh /
# Зона времени в журнале; compose может переопределить.
ENV TZ=UTC
USER nonroot:nonroot
EXPOSE 8080
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/doska", "-health"]
ENTRYPOINT ["/doska"]
# last: they change with every commit
ARG VERSION REVISION
LABEL org.opencontainers.image.version="$VERSION" org.opencontainers.image.revision="$REVISION" \
      org.opencontainers.image.licenses="AGPL-3.0-only" org.opencontainers.image.source="https://github.com/menkar-dev/doska"
