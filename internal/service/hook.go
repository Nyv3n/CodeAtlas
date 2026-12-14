package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// The editor hook: a client script posts the hook event of a file the agent just wrote (and the file); the file is
// indexed into the member's working copy of the project and checked. Input the server cannot use is answered with a
// hint for the person, never with an error that would disturb the agent.

// HookEvent is the part of a Claude Code hook event the server reads.
type HookEvent struct {
	CWD       string `json:"cwd"`
	ToolInput struct {
		FilePath string `json:"file_path"`
	} `json:"tool_input"`
}

// HookHint is input the hook could not use; the message is safe to show to the person.
type HookHint string

func (h HookHint) Error() string { return string(h) }

// HookPath is the file's path relative to the working directory of the event, with forward slashes; paths outside
// it are refused. Windows paths compare without regard to case, as Windows does.
func HookPath(filePath, cwd string) (string, error) {
	if strings.TrimSpace(filePath) == "" {
		return "", HookHint("CodeAtlas: the hook event names no file (tool_input.file_path); nothing was indexed.")
	}
	p := strings.ReplaceAll(filePath, `\`, "/")
	c := strings.TrimRight(strings.ReplaceAll(cwd, `\`, "/"), "/")
	windows := len(p) > 1 && p[1] == ':' || len(c) > 1 && c[1] == ':'
	absolute := strings.HasPrefix(p, "/") || len(p) > 1 && p[1] == ':'
	rel := p
	if absolute {
		pp, cc := p, c+"/"
		if windows {
			pp, cc = strings.ToLower(pp), strings.ToLower(cc)
		}
		if c == "" || !strings.HasPrefix(pp, cc) {
			return "", HookHint("CodeAtlas: " + filePath + " lies outside the project folder (" + cwd + "); nothing was indexed.")
		}
		rel = p[len(cc):]
	}
	out, err := CheckPath(rel)
	if err != nil {
		return "", HookHint("CodeAtlas: " + filePath + " lies outside the project folder (" + cwd + "); nothing was indexed.")
	}
	return out, nil
}

// Hook indexes the file of a hook event into the member's working copy of the project (or removes it) and answers
// what reindex found. A nil file without deleted indexes nothing.
func (r *Retrieval) Hook(ctx context.Context, c Caller, event []byte, file *string, deleted bool) (map[string]any, error) {
	var ev HookEvent
	if err := json.Unmarshal(event, &ev); err != nil {
		return nil, HookHint("CodeAtlas: the hook event is not the JSON Claude Code sends; nothing was indexed.")
	}
	path, err := HookPath(ev.ToolInput.FilePath, ev.CWD)
	if err != nil {
		return nil, err
	}
	var files, gone []any
	switch {
	case deleted:
		gone = []any{path}
	case file == nil:
		return nil, HookHint("CodeAtlas: the hook sent no content for " + path + " (the script could not read it); nothing was indexed.")
	default:
		files = []any{map[string]any{"path": path, "content": *file}}
	}
	c.Channel = "hook"
	out, err := r.Reindex(ctx, c, files, gone, "", "", "hook")
	if err != nil {
		return nil, err
	}
	o, _ := out.(map[string]any)
	if o == nil {
		return nil, errors.New("hook: reindex answered no object")
	}
	return o, nil
}
