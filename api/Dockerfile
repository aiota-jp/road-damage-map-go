# ビルドの場所は、このフォルダーの1つ上（compose.yamlのある場所）
FROM golang:1.27-trixie AS base
WORKDIR /src/api
# モデルを動かす部品（C++製）。中身が変わっていないことを確かめて取り込む
ADD --checksum=sha256:cc5c72baf5ae5c8238a6841f0897227be2d02826b9cf98eaf02fdefaeeb03a57 \
    https://github.com/microsoft/onnxruntime/releases/download/v1.31.0/onnxruntime-linux-x64-1.31.0.tgz /tmp/ort.tgz
RUN tar -xzf /tmp/ort.tgz -C /tmp \
    && cp /tmp/onnxruntime-linux-x64-1.31.0/lib/libonnxruntime.so.1.31.0 /usr/local/lib/libonnxruntime.so
# 変わりにくい部品を先に、変わりやすいソースを後に入れる
COPY api/go.mod api/go.sum ./
RUN go mod download
COPY api .

FROM base AS test
ENV ORT_LIB=/usr/local/lib/libonnxruntime.so MODEL_PATH=/models/demo.onnx SAMPLES_DIR=/samples
CMD ["go", "test", "-v", "./internal/..."]

FROM base AS build
RUN go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/server ./cmd/verify

# 動かすときは、コンパイラーもソースも要らない
FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends libstdc++6 && rm -rf /var/lib/apt/lists/*
COPY --from=base /usr/local/lib/libonnxruntime.so /usr/local/lib/
COPY --from=build /out/server /out/verify /usr/local/bin/
RUN useradd --uid 1000 app
USER app
EXPOSE 8000
CMD ["server"]
