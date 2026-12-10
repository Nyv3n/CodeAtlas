"""Local text embeddings: an own BERT WordPiece tokenizer and ONNX Runtime on the model file the proof of concept
used (bge-small-en-v1.5, Qdrant's ONNX export). Nothing leaves the machine and nothing is downloaded: the model
directory must already hold `model_optimized.onnx` and `tokenizer.json`, and the model's sha256 is checked before it
is loaded (a model file is code-equivalent input).
"""
from __future__ import annotations

import hashlib
import json
import re
import unicodedata
from pathlib import Path

import numpy as np

DIM = 384
MAX_TOKENS = 512
MODEL_FILE = "model_optimized.onnx"
TOKENIZER_FILE = "tokenizer.json"


def _is_punct(ch: str) -> bool:
    cp = ord(ch)
    if 33 <= cp <= 47 or 58 <= cp <= 64 or 91 <= cp <= 96 or 123 <= cp <= 126:
        return True
    return unicodedata.category(ch).startswith("P")


def _is_cjk(cp: int) -> bool:
    return (0x4E00 <= cp <= 0x9FFF or 0x3400 <= cp <= 0x4DBF or 0x20000 <= cp <= 0x2A6DF or 0x2A700 <= cp <= 0x2B73F
            or 0x2B740 <= cp <= 0x2B81F or 0x2B820 <= cp <= 0x2CEAF or 0xF900 <= cp <= 0xFAFF
            or 0x2F800 <= cp <= 0x2FA1F)


class WordPiece:
    """BERT tokenisation as the `tokenizers` library does it for an uncased model: clean, space out CJK, lower-case,
    strip accents, split on whitespace and punctuation, then greedy longest-match word pieces."""

    def __init__(self, vocab: dict[str, int], lowercase: bool = True, strip_accents: bool | None = None,
                 unk: str = "[UNK]", prefix: str = "##", max_chars: int = 100):
        self.vocab = vocab
        self.lowercase = lowercase
        self.strip_accents = lowercase if strip_accents is None else strip_accents
        self.unk, self.prefix, self.max_chars = unk, prefix, max_chars
        self.cls, self.sep, self.pad = vocab["[CLS]"], vocab["[SEP]"], vocab.get("[PAD]", 0)

    @classmethod
    def from_file(cls, path: str | Path) -> "WordPiece":
        cfg = json.loads(Path(path).read_text(encoding="utf-8"))
        model, norm = cfg["model"], cfg.get("normalizer") or {}
        return cls(model["vocab"], lowercase=norm.get("lowercase", True), strip_accents=norm.get("strip_accents"),
                   unk=model.get("unk_token", "[UNK]"), prefix=model.get("continuing_subword_prefix", "##"),
                   max_chars=model.get("max_input_chars_per_word", 100))

    def _normalize(self, text: str) -> str:
        out = []
        for ch in text:
            cp = ord(ch)
            if cp == 0 or cp == 0xFFFD:
                continue
            if ch in "\t\n\r":
                out.append(" ")
                continue
            cat = unicodedata.category(ch)
            if cat.startswith("C"):
                continue
            if cat == "Zs":
                out.append(" ")
            elif _is_cjk(cp):
                out.append(f" {ch} ")
            else:
                out.append(ch)
        text = "".join(out)
        if self.strip_accents:
            text = "".join(c for c in unicodedata.normalize("NFD", text) if unicodedata.category(c) != "Mn")
        if self.lowercase:
            text = text.lower()
        return text

    def _words(self, text: str) -> list[str]:
        words, cur = [], []
        for ch in text:
            if ch.isspace():
                if cur:
                    words.append("".join(cur))
                    cur = []
            elif _is_punct(ch):
                if cur:
                    words.append("".join(cur))
                    cur = []
                words.append(ch)
            else:
                cur.append(ch)
        if cur:
            words.append("".join(cur))
        return words

    def _pieces(self, word: str) -> list[int]:
        if len(word) > self.max_chars:
            return [self.vocab[self.unk]]
        ids, start = [], 0
        while start < len(word):
            end, found = len(word), None
            while start < end:
                piece = (self.prefix if start else "") + word[start:end]
                if piece in self.vocab:
                    found = self.vocab[piece]
                    break
                end -= 1
            if found is None:
                return [self.vocab[self.unk]]
            ids.append(found)
            start = end
        return ids

    def encode(self, text: str, max_tokens: int = MAX_TOKENS) -> list[int]:
        ids = [self.cls]
        budget = max_tokens - 2
        for w in self._words(self._normalize(text)):
            ps = self._pieces(w)
            if len(ids) - 1 + len(ps) > budget:
                ids.extend(ps[: budget - (len(ids) - 1)])
                break
            ids.extend(ps)
        ids.append(self.sep)
        return ids


class Embedder:
    """bge-small via ONNX Runtime: [CLS] pooling, L2-normalised, 384 dimensions."""

    def __init__(self, model_dir: str | Path, expected_sha256: str | None = None, threads: int = 0):
        import onnxruntime as ort
        model_dir = Path(model_dir)
        model = model_dir / MODEL_FILE
        if not model.is_file() or not (model_dir / TOKENIZER_FILE).is_file():
            raise FileNotFoundError(f"embedding model not found: {model_dir} must contain {MODEL_FILE} and "
                                    f"{TOKENIZER_FILE} (see requirements/MANIFEST.md)")
        if expected_sha256:
            h = hashlib.sha256()
            with model.open("rb") as f:
                for chunk in iter(lambda: f.read(1 << 20), b""):
                    h.update(chunk)
            if h.hexdigest() != expected_sha256:
                raise ValueError(f"{model} does not match the pinned sha256; refusing to load it")
        self.tokenizer = WordPiece.from_file(model_dir / TOKENIZER_FILE)
        opts = ort.SessionOptions()
        if threads:
            opts.intra_op_num_threads = threads
        self.session = ort.InferenceSession(str(model), sess_options=opts, providers=["CPUExecutionProvider"])
        self._inputs = {i.name for i in self.session.get_inputs()}

    def embed(self, texts: list[str], batch_size: int = 32) -> np.ndarray:
        out = np.zeros((len(texts), DIM), dtype=np.float32)
        order = sorted(range(len(texts)), key=lambda i: len(texts[i]))   # similar lengths together: less padding
        for b in range(0, len(order), batch_size):
            idx = order[b:b + batch_size]
            enc = [self.tokenizer.encode(texts[i]) for i in idx]
            width = max(len(e) for e in enc)
            ids = np.full((len(enc), width), self.tokenizer.pad, dtype=np.int64)
            mask = np.zeros((len(enc), width), dtype=np.int64)
            for r, e in enumerate(enc):
                ids[r, :len(e)] = e
                mask[r, :len(e)] = 1
            feed = {"input_ids": ids, "attention_mask": mask, "token_type_ids": np.zeros_like(ids)}
            hidden = self.session.run(None, {k: v for k, v in feed.items() if k in self._inputs})[0]
            vec = hidden[:, 0] if hidden.ndim == 3 else hidden
            vec = vec / (np.linalg.norm(vec, axis=1, keepdims=True) + 1e-12)
            out[idx] = vec.astype(np.float32)
        return out

    def query(self, text: str) -> np.ndarray:
        return self.embed([text])[0]


class FakeEmbedder:
    """Deterministic stand-in for tests: a normalised bag of hashed words. Texts sharing words are close."""

    def embed(self, texts: list[str], batch_size: int = 0) -> np.ndarray:
        out = np.zeros((len(texts), DIM), dtype=np.float32)
        for i, t in enumerate(texts):
            t = re.sub(r"([a-z0-9])([A-Z])", r"\1 \2", t)
            for w in re.findall(r"[a-z0-9]+", t.lower()):
                if len(w) < 2:
                    continue
                h = hashlib.sha1(w.encode()).digest()
                for j in range(0, 12, 2):
                    out[i, int.from_bytes(h[j:j + 2], "big") % DIM] += 1.0 if h[12 + j // 2] & 1 else -1.0
            n = np.linalg.norm(out[i])
            if n:
                out[i] /= n
        return out

    def query(self, text: str) -> np.ndarray:
        return self.embed([text])[0]
