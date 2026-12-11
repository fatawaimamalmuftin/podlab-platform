# Build the React frontend as a same-origin single-page application.
FROM node:26-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS frontend-build
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend/ ./
ENV VITE_API_BASE_URL=same-origin
RUN npm run build

# Build both Go processes once; the final stage serves the api target by default; the worker target is built separately.
FROM golang:1.27.5-alpine3.25@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS backend-build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/podlab-api ./cmd/api
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/podlab-worker ./cmd/worker

# Worker uses the restricted runtime DB role and deterministic FakeRuntime.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS worker
WORKDIR /app
COPY --from=backend-build /out/podlab-worker /app/podlab-worker
USER nonroot:nonroot
ENTRYPOINT ["/app/podlab-worker"]

# API image serves the Vite build and the REST API on the same origin.
# This is the default target when a builder does not specify one.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS api
WORKDIR /app
COPY --from=backend-build /out/podlab-api /app/podlab-api
COPY --from=frontend-build /src/frontend/dist /app/frontend/dist
ENV GIN_MODE=release
ENV PODLAB_STATIC_DIR=/app/frontend/dist
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/podlab-api"]
