package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"codeatlas/internal/service"
)

// args reads a tool's arguments: missing ones take their defaults, unknown ones are ignored, a wrong type is an error
// naming the argument and the expected type.
type args struct {
	m   map[string]any
	err error
}

// argError is a problem with a tool's arguments.
type argError struct{ msg string }

func (e *argError) Error() string { return e.msg }

func parseArgs(raw json.RawMessage) args {
	a := args{m: map[string]any{}}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a.m); err != nil {
			a.err = &argError{"arguments must be a JSON object"}
		}
	}
	return a
}

func (a *args) fail(name, want string, required bool) {
	if a.err != nil {
		return
	}
	if required {
		a.err = &argError{fmt.Sprintf("argument %q is required (%s)", name, want)}
		return
	}
	a.err = &argError{fmt.Sprintf("argument %q must be %s", name, want)}
}

func (a *args) str(name, def string, required bool) string {
	v, ok := a.m[name]
	if !ok || v == nil {
		if required {
			a.fail(name, "a string", true)
		}
		return def
	}
	s, ok := v.(string)
	if !ok {
		a.fail(name, "a string", false)
	}
	return s
}

func (a *args) boolean(name string, def bool) bool {
	v, ok := a.m[name]
	if !ok || v == nil {
		return def
	}
	b, ok := v.(bool)
	if !ok {
		a.fail(name, "true or false", false)
	}
	return b
}

func (a *args) integer(name string, def int) int {
	v, ok := a.m[name]
	if !ok || v == nil {
		return def
	}
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1e9 {
		a.fail(name, "an integer", false)
		return def
	}
	return int(f)
}

func (a *args) strings(name string) []string {
	v, ok := a.m[name]
	if !ok || v == nil {
		return nil
	}
	xs, ok := v.([]any)
	if !ok {
		a.fail(name, "a list of strings", false)
		return nil
	}
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		s, ok := x.(string)
		if !ok {
			a.fail(name, "a list of strings", false)
			return nil
		}
		out = append(out, s)
	}
	return out
}

func (a *args) list(name string, required bool) []any {
	v, ok := a.m[name]
	if !ok || v == nil {
		if required {
			a.fail(name, "a list", true)
		}
		return nil
	}
	xs, ok := v.([]any)
	if !ok {
		a.fail(name, "a list", false)
	}
	return xs
}

func (a *args) lookup() service.LookupArgs {
	return service.LookupArgs{Libraries: a.strings("libraries"), Language: a.str("language", "", false),
		LanguageVersion: a.str("language_version", "", false)}
}

// result packs an answer as the Python era did: a list or a value of a tool with an output schema is structured
// ({"result": x}) with one text block per list element (or one for the value); other answers are one JSON text block.
func result(out any, structured bool) (*sdk.CallToolResult, error) {
	res := &sdk.CallToolResult{Content: []sdk.Content{}}
	block := func(v any) error {
		if s, ok := v.(string); ok {
			res.Content = append(res.Content, &sdk.TextContent{Text: s})
			return nil
		}
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		res.Content = append(res.Content, &sdk.TextContent{Text: string(b)})
		return nil
	}
	if structured {
		res.StructuredContent = map[string]any{"result": out}
		if xs, ok := out.([]map[string]any); ok {
			for _, x := range xs {
				if err := block(x); err != nil {
					return nil, err
				}
			}
			return res, nil
		}
	}
	return res, block(out)
}

func toolError(err error) *sdk.CallToolResult {
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: err.Error()}}}
}

// handler runs one tool for the caller of the request.
type handler func(ctx context.Context, a *args) (any, error)

func (s *session) tools() map[string]handler {
	r, c := s.r, s.caller
	return map[string]handler{
		"list_libraries": func(ctx context.Context, _ *args) (any, error) { return r.ListLibraries(ctx, c) },
		"search": func(ctx context.Context, a *args) (any, error) {
			sa := service.SearchArgs{Query: a.str("query", "", false), Signature: a.str("signature", "", false),
				Kind: a.str("kind", "", false), StaticOnly: a.boolean("static_only", false), Package: a.str("package", "", false),
				Limit: a.integer("limit", 10), Libraries: a.strings("libraries"), Code: a.str("code", "", false),
				Language: a.str("language", "", false), LanguageVersion: a.str("language_version", "", false)}
			if a.err != nil {
				return nil, a.err
			}
			out, _, err := r.Search(ctx, c, sa)
			return withNext("search", out), err
		},
		"get_symbol": func(ctx context.Context, a *args) (any, error) {
			fqn, src, l := a.str("fqn", "", true), a.boolean("include_source", true), a.lookup()
			if a.err != nil {
				return nil, a.err
			}
			out, err := r.GetSymbol(ctx, c, fqn, src, l)
			return withNext("get_symbol", out), err
		},
		"get_type": func(ctx context.Context, a *args) (any, error) {
			fqn, l := a.str("fqn", "", true), a.lookup()
			if a.err != nil {
				return nil, a.err
			}
			out, err := r.GetType(ctx, c, fqn, false, l)
			return withNext("get_type", out), err
		},
		"find_usages": func(ctx context.Context, a *args) (any, error) {
			fqn, limit, l := a.str("fqn", "", true), a.integer("limit", 8), a.lookup()
			if a.err != nil {
				return nil, a.err
			}
			return r.FindUsages(ctx, c, fqn, limit, l)
		},
		"check_code": func(ctx context.Context, a *args) (any, error) {
			code, l := a.str("code", "", true), a.lookup()
			if a.err != nil {
				return nil, a.err
			}
			out, err := r.CheckCode(ctx, c, code, l)
			return withNext("check_code", out), err
		},
		"symbol_history": func(ctx context.Context, a *args) (any, error) {
			fqn, libs := a.str("fqn", "", true), a.strings("libraries")
			if a.err != nil {
				return nil, a.err
			}
			return r.SymbolHistory(ctx, c, fqn, libs)
		},
		"diff_versions": func(ctx context.Context, a *args) (any, error) {
			lib, from, to := a.str("library", "", true), a.str("from_version", "", true), a.str("to_version", "", true)
			if a.err != nil {
				return nil, a.err
			}
			return r.DiffVersions(ctx, c, lib, from, to)
		},
		"add_note": func(ctx context.Context, a *args) (any, error) {
			fqn, text := a.str("fqn", "", true), a.str("text", "", true)
			versions, lib := a.str("versions", "*", false), a.str("library", "", false)
			if a.err != nil {
				return nil, a.err
			}
			return r.AddNote(ctx, c, fqn, text, versions, lib)
		},
		"memory_block": func(ctx context.Context, _ *args) (any, error) {
			return r.MemoryBlock(ctx, c)
		},
		"reindex": func(ctx context.Context, a *args) (any, error) {
			files, deleted := a.list("files", false), a.list("deleted", false)
			lib, ver := a.str("library", "", false), a.str("version", "", false)
			if a.err != nil {
				return nil, a.err
			}
			out, err := r.Reindex(ctx, c, files, deleted, lib, ver, "agent")
			return withNext("reindex", out), err
		},
		"list_undescribed": func(ctx context.Context, a *args) (any, error) {
			lib, limit, cursor := a.str("library", "", true), a.integer("limit", 20), a.integer("cursor", 0)
			if a.err != nil {
				return nil, a.err
			}
			out, err := r.ListUndescribed(ctx, c, lib, limit, int64(cursor))
			return withNext("list_undescribed", out), err
		},
		"submit_descriptions": func(ctx context.Context, a *args) (any, error) {
			lib, raw := a.str("library", "", true), a.list("items", true)
			if a.err != nil {
				return nil, a.err
			}
			items := make([]map[string]any, 0, len(raw))
			for _, x := range raw {
				m, _ := x.(map[string]any)
				items = append(items, m)
			}
			return r.SubmitDescriptions(ctx, c, lib, items, "")
		},
		"indexing_guide": func(context.Context, *args) (any, error) { return IndexingGuide(s.publicURL, s.limits), nil },
	}
}
