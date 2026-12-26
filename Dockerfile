# syntax=docker/dockerfile:1
FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
RUN GOMEMLIMIT=2GiB CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/postbot ./cmd/postbot

FROM python:3.12-slim-bookworm AS handlers
WORKDIR /build
COPY runtime ./runtime
ADD https://github.com/Post-Bot-Lexi/PostBot.py.git#ced7ee0a2bfadaebf7dff3c5be0f0684f97f5e25 /reference/
RUN python runtime/prepare.py /reference /app && pip install --no-cache-dir --prefix=/install -r /app/requirements.txt tzdata

FROM python:3.12-slim-bookworm
WORKDIR /app
COPY --from=handlers /install /usr/local
COPY --from=handlers /app /app
COPY --from=build /out/postbot /usr/local/bin/postbot
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/postbot"]
CMD ["serve-features"]
