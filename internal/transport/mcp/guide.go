package mcp

import (
	"strconv"

	"codeatlas/internal/settings"
)

func itoa(n int) string { return strconv.Itoa(n) }

// IndexingGuide is the text an agent gets when asked to index code from the member's machine: how to write a small
// local script against the indexing interface. It contains no secret and tells the agent never to handle one.
func IndexingGuide(base string, l settings.Limits) string {
	return `# Indexing code into CodeAtlas from this machine

Small changes: call the ` + "`" + `reindex` + "`" + ` tool with the files' content. For a whole library or release, write a short local
script against the indexing interface below and let the user run it. Use only the Python standard library.

## Token (never handle it yourself)
The script reads the token from the environment variable CODEATLAS_INDEX_TOKEN.
- Do NOT write a token into the script, print it, log it, or ask the user to paste it into this conversation.
- The user creates one on the website (` +
		base +
		`/#/tokens) and sets the variable in their own shell, OR the
  script obtains one with the sign-in link flow:
  1. POST ` +
		base +
		`/oauth/device/authorize  (form fields ` + "`" + `client_id=codeatlas-script` + "`" + `, ` + "`" + `library=<name>` + "`" + ` optional)
     -> {"device_code", "user_code", "verification_uri_complete", "interval", "expires_in"}
  2. Print ` + "`" + `verification_uri_complete` + "`" + ` and ask the user to open it and approve.
  3. Poll POST ` +
		base +
		`/oauth/token (form fields ` + "`" + `grant_type=urn:ietf:params:oauth:grant-type:device_code` + "`" + `,
     ` + "`" + `client_id=codeatlas-script` + "`" + `, ` + "`" + `device_code=...` + "`" + `) every ` + "`" + `interval` + "`" + ` seconds:
     HTTP 400 with {"error": "authorization_pending"} -> keep polling; "access_denied" / "expired_token" -> stop;
     HTTP 200 -> {"access_token", "expires_in"}. Keep the token in memory only.

## Interface (send ` + "`" + `Authorization: Bearer <token>` + "`" + `)
Base: ` +
		base +
		`/api/v1/index
- GET  /libraries                                   -> libraries this token may index
- POST /libraries/{name}/releases/{version}/archive   body: a .zip or .tar.gz of the source tree
       (Content-Type application/zip or application/gzip; optional ?language_version=17) -> 202 {"job": id}
- GET  /jobs/{id}                                   -> {"status": queued|running|done|failed, "progress", "counts", "error"}
- POST /libraries/{name}/releases/{version}/files     JSON {"files": [{"path", "content"}], "deleted": [path]}
- DELETE /libraries/{name}/releases/{version}
- GET  /libraries/{name}/undescribed?limit=50&cursor=   entries without a description
- POST /libraries/{name}/descriptions               JSON {"items": [{"key", "content_hash", "text"}]}

The library must exist (created on the website) and the user must own it or have the maintain right.

## Rules
- A full release: send ONE archive of the source root (it replaces the release as a whole). Increments: ` + "`" + `files` + "`" + `.
- Paths inside archives and in ` + "`" + `files` + "`" + ` are relative, with forward slashes, no ` + "`" + `..` + "`" + `.
- Limits: archive ` +
		itoa(l.ArchiveMB) +
		` MB and ` +
		itoa(l.ArchiveFiles) +
		` entries; ` +
		itoa(l.FileMB) +
		` MB per file;
  ` +
		itoa(l.BatchMB) +
		` MB per ` + "`" + `files` + "`" + ` call. Include only source files (.java, .cs) and the build file
  (build.gradle, pom.xml, *.csproj) so the language version is detected. Leave out build output and dependencies.
- On HTTP 429 wait for the ` + "`" + `Retry-After` + "`" + ` seconds. On 401 the token is wrong or expired: stop and tell the user.

## Outline
` + "`" + `` + "`" + `` + "`" + `python
import io, json, os, sys, time, urllib.request, zipfile
BASE = "` +
		base +
		`/api/v1/index"
TOKEN = os.environ.get("CODEATLAS_INDEX_TOKEN") or sys.exit("set CODEATLAS_INDEX_TOKEN (see ` +
		base +
		`/#/tokens)")

def call(method, path, body=None, ctype="application/json"):
    req = urllib.request.Request(BASE + path, data=body, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": ctype})
    with urllib.request.urlopen(req) as r:
        return json.loads(r.read() or b"{}")

def zip_tree(root, suffixes=(".java", ".cs"), extra=("build.gradle", "build.gradle.kts", "pom.xml")):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        for d, _, names in os.walk(root):
            for n in names:
                if n.endswith(suffixes) or n in extra or n.endswith(".csproj"):
                    p = os.path.join(d, n)
                    z.write(p, os.path.relpath(p, root).replace(os.sep, "/"))
    return buf.getvalue()

job = call("POST", f"/libraries/{sys.argv[1]}/releases/{sys.argv[2]}/archive", zip_tree(sys.argv[3]), "application/zip")["job"]
while (s := call("GET", f"/jobs/{job}"))["status"] in ("queued", "running"):
    time.sleep(2)
print(s["status"], s.get("counts") or s.get("error"))
` + "`" + `` + "`" + `` + "`" + `
`
}
