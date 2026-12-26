# syntax=docker/dockerfile:1
FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
RUN GOMAXPROCS=2 GOMEMLIMIT=1550MiB CGO_ENABLED=0 go build -p=1 -gcflags="github.com/gotd/td/tg=-N -l" -trimpath -ldflags="-s -w" -o /out/postbot ./cmd/postbot

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=build /out/postbot /usr/local/bin/postbot
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/postbot"]
