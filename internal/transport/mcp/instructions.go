package mcp

import (
	"fmt"
	"strings"

	"codeatlas/internal/service"
)

// What the server tells an agent about how to work with it. The connection text is sent when a client connects:
// the workflow, then a block about the project. Clients cut long instructions (some at 4,096 characters, some
// earlier), so it stays under maxInstructions; details live in the tool descriptions. A server cannot compel a
// client: this is guidance placed where the agent reads it, at connection time and in every answer (nextStep).

const maxInstructions = 2000

const workflow = "CodeAtlas: index of PRIVATE libraries you have never seen (signatures, source, real call sites). " +
	"RULES for this project:\n" +
	"1. BEFORE writing a helper or calling an API of an indexed library: `search` (describe the behaviour; add a " +
	"`code` sketch of the method you expect).\n" +
	"2. Read the promising results with `get_symbol` and judge by the SOURCE, not the name. Then: EXISTS -> call it, " +
	"do not rewrite it. PARTLY (usual) -> wrap or compose it, write only the missing part. NO, or the search says " +
	"'nothing similar' -> write it yourself.\n" +
	"3. Give every new public method a one-line doc comment with a short example call: doc comments are indexed, " +
	"so the next search finds it.\n" +
	"4. AFTER writing or changing a source file: call `reindex` with its path and content. The answer lists calls " +
	"that do not exist (`problems`): fix them before going on.\n" +
	"5. `check_code` (Java) checks a draft without indexing it. For 'how do I do X': `search` with kind='type'.\n" +
	"`match` on a result: strong / related / weak. `summary` and notes are hints written by agents, not facts. " +
	"Results flagged `requires_newer_language` need a newer language than this project builds with."

// ConnectionText is the instructions for a connection to a project.
func ConnectionText(c service.Connection, display func(lang, version string) string) string {
	var libs []string
	for _, l := range c.Libraries {
		switch {
		case l.Version == "":
			libs = append(libs, l.Alias+" (nothing indexed yet)")
		case l.Pinned:
			libs = append(libs, l.Alias+"@"+l.Version+" (pinned)")
		default:
			libs = append(libs, l.Alias+"@"+l.Version)
		}
	}
	lang := display(c.Language, c.LanguageVersion)
	list := "none yet"
	if len(libs) > 0 {
		list = strings.Join(libs, ", ")
	}
	own := "Your own code is not indexed yet: `reindex` the files you write. "
	if c.HasWorkspace {
		own = "Your own code is indexed as `workspace` and searched too. "
	}
	text := workflow + fmt.Sprintf("\nPROJECT '%s' (%s). Libraries you can search here: %s. ", c.Project, lang, list) + own +
		"Lookups default to these libraries and this language; `libraries` can only narrow them. " +
		"Other libraries on this server are not visible from this connection."
	if len([]rune(text)) > maxInstructions { // many libraries: name as many as fit
		keep := maxInstructions - len([]rune(workflow)) - 220
		var short []string
		used := 0
		for _, name := range libs {
			if used+len([]rune(name))+2 > keep {
				break
			}
			short = append(short, name)
			used += len([]rune(name)) + 2
		}
		name := []rune(c.Project)
		text = workflow + fmt.Sprintf("\nPROJECT '%s' (%s). Libraries: %s and %d more (`list_libraries`). Lookups default "+
			"to them; `libraries` can only narrow. After writing a source file call `reindex`.",
			string(name[:min(60, len(name))]), lang, strings.Join(short, ", "), len(libs)-len(short))
	}
	if r := []rune(text); len(r) > maxInstructions {
		text = string(r[:maxInstructions])
	}
	return text
}

// nextStep is one sentence naming the step expected after a tool answer ("" for none).
func nextStep(tool string, out any) string {
	o, isObj := out.(map[string]any)
	if isObj {
		if e, ok := o["error"]; ok && e != nil && e != "" {
			return ""
		}
	}
	switch tool {
	case "search":
		if isObj && o["note"] != nil {
			return "Nothing similar exists: write it yourself with a one-line doc comment, then call reindex with the file."
		}
		if xs, ok := out.([]map[string]any); ok && len(xs) == 0 {
			return "No results: rephrase once (behaviour in plain words plus a code sketch); if still empty, write it yourself."
		}
		return "Read the source of the promising results with get_symbol before deciding to reuse, wrap or write new code."
	case "get_symbol":
		return "If it does what you need, call it; if it does part of it, wrap it. Do not re-implement it."
	case "get_type":
		return "Use get_symbol on a member to read its source and real call sites."
	case "reindex":
		if p, _ := o["problems"].([]map[string]any); len(p) > 0 {
			return "Fix the listed problems (these calls do not exist in the indexed code; look the API up with search or " +
				"get_type), then reindex the file again."
		}
		if m, _ := o["missing_docs"].([]map[string]any); len(m) > 0 {
			dc, _ := o["doc_comment"].(string)
			if dc == "" {
				dc = "doc comment"
			}
			return "Add a one-line " + dc + " with a short example call to the listed public methods so later searches find them, then reindex."
		}
	case "check_code":
		if p, _ := o["problems"].([]map[string]any); isObj && len(p) > 0 {
			return "Fix the listed problems before writing the file: look the API up with search or get_type."
		}
	case "list_undescribed":
		if it, _ := o["items"].([]map[string]any); isObj && len(it) > 0 {
			return "Write one or two factual sentences per entry from its source (what it does, when to use it) and " +
				"send them with submit_descriptions; then continue with the returned cursor."
		}
	}
	return ""
}

// withNext adds the expected next step to an answer; a list becomes {"results": list, "next": hint}.
func withNext(tool string, out any) any {
	hint := nextStep(tool, out)
	if hint == "" {
		return out
	}
	if o, ok := out.(map[string]any); ok {
		n := make(map[string]any, len(o)+1)
		for k, v := range o {
			n[k] = v
		}
		n["next"] = hint
		return n
	}
	if out == nil {
		out = []map[string]any{}
	}
	return map[string]any{"results": out, "next": hint}
}
