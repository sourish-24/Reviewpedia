# Stage 1: Build static Go binary
FROM golang:alpine AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates git

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /server ./cmd/server

# Stage 2: Lightweight runner image (~25MB)
FROM alpine:latest

WORKDIR /app

RUN apk --no-cache add ca-certificates
RUN adduser -D -u 1000 appuser

COPY --from=builder /server /server

USER appuser

ENV PORT=3001
EXPOSE 3001

ENTRYPOINT ["/server"]
