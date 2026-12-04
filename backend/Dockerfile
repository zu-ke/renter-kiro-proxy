# ── Stage 1: Build frontend ──────────────────────────────
FROM node:20-alpine AS frontend-builder
WORKDIR /frontend
COPY frontend/package*.json ./
RUN npm install --silent
COPY frontend/ .
RUN npm run build

# ── Stage 2: Build backend ───────────────────────────────
FROM golang:1.24-alpine AS backend-builder
WORKDIR /app
COPY backend/ ./
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o renter-kiro-proxy .

# ── Stage 3: Final image ─────────────────────────────────
FROM alpine:latest
RUN apk --no-cache add ca-certificates tzdata
WORKDIR /app
COPY --from=backend-builder /app/renter-kiro-proxy .
COPY --from=frontend-builder /frontend/dist ./static
RUN mkdir -p /app/data
EXPOSE 8080
CMD ["./renter-kiro-proxy"]
