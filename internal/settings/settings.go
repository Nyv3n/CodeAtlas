// Package settings reads CodeAtlas's settings: the kit's shared ATLAS_* settings plus the model, indexing, limit and
// retention settings of CodeAtlas, all from the environment (secrets also from files). Every problem is reported at
// once; the service does not start with any.
package settings

import (
	"runtime"
	"strconv"

	kitconfig "github.com/Nyv3n/webmcp-kit/config"
)

// Prefix is the prefix of every setting.
const Prefix = "ATLAS"

// Limits bound what one indexing request may bring.
type Limits struct {
	ArchiveMB    int // size of an uploaded or fetched archive
	ArchiveFiles int // files in one archive
	FileMB       int // size of one source file
	BatchMB      int // size of one batch of files (scripts, editor hook)
}

// Search tunes what a search costs.
type Search struct {
	// CommonWordPercent: an identifier of a code sketch found in more than this share of a library's entries is left
	// out of that library's keyword query; 100 leaves none out.
	CommonWordPercent int
	// VectorCacheMB bounds the kept vectors of request texts; 0 keeps none. It is Go heap, inside GOMEMLIMIT.
	VectorCacheMB int
	// SketchTokens is how much of a request's code sketch the code model reads.
	SketchTokens int
}

// Config is the effective configuration.
type Config struct {
	Kit kitconfig.Kit
	// ModelDir holds the text model and its tokenizer, CodeModelDir the code model and its tokenizer; ORTLibrary is
	// the ONNX Runtime shared library.
	ModelDir, CodeModelDir, ORTLibrary string
	// EmbedThreads bounds the embedder's threads; IndexJobs is the number of indexing jobs run at once.
	EmbedThreads, IndexJobs int
	Limits                  Limits
	RequestRetentionDays    int
	OutcomeRetentionDays    int // searches with a known outcome
	Search                  Search
	// Warnings are non-fatal notes, e.g. an inline secret ignored in favour of its file.
	Warnings []string
}

// retired are the Python-era names, with what replaces them.
var retired = map[string]string{ //nolint:gosec // setting names and hints, no credentials
	"GOOGLE_CLIENT_ID":          "use ATLAS_OIDC_CLIENT_ID",
	"GOOGLE_CLIENT_SECRET":      "use ATLAS_OIDC_CLIENT_SECRET_FILE (or ATLAS_OIDC_CLIENT_SECRET)",
	"GOOGLE_CLIENT_SECRET_FILE": "use ATLAS_OIDC_CLIENT_SECRET_FILE",
	"SECRET_KEY":                "use ATLAS_SECRET_KEY_FILE with a new key; nothing from the Python era is decrypted",
	"STRICT_GOOGLE_EMAILS":      "removed: only provider-verified emails are admitted",
	"LISTEN":                    "use ATLAS_LISTEN_ADDR",
	"BREAKGLASS_TOKEN_FILE":     "use ATLAS_ADMIN_TOKEN_FILE",
	"LIMIT_RPM":                 "use ATLAS_RATE_LIMIT (requests per second) and ATLAS_RATE_LIMIT_BURST",
	"LIMIT_LOGIN_RPM":           "use ATLAS_RATE_LIMIT_STRICT",
	"RETENTION_AUDIT_DAYS":      "use ATLAS_AUDIT_RETENTION_DAYS",
	"TLS_CERT_FILE":             "removed: TLS ends at the reverse proxy; list it in ATLAS_TRUSTED_PROXIES",
	"TLS_KEY_FILE":              "removed: TLS ends at the reverse proxy; list it in ATLAS_TRUSTED_PROXIES",
}

// Load reads the configuration from env (os.LookupEnv) and environ (os.Environ(), for the unknown-name check).
func Load(env func(string) (string, bool), environ []string) (Config, error) {
	l := kitconfig.NewLoader(Prefix, env, environ)
	for old, hint := range retired {
		l.Renamed(old, hint)
	}
	l.SetDefault("LISTEN_ADDR", "0.0.0.0:8443")
	c := Config{Kit: kitconfig.LoadKit(l)}
	c.ModelDir = l.String("MODEL_DIR", "/models")
	c.CodeModelDir = l.String("CODE_MODEL_DIR", "/models/code")
	c.ORTLibrary = l.String("ORT_LIBRARY", "/usr/lib/codeatlas/libonnxruntime.so")
	c.EmbedThreads = l.Int("EMBED_THREADS", max(1, runtime.NumCPU()/2), 1, 1024)
	c.IndexJobs = l.Int("INDEX_JOBS", 1, 1, 64)
	c.Limits = Limits{
		ArchiveMB:    l.Int("LIMIT_ARCHIVE_MB", 200, 1, 100_000),
		ArchiveFiles: l.Int("LIMIT_ARCHIVE_FILES", 20000, 1, 10_000_000),
		FileMB:       l.Int("LIMIT_FILE_MB", 2, 1, 1024),
		BatchMB:      l.Int("LIMIT_BATCH_MB", 5, 1, 1024),
	}
	c.RequestRetentionDays = l.Int("RETENTION_REQUESTS_DAYS", 90, 1, 3650)
	// searches with a known outcome are the cases on which labels and models are checked: kept longer, never shorter
	c.OutcomeRetentionDays = max(l.Int("RETENTION_OUTCOMES_DAYS", 730, 1, 3650), c.RequestRetentionDays)
	c.Search = Search{
		// 100 until the eval suites have seen a lower share: at 50 one demo case of 352 measured cases ranked lower
		// (operations section 12)
		CommonWordPercent: l.Int("SEARCH_COMMON_WORD_PERCENT", 100, 1, 100),
		VectorCacheMB:     l.Int("SEARCH_VECTOR_CACHE_MB", 32, 0, 256),
		SketchTokens:      l.Int("SEARCH_SKETCH_TOKENS", 512, 16, 512),
	}
	err := l.Finish()
	c.Warnings = l.Warnings()
	return c, err
}

// Effective lists the non-secret settings for check-config.
func (c Config) Effective() []kitconfig.Setting {
	itoa := strconv.Itoa
	return append(c.Kit.Effective(),
		kitconfig.Setting{Name: "ATLAS_MODEL_DIR", Value: c.ModelDir},
		kitconfig.Setting{Name: "ATLAS_CODE_MODEL_DIR", Value: c.CodeModelDir},
		kitconfig.Setting{Name: "ATLAS_ORT_LIBRARY", Value: c.ORTLibrary},
		kitconfig.Setting{Name: "ATLAS_EMBED_THREADS", Value: itoa(c.EmbedThreads)},
		kitconfig.Setting{Name: "ATLAS_INDEX_JOBS", Value: itoa(c.IndexJobs)},
		kitconfig.Setting{Name: "ATLAS_LIMIT_ARCHIVE_MB", Value: itoa(c.Limits.ArchiveMB)},
		kitconfig.Setting{Name: "ATLAS_LIMIT_ARCHIVE_FILES", Value: itoa(c.Limits.ArchiveFiles)},
		kitconfig.Setting{Name: "ATLAS_LIMIT_FILE_MB", Value: itoa(c.Limits.FileMB)},
		kitconfig.Setting{Name: "ATLAS_LIMIT_BATCH_MB", Value: itoa(c.Limits.BatchMB)},
		kitconfig.Setting{Name: "ATLAS_RETENTION_REQUESTS_DAYS", Value: itoa(c.RequestRetentionDays)},
		kitconfig.Setting{Name: "ATLAS_RETENTION_OUTCOMES_DAYS", Value: itoa(c.OutcomeRetentionDays)},
		kitconfig.Setting{Name: "ATLAS_SEARCH_COMMON_WORD_PERCENT", Value: itoa(c.Search.CommonWordPercent)},
		kitconfig.Setting{Name: "ATLAS_SEARCH_VECTOR_CACHE_MB", Value: itoa(c.Search.VectorCacheMB)},
		kitconfig.Setting{Name: "ATLAS_SEARCH_SKETCH_TOKENS", Value: itoa(c.Search.SketchTokens)},
	)
}
