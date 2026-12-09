FROM golang:1.24-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /linkding-to-opml main.go

FROM alpine:3.21

RUN apk add --no-cache ca-certificates && mkdir -p /data /out
COPY --from=builder /linkding-to-opml /usr/local/bin/linkding-to-opml

WORKDIR /data
ENV LINKDING_TO_OPML_CACHE_FILE_PATH=/data/linkding-to-opml.gob \
    LINKDING_TO_OPML_OUTPUT=/out/feeds.opml

ENTRYPOINT ["/usr/local/bin/linkding-to-opml"]
CMD ["export"]
