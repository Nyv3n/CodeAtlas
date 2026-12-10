"""Safe reading of source archives (FR-049): zip and tar.gz, from an upload, a script or a Git host.

Nothing is ever written to disk from an archive: entries are read into memory as text, within limits. An archive
with an entry that tries to leave the tree (absolute path, `..`), or that is a link or a device, is rejected as a
whole. Oversized and unsupported files are skipped and reported.
"""
from __future__ import annotations

import io
import stat
import tarfile
import zipfile
import zlib

from . import extractors as X
from .store import is_build_file

MAX_PATH = 400
MAX_REPORTED = 50
EXPANSION_FACTOR = 20   # total unpacked bytes read, relative to the archive size limit (decompression bombs)


class ArchiveError(ValueError):
    """The archive is refused. The message is safe to show to the sender."""


def _safe_path(name: str) -> str:
    p = name.replace("\\", "/")
    if not p or len(p) > MAX_PATH or p.startswith("/") or (len(p) > 1 and p[1] == ":") or "\x00" in p:
        raise ArchiveError(f"unsafe path in archive: {name[:80]!r}")
    parts = [x for x in p.split("/") if x not in ("", ".")]
    if any(x == ".." for x in parts) or not parts:
        raise ArchiveError(f"unsafe path in archive: {name[:80]!r}")
    return "/".join(parts)


class _Collector:
    def __init__(self, language: str, limits, strip_root: bool):
        self.ext = X.get(language)
        self.skip_dirs = set(getattr(self.ext.mod, "SKIP_DIRS", ()))
        self.limits = limits
        self.strip_root = strip_root
        self.files: dict[str, bytes] = {}
        self.skipped: list[dict] = []
        self.n_skipped = 0
        self.entries = 0
        self.total = 0
        self.max_total = (limits.archive_mb << 20) * EXPANSION_FACTOR
        self.max_file = limits.file_mb << 20

    def count(self) -> None:
        self.entries += 1
        if self.entries > self.limits.archive_files:
            raise ArchiveError(f"archive has more than {self.limits.archive_files} entries")

    def wanted(self, path: str) -> bool:
        return self.ext.handles(path) or is_build_file(path)

    def skip(self, path: str, why: str) -> None:
        self.n_skipped += 1
        if len(self.skipped) < MAX_REPORTED:
            self.skipped.append({"path": path, "reason": why})

    def add(self, path: str, read) -> None:
        """read(n) returns at most n bytes of the entry."""
        data = read(self.max_file + 1)
        self.total += len(data)
        if self.total > self.max_total:
            raise ArchiveError("archive unpacks to more data than allowed")
        if len(data) > self.max_file:
            return self.skip(path, f"larger than {self.limits.file_mb} MB")
        self.files[path] = data

    def result(self) -> tuple[dict[str, str], dict[str, str], dict]:
        files = self.files
        if self.strip_root and files:   # archives from Git hosts wrap everything in one folder
            roots = {p.split("/", 1)[0] for p in files if "/" in p}
            if len(roots) == 1 and all("/" in p for p in files):
                files = {p.split("/", 1)[1]: d for p, d in files.items()}
        sources, build = {}, {}
        for path, data in files.items():
            if any(d in self.skip_dirs for d in path.split("/")[:-1]):
                self.skip(path, "build output")
                continue
            text = data.decode("utf-8", errors="replace")
            if self.ext.handles(path):
                sources[path] = text
            else:
                build[path] = text
        return sources, build, {"files": len(sources), "skipped": self.skipped, "skipped_total": self.n_skipped,
                                "entries": self.entries}


def read_archive(data: bytes, language: str, limits, strip_root: bool = False) -> tuple[dict[str, str], dict[str, str], dict]:
    """(sources, build files, report) from the bytes of a zip or gzip-compressed tar archive."""
    if len(data) > limits.archive_mb << 20:
        raise ArchiveError(f"archive is larger than {limits.archive_mb} MB")
    col = _Collector(language, limits, strip_root)
    if data[:4] in (b"PK\x03\x04", b"PK\x05\x06"):
        _read_zip(data, col)
    elif data[:2] == b"\x1f\x8b":
        _read_tar(data, col)
    else:
        raise ArchiveError("not a zip or tar.gz archive")
    return col.result()


def _read_zip(data: bytes, col: _Collector) -> None:
    try:
        zf = zipfile.ZipFile(io.BytesIO(data))
    except (zipfile.BadZipFile, OSError):
        raise ArchiveError("the zip archive cannot be read") from None
    with zf:
        for info in zf.infolist():
            col.count()
            mode = info.external_attr >> 16
            if mode and (stat.S_ISLNK(mode) or stat.S_ISCHR(mode) or stat.S_ISBLK(mode) or stat.S_ISFIFO(mode)
                         or stat.S_ISSOCK(mode)):
                raise ArchiveError(f"archive contains a link or device: {info.filename[:80]!r}")
            if info.is_dir():
                continue
            path = _safe_path(info.filename)
            if info.flag_bits & 0x1:
                raise ArchiveError("encrypted archives are not supported")
            if not col.wanted(path):
                col.skip(path, "not a source file")
                continue
            try:
                with zf.open(info) as f:
                    col.add(path, f.read)
            except (zipfile.BadZipFile, OSError, RuntimeError, NotImplementedError):
                raise ArchiveError(f"cannot read {path[:80]!r} from the archive") from None


def _read_tar(data: bytes, col: _Collector) -> None:
    try:
        tf = tarfile.open(fileobj=io.BytesIO(data), mode="r|gz")   # stream mode: never seeks, never follows links
    except (tarfile.TarError, OSError, EOFError):
        raise ArchiveError("the tar.gz archive cannot be read") from None
    try:
        with tf:
            for m in tf:
                col.count()
                if m.isdir() or m.type in (tarfile.XHDTYPE, tarfile.XGLTYPE, tarfile.GNUTYPE_LONGNAME, tarfile.GNUTYPE_LONGLINK):
                    continue
                if not m.isfile():
                    raise ArchiveError(f"archive contains a link or device: {m.name[:80]!r}")
                path = _safe_path(m.name)
                if not col.wanted(path):
                    col.skip(path, "not a source file")
                    continue
                f = tf.extractfile(m)
                if f is None:
                    raise ArchiveError(f"cannot read {path[:80]!r} from the archive")
                col.add(path, f.read)
    except (tarfile.TarError, OSError, EOFError, zlib.error):
        raise ArchiveError("the tar.gz archive cannot be read") from None
