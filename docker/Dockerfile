# CodeAtlas service image. Built offline: nothing is fetched from a package index during the build.
#
# Before building (see requirements/MANIFEST.md and docs/operations.md):
#   1. docker/wheelhouse/  holds the wheels of requirements/runtime.lock (the lock file carries their sha256)
#   2. docker/models/      holds model_optimized.onnx and tokenizer.json
#   3. the digest below is the one of python:3.14.11-slim-trixie that was vetted
# Build from the repository root:  docker build -f docker/Dockerfile -t codeatlas:2.0.0 .
FROM python:3.14.11-slim-trixie@sha256:REPLACE_WITH_VETTED_DIGEST

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    ATLAS_DATA_DIR=/data \
    ATLAS_MODEL_DIR=/models \
    ATLAS_LISTEN=0.0.0.0:8443

RUN groupadd --system --gid 10001 atlas \
 && useradd --system --uid 10001 --gid atlas --home-dir /nonexistent --shell /usr/sbin/nologin atlas \
 && mkdir /data /models && chown atlas:atlas /data

WORKDIR /app
COPY requirements/runtime.lock /tmp/runtime.lock
RUN --mount=type=bind,source=docker/wheelhouse,target=/wheelhouse,readonly \
    python -m pip install --no-index --find-links /wheelhouse --require-hashes --no-deps --only-binary=:all: -r /tmp/runtime.lock \
 && rm /tmp/runtime.lock

COPY docker/models/model_optimized.onnx docker/models/tokenizer.json /models/
COPY atlas /app/atlas

USER 10001:10001
EXPOSE 8443
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD ["python", "-m", "atlas", "health"]
ENTRYPOINT ["python", "-m", "atlas"]
CMD ["serve"]
