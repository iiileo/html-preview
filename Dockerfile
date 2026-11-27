FROM golang:1.22-alpine AS builder

WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY web ./web
COPY skills ./skills
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/html-preview .

FROM alpine:3.20

RUN apk add --no-cache ca-certificates wget \
 && adduser -D -H -u 1000 app

WORKDIR /app
COPY --from=builder /out/html-preview /app/html-preview

RUN mkdir -p /app/data && chown -R app:app /app

USER app
EXPOSE 8080

ENV PORT=8080 \
    STORAGE_DIR=/app/data

CMD ["/app/html-preview"]
