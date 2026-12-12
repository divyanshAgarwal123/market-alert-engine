FROM --platform=$BUILDPLATFORM golang:1.26.2-bookworm AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY app app
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /marketalerts ./cmd/marketalerts && mkdir /writable

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /marketalerts /marketalerts
COPY --chown=65532:65532 --from=build /writable /data
ENV HOST=0.0.0.0 PORT=8080 ALERTS_DB=/data/alerts.db
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/marketalerts"]
