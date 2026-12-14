FROM debian:bookworm-slim AS build
ARG WHISPER_CPP_VERSION=v1.9.6
RUN apt-get update && apt-get install -y --no-install-recommends build-essential cmake ca-certificates curl \
 && rm -rf /var/lib/apt/lists/*
WORKDIR /src
RUN curl -fsSL "https://github.com/ggml-org/whisper.cpp/archive/refs/tags/${WHISPER_CPP_VERSION}.tar.gz" | tar xz --strip-components=1
# GGML_NATIVE=ON tunes for the build host's CPU. Build with --build-arg GGML_NATIVE=OFF when the image runs on
# another machine (for example built on a desktop for a small VPS), or it may crash with illegal instructions.
ARG GGML_NATIVE=ON
RUN cmake -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DGGML_NATIVE=${GGML_NATIVE} -DGGML_OPENMP=OFF \
      -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_SERVER=ON \
 && cmake --build build -j --target whisper-server \
 && cp build/bin/whisper-server /usr/local/bin/whisper-server

FROM debian:bookworm-slim
# ffmpeg turns WhatsApp's and Telegram's Opus voice notes into the WAV whisper.cpp reads (--convert).
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg && rm -rf /var/lib/apt/lists/* \
 && useradd -m -u 1000 whisper
COPY --from=build /usr/local/bin/whisper-server /usr/local/bin/whisper-server
USER whisper
WORKDIR /tmp
EXPOSE 8080
ENTRYPOINT ["whisper-server", "--host", "0.0.0.0", "--port", "8080", "--convert"]
CMD ["-m", "/models/ggml-small.bin", "-l", "auto"]
