package rest

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/service"
)

// Hook serves the editor hook: POST /api/v1/hook/p/{slug}/file with a connection credential of that project, a
// multipart form of the hook event (hook), the written file (file) or deleted=1. The answer is Claude Code hook
// output: a block with the problems found, a hint about missing documentation, a systemMessage when the input could
// not be used, or {}.
type Hook struct {
	R      *service.Retrieval
	FileMB int
}

// Register mounts the route.
func (h Hook) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "POST /api/v1/hook/p/{slug}/file", handleLimit(int64(h.FileMB+1)<<20, h.file))
}

// maxHookLines bounds the problems listed in a block.
const maxHookLines = 12

func (h Hook) file(w http.ResponseWriter, r *http.Request) error {
	p, ok := httpx.PrincipalFrom(r.Context())
	cr, isCred := domain.Credential{}, false
	if ok && p != nil && p.Kind == httpx.KindApp {
		cr, isCred = p.App.(domain.Credential)
	}
	if !isCred || cr.Kind != domain.CredentialConnection || cr.ProjectID == nil {
		return errIndexing
	}
	project, err := h.R.ProjectOf(r.Context(), p.AccountID, r.PathValue("slug"))
	if err != nil || project != *cr.ProjectID {
		return errIndexing // another project's credential looks like a wrong one
	}
	event, file, deleted, err := hookForm(r)
	if err != nil {
		return err
	}
	out, err := h.R.Hook(r.Context(), service.Caller{AccountID: p.AccountID, ProjectID: project, Channel: "hook"}, event, file, deleted)
	var hint service.HookHint
	switch {
	case errors.As(err, &hint):
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"systemMessage": string(hint)})
		return nil
	case errors.Is(err, service.ErrNoScope):
		return errIndexing
	case err != nil:
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, hookOutput(event, out))
	return nil
}

var errHookForm = &httpx.Error{Code: "bad-request", Field: "hook", Rule: "multipart",
	Detail: "Send a multipart form with the hook event (hook) and the file (file).", Suggestion: "use the CodeAtlas hook scripts"}

// hookForm reads the hook event, the file (nil when absent) and the deleted flag.
func hookForm(r *http.Request) ([]byte, *string, bool, error) {
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" {
		return nil, nil, false, errHookForm
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	var event []byte
	var file *string
	deleted := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return nil, nil, false, tooLarge()
			}
			return nil, nil, false, errHookForm
		}
		data, err := io.ReadAll(part)
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return nil, nil, false, tooLarge()
			}
			return nil, nil, false, errHookForm
		}
		switch part.FormName() {
		case "hook":
			event = data
		case "file":
			s := decodeText(data)
			file = &s
		case "deleted":
			deleted = strings.TrimSpace(string(data)) == "1"
		}
	}
	if event == nil {
		return nil, nil, false, errHookForm
	}
	return event, file, deleted, nil
}

func tooLarge() error {
	return &httpx.Error{Code: "payload-too-large", Field: "file", Rule: "file-size", Detail: "The file is larger than allowed.",
		Suggestion: "files over the size limit are not indexed"}
}

// decodeText reads bytes as UTF-8, invalid bytes replaced.
func decodeText(b []byte) string { return strings.ToValidUTF8(string(b), "�") }

// hookOutput turns what reindex found into Claude Code PostToolUse hook output. One answer carries everything:
// calls that do not exist block the agent; entries without a doc comment, or with one too long to embed whole, are
// listed in the same answer (as added context when nothing blocks).
func hookOutput(event []byte, out map[string]any) map[string]any {
	if out["error"] != nil {
		return map[string]any{"systemMessage": fmt.Sprintf("CodeAtlas: %v", out["error"])}
	}
	var ev service.HookEvent
	_ = jsonUnmarshal(event, &ev)
	name := path.Base(strings.ReplaceAll(ev.ToolInput.FilePath, `\`, "/"))
	var lines []string
	problems := objs(out["problems"])
	if len(problems) > 0 {
		lines = append(lines, fmt.Sprintf("CodeAtlas found %d problem(s) in %s:", len(problems), name))
		for _, p := range problems[:min(maxHookLines, len(problems))] {
			line := fmt.Sprintf("- line %v: %v", p["line"], p["problem"])
			for _, k := range []string{"did_you_mean", "suggest", "exists_in_other_versions"} {
				if v, ok := p[k]; ok && v != nil && fmt.Sprint(v) != "" && fmt.Sprint(v) != "[]" {
					line += " (did you mean: " + listText(v) + ")"
					break
				}
			}
			lines = append(lines, line)
		}
	}
	doc := fmt.Sprint(out["doc_comment"])
	if missing := objs(out["missing_docs"]); len(missing) > 0 {
		lines = append(lines, fmt.Sprintf("CodeAtlas: no %[3]s on %[1]d method(s) or type(s) in %[2]s (a %[3]s looks like %[4]v):", len(missing), name, doc, out["doc_example"]))
		for _, m := range missing[:min(maxHookLines, len(missing))] {
			lines = append(lines, fmt.Sprintf("- %v", m["entry"]))
		}
	}
	if long := objs(out["long_docs"]); len(long) > 0 {
		lines = append(lines, fmt.Sprintf("CodeAtlas: %d %s(s) in %s are too long to be searchable whole:", len(long), doc, name))
		for _, m := range long[:min(maxHookLines, len(long))] {
			lines = append(lines, fmt.Sprintf("- %v (%v characters; key %v, content_hash %v)", m["entry"], m["length"], m["key"], m["content_hash"]))
		}
	}
	if len(lines) == 0 {
		return map[string]any{}
	}
	lines = append(lines, service.ReindexSteps(out)...)
	text := strings.Join(lines, "\n")
	if len(problems) > 0 {
		return map[string]any{"decision": "block", "reason": text}
	}
	return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUse", "additionalContext": text}}
}

func objs(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func listText(v any) string {
	switch x := v.(type) {
	case []string:
		return strings.Join(x, ", ")
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = fmt.Sprint(e)
		}
		return strings.Join(parts, ", ")
	}
	return fmt.Sprint(v)
}
