FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/tank-sensor-endpoint .

FROM alpine:3.22

ENV PORT=8080 DB_PATH=/data/readings.db
RUN mkdir /data && chown 10001:10001 /data
COPY --from=build /out/tank-sensor-endpoint /usr/local/bin/tank-sensor-endpoint

USER 10001:10001
EXPOSE 8080
VOLUME /data
ENTRYPOINT ["/usr/local/bin/tank-sensor-endpoint"]
