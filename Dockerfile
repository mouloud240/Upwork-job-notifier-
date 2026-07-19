# Stage 1: Build
FROM golang:1.22-alpine AS builder

RUN apk add --no-cache gcc musl-dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w" \
    -o /bin/upwork-tracker \
    ./cmd/upwork-tracker

# Stage 2: Runtime
FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /bin/upwork-tracker /upwork-tracker

ENV CONFIG_PATH=/etc/upwork-tracker/config.yaml

ENTRYPOINT ["/upwork-tracker"]
