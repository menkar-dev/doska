# Статический бинарь в distroless, как menkar-web: в рантайме ни libc, ни shell.
FROM golang:1.25-alpine AS build
WORKDIR /src
# Зависимости отдельным слоем: go.mod/go.sum меняются редко, исходники — часто.
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -tags prod -trimpath -ldflags="-s -w" -o /doska ./cmd/doska \
 && mkdir -p /data

FROM gcr.io/distroless/static-debian12:nonroot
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
