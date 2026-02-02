# Build stage
FROM golang:1.25-alpine AS builder

WORKDIR /app

# Copy go mod files and allow toolchain download
COPY go.mod go.sum ./
ENV GOTOOLCHAIN=auto
RUN go mod download

# Copy source code
COPY . .

# Build the API binary
RUN CGO_ENABLED=0 GOOS=linux go build -o /api ./cmd/api

# Runtime stage
FROM alpine:3.21

RUN apk --no-cache add ca-certificates postgresql-client

COPY --from=builder /api /api

# Copy migrations and entrypoint
COPY internal/gateways/pg/migrations /migrations
COPY oats-tests/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

# Default environment variables for OTEL
ENV OTEL_ENABLED=true
ENV OTEL_SERVICE_NAME=memed-api
ENV OTEL_EXPORTER_OTLP_ENDPOINT=lgtm:4318

EXPOSE 8080

ENTRYPOINT ["/entrypoint.sh"]
