# syntax=docker/dockerfile:1
# NAS slicer image (phase P0). Build from the REPO ROOT:
#   docker build -f slicer/Dockerfile -t printbridge-slicer:local .
# No binary, preset or AppImage is stored in git:
# everything is fetched here at build time and checked against the pins below.

ARG UBUNTU=ubuntu:24.04@sha256:562111b88caa79c71391c0c4d3c2114a7d5c35915c20561fd893cb1e07929e6b

ARG BS_VER=v02.09.02.62
ARG BS_FILE=BambuStudio_ubu24-v02.09.02.62-20261124164959.AppImage
ARG BS_SHA256=01a9d25179df6495ecb3d402628232b31a10cff1f8991f052988383adf680eea

ARG ORCA_VER=v2.5.3
ARG ORCA_FILE=OrcaSlicer_Linux_AppImage_Ubuntu2404_V2.5.3.AppImage
ARG ORCA_SHA256=9f267beb0d6264d0326c888616d2a5a81461acb847de1c44a5a3178b3049b89a
# commit of tag v2.5.3 (git ls-remote), pinned so a moved tag cannot change the profiles
ARG ORCA_PROFILES_SHA=40c05129f566f3aef354ef4f9a6b3761fc678365

# ---- fetch helper: curl + git, nothing else
FROM ${UBUNTU} AS fetch
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git \
 && rm -rf /var/lib/apt/lists/*

# ---- Bambu Studio AppImage -> /opt/bs (AppImage needs no FUSE: --appimage-extract)
FROM fetch AS bs
ARG BS_VER
ARG BS_FILE
ARG BS_SHA256
RUN curl -fsSL -o /tmp/bs.AppImage "https://github.com/bambulab/BambuStudio/releases/download/${BS_VER}/${BS_FILE}" \
 && echo "${BS_SHA256}  /tmp/bs.AppImage" | sha256sum -c - \
 && chmod +x /tmp/bs.AppImage && cd /tmp && ./bs.AppImage --appimage-extract >/dev/null \
 && mv /tmp/squashfs-root /opt/bs && chmod -R a+rX /opt/bs && rm /tmp/bs.AppImage

# ---- OrcaSlicer AppImage -> /opt/orca
FROM fetch AS orca
ARG ORCA_VER
ARG ORCA_FILE
ARG ORCA_SHA256
RUN curl -fsSL -o /tmp/orca.AppImage "https://github.com/SoftFever/OrcaSlicer/releases/download/${ORCA_VER}/${ORCA_FILE}" \
 && echo "${ORCA_SHA256}  /tmp/orca.AppImage" | sha256sum -c - \
 && chmod +x /tmp/orca.AppImage && cd /tmp && ./orca.AppImage --appimage-extract >/dev/null \
 && mv /tmp/squashfs-root /opt/orca && chmod -R a+rX /opt/orca && rm /tmp/orca.AppImage

# ---- Orca plain-JSON system profiles (the AppImage only holds a packed .opc the CLI cannot read)
FROM fetch AS orca-profiles
ARG ORCA_PROFILES_SHA
RUN git init -q /src && cd /src \
 && git remote add origin https://github.com/SoftFever/OrcaSlicer.git \
 && git sparse-checkout set resources/profiles/BBL resources/profiles/BBL.json \
 && git fetch -q --depth 1 --filter=blob:none origin "${ORCA_PROFILES_SHA}" \
 && git checkout -q FETCH_HEAD \
 && test "$(git rev-parse HEAD)" = "${ORCA_PROFILES_SHA}" \
 && chmod -R a+rX /src/resources/profiles

# ---- flatten presets + manifest (python lives ONLY in this stage)
FROM ${UBUNTU} AS cfg
RUN apt-get update && apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*
COPY slicer/flatten /flatten
COPY --from=bs /opt/bs/resources/profiles/BBL /in/bs
COPY --from=orca-profiles /src/resources/profiles /in/orca
RUN python3 -B /flatten/flatten.py /in/bs /in/orca /cfg && chmod -R a+rX /cfg

# ---- slicerd (stdlib Go, source in bridge/cmd/slicerd, same module as the bridge)
# golang:1.27-alpine, pinned by digest (resolved 2026-11-30); bump with the other pins
FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS gobuild
WORKDIR /src
COPY bridge/go.mod bridge/go.sum ./
RUN go mod download
COPY bridge/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/slicerd ./cmd/slicerd

# ---- runtime
FROM ${UBUNTU}
RUN apt-get update && apt-get install -y --no-install-recommends \
      xvfb xauth libgtk-3-0t64 libwebkit2gtk-4.1-0 libgstreamer1.0-0 libgstreamer-plugins-base1.0-0 \
      libgl1 libglu1-mesa libegl1 libfontconfig1 libdbus-1-3 libosmesa6 fonts-dejavu-core locales time \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -u 10001 -U -m -d /home/slicer -s /usr/sbin/nologin slicer \
 && mkdir -p /jobs && chown 10001:10001 /jobs
COPY --from=bs /opt/bs /opt/bs
COPY --from=orca /opt/orca /opt/orca
COPY --from=cfg /cfg /cfg
COPY --from=gobuild /out/slicerd /usr/local/bin/slicerd
COPY --chmod=755 slicer/bin/ /opt/bin/
ENV SLICER_ENGINES=bs,orca SLICER_JOBS=/jobs SLICER_CFG=/cfg \
    DISPLAY=:99 LC_ALL=C HOME=/home/slicer
USER 10001:10001
WORKDIR /jobs
ENTRYPOINT ["/usr/local/bin/slicerd"]
