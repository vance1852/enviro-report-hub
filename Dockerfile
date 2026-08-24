FROM --platform=$BUILDPLATFORM golang:1.26 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY . .
RUN mkdir -p /out/data && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/enviro-report-hub ./cmd/server

FROM scratch
WORKDIR /app
COPY --from=build --chown=65532:65532 /out/enviro-report-hub /app/enviro-report-hub
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
EXPOSE 8080
ENV ENVIRO_ADDR=:8080 ENVIRO_DATABASE_PATH=/data/enviro.db
VOLUME ["/data"]
ENTRYPOINT ["/app/enviro-report-hub"]
