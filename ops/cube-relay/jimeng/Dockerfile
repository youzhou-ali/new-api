FROM golang:1.26.10-alpine@sha256:9ce231b28998b32e116927c61aa5c406183061d4f3f2d61b292c88e7f6bdf7ca AS build
WORKDIR /src
COPY go.mod go.sum main.go cli.go media.go ./
RUN CGO_ENABLED=0 GOPROXY=off go build -trimpath -ldflags="-s -w" -o /bridge .
RUN wget -qO /dreamina-canvas https://jimeng.jianying.com/canvas-cli/install/1_6_1_636510180/dreamina-canvas_linux_amd64 \
 && echo "5364c4141dce9e8d22e2c438b1c0e885e3d7f272a7c3aeb04a0f9293869f312c  /dreamina-canvas" | sha256sum -c - \
 && chmod 0755 /dreamina-canvas

FROM mwader/static-ffmpeg:9.1@sha256:dd09509d8c2152bfa601c8c20e3dd166bde906d37951b9f7e8bbd922267f5ac9 AS media

FROM debian:bookworm-slim@sha256:f06537653ac770703bc45b4b113475bd402f451e85223f0f2837acbf89ab020a
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /dreamina-canvas /bridge /usr/local/bin/
COPY --from=media /ffmpeg /usr/local/bin/ffmpeg
RUN ffmpeg -version >/dev/null && install -d -m 0700 -o 10001 -g 10001 /data
ENV HOME=/data DREAMINA_CANVAS_STATE_DIR=/data/state DREAMINA_CANVAS_NO_UPDATE_NOTIFIER=1 JIMENG_DIR=/data/jobs JIMENG_LISTEN=:8197
WORKDIR /data
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/bridge"]
