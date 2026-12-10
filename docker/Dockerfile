# CodeAtlas service image. The build fetches three kinds of artefact, each pinned and verified, and nothing else
# (requirements/MANIFEST.md, decision D-041):
#   1. the base image, by digest
#   2. the wheels of requirements/runtime.lock from PyPI, each checked against the sha256 in the lock file
#   3. the embedding model and tokenizer from one Hugging Face revision, each checked against its sha256
# A file that does not match stops the build. Needs Docker Engine 24 or newer (BuildKit, for ADD --checksum).
# Build from the repository root:  docker build -f docker/Dockerfile -t codeatlas:2.0.0 .
FROM python:3.14.11-slim-trixie@sha256:4f5e968fa5626f4e8cd05b669f930d985d25643c98017d71e4a013f42c5debe0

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
RUN python -m pip install --index-url https://pypi.org/simple --require-hashes --no-deps --only-binary=:all: -r /tmp/runtime.lock \
 && rm /tmp/runtime.lock

ADD --checksum=sha256:51f1bd0addd6e859e42c2c8021a5e5461385bb676a649f4b269aa445449f2431 --chmod=444 \
    https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q/resolve/aa8f8b060edb00e03bfdd08813a2949946c8ba55/model_optimized.onnx /models/model_optimized.onnx
ADD --checksum=sha256:d241a60d5e8f04cc1b2b3e9ef7a4921b27bf526d9f6050ab90f9267a1f9e5c66 --chmod=444 \
    https://huggingface.co/Qdrant/bge-small-en-v1.5-onnx-Q/resolve/aa8f8b060edb00e03bfdd08813a2949946c8ba55/tokenizer.json /models/tokenizer.json
COPY atlas /app/atlas

USER 10001:10001
EXPOSE 8443
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD ["python", "-m", "atlas", "health"]
ENTRYPOINT ["python", "-m", "atlas"]
CMD ["serve"]
