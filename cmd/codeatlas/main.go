// Command codeatlas runs the CodeAtlas service.
//
//	codeatlas serve          start the service
//	codeatlas check-config   validate the settings, model and runtime hashes, the data directory and the database
//	codeatlas healthcheck    loopback liveness probe for the container HEALTHCHECK; -ready probes readiness
//	codeatlas backup <file>  write a consistent, integrity-checked copy of the whole state (the file must not exist)
//	codeatlas restore <file> copy a backup into an empty data directory
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/Nyv3n/webmcp-kit/sqlitex"

	"codeatlas/internal/app"
	"codeatlas/internal/embed"
	"codeatlas/internal/settings"
	"codeatlas/internal/storage/sqlite"
	webui "codeatlas/web"
)

const usage = `usage: codeatlas <command>

commands:
  serve          start the service
  check-config   validate the settings, model and runtime hashes, the data directory and the database; exit 0/1
  healthcheck    loopback liveness probe for the container HEALTHCHECK; -ready probes readiness (model loaded)
  backup <file>  write a consistent, integrity-checked copy of the whole state; works while the service runs
  restore <file> copy a backup into an empty data directory (a new volume), then start the service`

func main() {
	if len(os.Args) < 2 {
		_, _ = fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	os.Exit(run(os.Args[1], os.Args[2:], os.Stdout, os.Stderr))
}

func run(cmd string, args []string, stdout, stderr io.Writer) int {
	if (cmd == "backup" || cmd == "restore") && len(args) != 1 || (cmd == "serve" || cmd == "check-config") && len(args) != 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	switch cmd {
	case "backup", "restore":
		return operate(cmd, args[0], stderr)
	case "serve":
		if err := serve(stderr); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	case "check-config":
		return checkConfig(stdout)
	case "healthcheck":
		switch {
		case len(args) == 0:
			return healthcheck("/api/v1/healthz", stderr)
		case len(args) == 1 && args[0] == "-ready":
			return healthcheck("/api/v1/readyz", stderr)
		}
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n%s\n", cmd, usage)
		return 2
	}
}

func load() (settings.Config, error) { return settings.Load(os.LookupEnv, os.Environ()) }

// openModels loads the text model and the code model with the pinned hashes of this architecture. On an error
// nothing stays open.
func openModels(c settings.Config) (text, code *embed.ONNX, err error) {
	if runtime.GOARCH != "amd64" {
		return nil, nil, fmt.Errorf("no ONNX Runtime library is pinned for %s; run the amd64 image", runtime.GOARCH)
	}
	base := embed.Config{Library: c.ORTLibrary, LibrarySHA256: embed.LibrarySHA256AMD64, Threads: c.EmbedThreads}
	tc, cc := base, base
	tc.Spec, tc.ModelDir = embed.TextModel, c.ModelDir
	cc.Spec, cc.ModelDir = embed.CodeModel, c.CodeModelDir
	if text, err = embed.OpenONNX(tc); err != nil {
		return nil, nil, err
	}
	if code, err = embed.OpenONNX(cc); err != nil {
		_ = text.Close()
		return nil, nil, err
	}
	return text, code, nil
}

func checkConfig(w io.Writer) int {
	var c settings.Config
	return configCheck(w, func() (err error) { c, err = load(); return err },
		func() error {
			if c.Kit.DataDir == "" {
				return nil
			}
			probe := filepath.Join(c.Kit.DataDir, ".codeatlas-write-check")
			if err := os.WriteFile(probe, nil, 0o600); err != nil {
				return fmt.Errorf("ATLAS_DATA_DIR %s is not writable: %w", c.Kit.DataDir, err)
			}
			return os.Remove(probe)
		},
		func() error {
			if c.Kit.DataDir == "" {
				return nil
			}
			path := filepath.Join(c.Kit.DataDir, sqlite.DBFile)
			st, err := sqlite.Check(context.Background(), path)
			if err != nil {
				return fmt.Errorf("database %s: %w", path, err)
			}
			switch st {
			case sqlitex.StateForeign:
				return fmt.Errorf("database %s was not created by CodeAtlas; start on an empty data directory", path)
			case sqlitex.StateNewer:
				return fmt.Errorf("database %s was written by a newer CodeAtlas; run that version or restore a backup", path)
			}
			_, _ = fmt.Fprintf(w, "database: %s\n", st)
			return nil
		},
		func() error {
			if c.ModelDir == "" {
				return nil
			}
			text, code, err := openModels(c)
			if err != nil {
				return err
			}
			return errors.Join(text.Close(), code.Close())
		})
}

func configCheck(w io.Writer, load func() error, extra ...func() error) int {
	failed := false
	errs := []error{load()}
	if errs[0] == nil {
		for _, f := range extra {
			errs = append(errs, f())
		}
	}
	for _, err := range errs {
		if err != nil {
			failed = true
			_, _ = fmt.Fprintln(w, err)
		}
	}
	if failed {
		return 1
	}
	_, _ = fmt.Fprintln(w, "ok")
	return 0
}

// healthcheck probes path on the loopback listener: liveness (healthz) or, with -ready, readiness (readyz).
func healthcheck(path string, stderr io.Writer) int {
	addr := os.Getenv("ATLAS_LISTEN_ADDR")
	if addr == "" {
		addr = "0.0.0.0:8443"
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "ATLAS_LISTEN_ADDR:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+path, nil) //nolint:gosec // loopback only; the port comes from the operator's setting
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // loopback probe
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = fmt.Fprintln(stderr, path+":", resp.Status)
		return 1
	}
	return 0
}

func serve(logw io.Writer) error {
	c, err := load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var embedder, coder embed.Embedder // nil interfaces when the models are unusable
	text, code, model := openModels(c)
	if model == nil {
		embedder, coder = text, code
		defer func() { _, _ = text.Close(), code.Close() }()
	}
	a, err := app.Build(ctx, c, app.Options{Log: logw, Web: webui.FS(), Embedder: embedder, CodeEmbedder: coder,
		Ready: []func(context.Context) error{func(context.Context) error { return model }}})
	if err != nil {
		return err
	}
	defer func() { _ = a.Close() }()
	if model != nil {
		a.Log.Error("an embedding model is unusable; the service is not ready", "error", model)
	}
	for _, w := range c.Warnings {
		a.Log.Warn(w)
	}
	a.Log.Info("settings", "effective", c.Effective())

	srv := &http.Server{Addr: c.Kit.ListenAddr, Handler: a.Handler, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 60 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	a.Log.Info("listening", "addr", c.Kit.ListenAddr, "public_url", c.Kit.PublicURL.String())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// operate runs backup or restore against the configured data directory.
func operate(cmd, file string, stderr io.Writer) int {
	c, err := load()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	if cmd == "backup" {
		err = app.Backup(ctx, c, file)
	} else {
		err = app.Restore(ctx, c, file)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_, _ = fmt.Fprintf(stderr, "%s done: %s\n", cmd, file)
	return 0
}
