FROM golang:1.25-alpine AS builder
ARG GOPROXY=https://proxy.golang.org,direct
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -o /qiuqiu-backend ./cmd/server
RUN CGO_ENABLED=0 go build -o /privacyctl ./cmd/privacyctl

FROM ghcr.io/cirruslabs/flutter:stable@sha256:46691e311715845de03a3ba4753a475476936805b29431b1f00f1816981033f8 AS client-builder
ARG PUB_HOSTED_URL=https://pub.dev
ARG FLUTTER_STORAGE_BASE_URL=https://storage.googleapis.com
USER root
WORKDIR /app/client
COPY client/pubspec.yaml client/pubspec.lock ./
RUN flutter pub get
COPY client/ ./
RUN flutter build web --release

FROM node:24-alpine AS console-builder
WORKDIR /app/console
COPY console/package.json console/package-lock.json ./
RUN npm ci
COPY console/ ./
RUN npm run build

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
WORKDIR /app/backend
COPY --from=builder /qiuqiu-backend /qiuqiu-backend
COPY --from=builder /privacyctl /privacyctl
COPY backend/migrations ./migrations
COPY backend/knowledge ./knowledge
COPY --from=console-builder /app/console/dist ./console/dist
COPY client/assets/live2d /app/client/assets/live2d
COPY --from=client-builder /app/client/build/web /app/client/build/web
RUN mkdir -p /app/deletion-registry
ENV QIUQIU_WEB_DIR=/app/client/build/web
ENV QIUQIU_CONSOLE_DIR=/app/backend/console/dist
ENV KNOWLEDGE_DIR=/app/backend/knowledge
ENV QIUQIU_DELETION_REGISTRY_DIR=/app/deletion-registry
EXPOSE 8080
CMD ["/qiuqiu-backend"]
