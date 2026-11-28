ARG GO_VERSION=1.27.4
FROM golang:${GO_VERSION}-alpine3.24 AS build
ARG SERVICE
ARG SERVICE_PORT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY services ./services
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/service ./services/${SERVICE}/cmd/${SERVICE}

FROM alpine:3.22.2
ARG SERVICE_PORT
ENV SERVICE_PORT=${SERVICE_PORT}
RUN addgroup -S app && adduser -S -G app app
COPY --from=build /out/service /usr/local/bin/service
USER app
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=5 CMD wget -q -O /dev/null http://127.0.0.1:${SERVICE_PORT}/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/service"]
