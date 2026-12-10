"""Fetching a repository from a Git host through its archive interface (research R7, FR-048, decision D-011).

The service contains no Git implementation. A linked repository is downloaded as an archive over HTTPS from GitHub,
GitLab or Gitea/Forgejo (cloud or self-hosted) with the access token the library's manager entered, and then read
like an uploaded archive. Requests go through `Egress`: only administrator-permitted hosts, redirects followed by
hand, the token sent only to the host it was entered for.
"""
from __future__ import annotations

import re
from dataclasses import dataclass
from urllib.parse import quote, urljoin, urlsplit

from ..security.egress import COMPANION_OF, Egress, EgressError

REF = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._/+-]{0,199}$")
PART = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$")
MAX_REDIRECTS = 3


class ForgeError(ValueError):
    """Fetching failed or was refused. The message never contains the token."""


@dataclass(frozen=True)
class Repo:
    host: str
    platform: str
    path: str        # "owner/repo" (GitLab: may have sub-groups)

    @property
    def url(self) -> str:
        return f"https://{self.host}/{self.path}"


def parse_repo_url(egress: Egress, url: str) -> Repo:
    """A repository address on a permitted host, e.g. https://github.com/acme/tools(.git)."""
    u = urlsplit((url or "").strip())
    if u.scheme != "https" or not u.hostname or u.username or u.password or u.query or u.fragment or u.port:
        raise ForgeError("the repository address must look like https://host/owner/repository (no credentials in it)")
    row = egress.source_host(u.hostname)
    if row is None or u.hostname.lower() in COMPANION_OF:
        raise ForgeError(f"{u.hostname} is not a permitted source host: an administrator can add it")
    parts = [p for p in u.path.removesuffix("/").removesuffix(".git").split("/") if p]
    if len(parts) < 2 or (row["platform"] != "gitlab" and len(parts) != 2) or len(parts) > 8 \
            or not all(PART.match(p) and ".." not in p for p in parts):
        raise ForgeError("the repository address must look like https://host/owner/repository")
    return Repo(row["host"], row["platform"], "/".join(parts))


def check_ref(ref: str) -> str:
    if not isinstance(ref, str) or not REF.match(ref) or ".." in ref or ref.endswith("/"):
        raise ForgeError("ref must be a branch, tag or commit id")
    return ref


def archive_request(repo: Repo, ref: str, token: str) -> tuple[str, dict]:
    """(URL, headers) of the archive download for one platform."""
    ref = check_ref(ref)
    if repo.platform == "github":
        api = "https://api.github.com" if repo.host == "github.com" else f"https://{repo.host}/api/v3"
        return (f"{api}/repos/{repo.path}/zipball/{quote(ref, safe='')}",
                {"Authorization": f"Bearer {token}", "Accept": "application/vnd.github+json",
                 "X-GitHub-Api-Version": "2022-11-28", "User-Agent": "codeatlas"})
    if repo.platform == "gitlab":
        return (f"https://{repo.host}/api/v4/projects/{quote(repo.path, safe='')}/repository/archive.zip?sha={quote(ref, safe='')}",
                {"PRIVATE-TOKEN": token, "User-Agent": "codeatlas"})
    if repo.platform == "gitea":
        return (f"https://{repo.host}/api/v1/repos/{repo.path}/archive/{quote(ref, safe='/')}.zip",
                {"Authorization": f"token {token}", "User-Agent": "codeatlas"})
    raise ForgeError("unknown platform")


def fetch_archive(egress: Egress, repo: Repo, ref: str, token: str, max_bytes: int) -> bytes:
    url, headers = archive_request(repo, ref, token)
    first_host = urlsplit(url).hostname
    for _ in range(MAX_REDIRECTS + 1):
        try:
            # the token goes only to the host the request started at; a redirect target gets no credentials
            r = egress.request("GET", url, headers=headers if urlsplit(url).hostname == first_host else
                               {"User-Agent": "codeatlas"}, max_bytes=max_bytes)
        except EgressError as e:
            raise ForgeError(str(e)) from None
        if r.status in (301, 302, 303, 307, 308) and r.headers.get("location"):
            url = urljoin(url, r.headers["location"])
            continue
        if r.status == 200:
            return r.content
        if r.status in (401, 403):
            raise ForgeError(f"{repo.host} refused the access token (HTTP {r.status})")
        if r.status == 404:
            raise ForgeError(f"{repo.host} has no such repository or ref for this token (HTTP 404)")
        raise ForgeError(f"{repo.host} answered HTTP {r.status}")
    raise ForgeError("too many redirects")
