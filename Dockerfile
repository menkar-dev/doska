# Статический бинарь в distroless, как menkar-web: в рантайме ни libc, ни shell.
# Версия Go — здесь и в go.mod (toolchain); как обновлять — docs/setup.ru.md, «Обновление Go и образов».
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
# Зависимости отдельным слоем: go.mod/go.sum меняются редко, исходники — часто.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -tags prod -trimpath -ldflags="-s -w" -o /doska ./cmd/doska \
 && mkdir -p /data

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /doska /doska
# Каталог базы принадлежит nonroot: новый именованный том берёт владельца отсюда.
COPY --from=build --chown=65532:65532 /data /data
# Время в журнале и в именах снимков — местное владельца; compose может переопределить.
ENV TZ=Asia/Almaty
USER nonroot:nonroot
EXPOSE 8080
VOLUME /data
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/doska", "-health"]
ENTRYPOINT ["/doska"]
