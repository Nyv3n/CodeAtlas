package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
	"codeatlas/internal/search"
)

// Linking a member's searches to what came of them (the feedback loop): when an edit is indexed, a recent search is
// linked to the entry the edit added that answers it ("created"), or to the search result the new code now uses
// ("used"). The outcome is recorded with the search. The search's query becomes an alias of the entry, joining its
// keyword text and embedded description (never an answer), only when the match is firm, because a wrong alias
// stays in the embedding:
//   - created is firm when the new entry has the sketch's name, or its name and doc comment hold at least
//     firmCreated of the query's words;
//   - used is firm when the result was in the returned list and the agent opened it with get_symbol before the
//     write, at any rank and with any label.
//
// A weaker link counts in the statistics and leaves the entry's description alone.
const (
	linkWindow   = 30 * time.Minute // searches older than this are not linked to an edit; reads count within it
	linkRecent   = 25               // at most this many of the newest searches are considered
	linkCreated  = 0.5              // share of the query's words an added entry must cover to count as its answer
	firmCreated  = 0.75             // share of the query's words for that link to be firm
	maxReported  = 20               // problems and documentation issues reported per file
	maxAddedShow = 50
)

var linkStop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`the a an to of and or for in on with is it that this from by as be are how do does i
		me my get set into at if its all any some new can should which what when method class function helper using use
		util utils value given e g`) {
		linkStop[w] = true
	}
}

func stem(w string) string {
	for _, suf := range []string{"ing", "ed", "es", "s"} {
		if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
			return w[:len(w)-len(suf)]
		}
	}
	return w
}

func words(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range linkWord.FindAllString(index.SplitIdent(text), -1) {
		if len(w) > 2 && !linkStop[w] {
			out[stem(w)] = true
		}
	}
	return out
}

type recentSearch struct {
	id      int64
	query   string
	code    string
	results []search.Obj
}

// createdScore is how well an added entry answers a search: 1 if the sketch named it, else the share of the query's
// content words found in the entry's owner, name and doc comment.
func createdScore(r recentSearch, a index.Added) float64 {
	if sk := search.ParseSketch(r.code, ""); sk != nil && sk.Name != "" && strings.EqualFold(sk.Name, a.Name) &&
		(a.Kind == "method" || a.Kind == "constructor") {
		return 1
	}
	q := words(r.query)
	if len(q) == 0 {
		return 0
	}
	e := words(a.Owner + " " + a.Name + " " + a.Javadoc)
	n := 0
	for w := range q {
		if e[w] {
			n++
		}
	}
	return float64(n) / float64(len(q))
}

func (s recentSearch) alias() string {
	if q := strings.TrimSpace(s.query); q != "" {
		return cutRunes(q, 200)
	}
	head, _, _ := strings.Cut(strings.TrimSpace(s.code), "{")
	return cutRunes(strings.TrimSpace(head), 200)
}

// linkEdit links the member's recent searches in the project to an edit indexed into library lib, and records each
// linked search's outcome. aliases maps the member's current scope (alias → library), so a "used" link lands only in
// a library they can read.
func (r *Retrieval) linkEdit(ctx context.Context, m domain.Member, project, lib int64, added []index.Added,
	references []string, aliases map[string]int64) ([]search.Obj, error) {
	now := r.now()
	since := now.Add(-linkWindow).UnixMilli()
	reqs, err := r.St.RecentSearches(ctx, m.ID, project, since, linkRecent)
	if err != nil {
		return nil, err
	}
	reads, err := r.St.Reads(ctx, m.ID, project, since)
	if err != nil {
		return nil, err
	}
	links := []search.Obj{}
	var cands []index.Added
	for _, a := range added {
		if a.Kind != "constructor" {
			cands = append(cands, a)
		}
	}
	refs := map[string]bool{}
	for _, x := range references {
		refs[x] = true
	}
	link := func(req recentSearch, lib int64, key, fqn, how string, score float64, firm bool) (bool, error) {
		return index.AddQueryLink(ctx, r.Index, r.Vectors, index.QueryLink{Request: req.id, Library: lib, Key: key, FQN: fqn,
			Query: req.alias(), How: how, Firm: firm, Score: score, Account: &m.ID, At: now})
	}
	for _, q := range reqs {
		var args struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal([]byte(q.Args), &args)
		req := recentSearch{id: q.ID, query: q.Query, code: args.Code}
		_ = json.Unmarshal([]byte(q.Results), &req.results)
		if req.query == "" && req.code == "" {
			continue
		}
		// what the agent opened after this search and before this write
		opened := map[string]bool{}
		for _, rd := range reads {
			if rd.At >= q.At {
				opened[rd.FQN] = true
			}
		}
		detail := outcomeDetail{}
		for i, res := range req.results {
			fqn, _ := res["fqn"].(string)
			label, _ := res["match"].(string)
			if opened[fqn] && !slices.Contains(detail.Reads, fqn) {
				detail.Reads = append(detail.Reads, fqn)
			}
			if label == "strong" {
				detail.StrongShown = true
			}
			if label == "strong" || label == "related" {
				libName, _ := res["library"].(string)
				channels, _ := res["channels"].(map[string]any)
				ranks, _ := res["ranks"].(map[string]any)
				detail.Rejected = append(detail.Rejected, rejected{FQN: fqn, Library: libName, Rank: i + 1, Match: label,
					Channels: channels, Ranks: ranks, Read: opened[fqn]})
			}
		}
		save := func(outcome, fqn string, firm bool, d outcomeDetail) {
			raw, _ := json.Marshal(d)
			_, _ = r.St.SaveOutcome(ctx, domain.Outcome{RequestID: q.ID, AccountID: m.ID, ProjectID: project, At: now.UnixMilli(),
				Outcome: outcome, FQN: fqn, Firm: firm, Detail: string(raw)}) // statistics never fail the edit
		}
		type scored struct {
			s float64
			a index.Added
		}
		var ss []scored
		for _, a := range cands {
			ss = append(ss, scored{createdScore(req, a), a})
		}
		slices.SortStableFunc(ss, func(x, y scored) int {
			switch {
			case x.s > y.s:
				return -1
			case x.s < y.s:
				return 1
			}
			return 0
		})
		if len(ss) > 0 && ss[0].s >= linkCreated {
			firm := ss[0].s >= firmCreated
			for _, x := range ss {
				if x.s < ss[0].s {
					break
				}
				ok, err := link(req, lib, x.a.Key, x.a.FQN, "created", x.s, firm)
				if err != nil {
					return nil, err
				}
				if ok {
					links = append(links, search.Obj{"query": req.alias(), "fqn": x.a.FQN, "how": "created",
						"score": math.Round(x.s*1000) / 1000, "alias": firm})
				}
			}
			d := detail // the search ended in new code: its strong and related results were passed over
			d.Score = math.Round(ss[0].s*1000) / 1000
			save("created", ss[0].a.FQN, firm, d)
			continue
		}
		type used struct {
			rank int
			res  search.Obj
			read bool
		}
		var us []used
		for i, res := range req.results {
			if f, _ := res["fqn"].(string); refs[f] {
				us = append(us, used{i + 1, res, opened[f]})
			}
		}
		member := func(u used) int {
			if k, _ := u.res["kind"].(string); k == "method" || k == "constructor" || k == "field" {
				return 0
			}
			return 1
		}
		slices.SortStableFunc(us, func(x, y used) int {
			if x.read != y.read { // a result the agent opened first is the one it decided on
				if x.read {
					return -1
				}
				return 1
			}
			if d := member(x) - member(y); d != 0 {
				return d
			}
			return x.rank - y.rank
		})
		for _, u := range us[:min(1, len(us))] {
			libName, _ := u.res["library"].(string)
			alias, _, _ := strings.Cut(libName, "@")
			target, ok := aliases[alias]
			if !ok {
				continue
			}
			fqn, _ := u.res["fqn"].(string)
			keys, err := r.Engine.KeysOf(ctx, target, fqn)
			if err != nil {
				return nil, err
			}
			for _, key := range keys {
				ok, err := link(req, target, key, fqn, "used", 1/float64(u.rank), u.read)
				if err != nil {
					return nil, err
				}
				if ok {
					links = append(links, search.Obj{"query": req.alias(), "fqn": fqn, "how": "used", "rank": u.rank, "alias": u.read})
				}
			}
			d := detail
			d.Rejected = nil // rejections are the results of a search that ended in new code
			d.Rank, d.Read = u.rank, u.read
			d.Match, _ = u.res["match"].(string)
			d.Channels, _ = u.res["channels"].(map[string]any)
			d.Ranks, _ = u.res["ranks"].(map[string]any)
			save("used", fqn, u.read, d)
		}
	}
	return links, nil
}

// Reindex indexes files the caller sends: without library into the member's working copy of the project, with
// library and version into that release (maintain right needed). The answer lists calls that do not exist in the
// indexed code (problems), and the public and protected methods, constructors and types of the sent files that have
// no doc comment (missing_docs) or one whose descriptive text is too long to embed whole (long_docs).
func (r *Retrieval) Reindex(ctx context.Context, c Caller, files, deleted []any, library, version, channel string) (any, error) {
	start := r.now()
	fail := func(err error) (any, error) {
		out, err := errObj(err)
		if err != nil {
			return nil, err
		}
		r.log(ctx, c, logged{tool: "reindex"}, out, 0, "")
		return out, nil
	}
	if c.ProjectID == 0 {
		return fail(search.InputError("indexing needs a project"))
	}
	if len(files) == 0 && len(deleted) == 0 {
		return fail(search.InputError("send `files` ([{path, content}]) and/or `deleted` ([path])"))
	}
	sent := map[string]string{}
	total := 0
	for _, x := range files {
		f, _ := x.(map[string]any)
		content, ok := f["content"].(string)
		if !ok {
			return fail(search.InputError("every file needs `path` and `content` (text)"))
		}
		path, err := CheckPath(f["path"])
		if err != nil {
			return fail(err)
		}
		if len(content) > r.Limits.FileMB<<20 {
			return fail(search.InputError(fmt.Sprintf("%s is larger than %d MB", path, r.Limits.FileMB)))
		}
		total += len(content)
		sent[path] = content
	}
	if total > r.Limits.BatchMB<<20 {
		return fail(search.InputError(fmt.Sprintf("more than %d MB in one call: send fewer files per call", r.Limits.BatchMB)))
	}
	var gone []string
	for _, p := range deleted {
		path, err := CheckPath(p)
		if err != nil {
			return fail(err)
		}
		gone = append(gone, path)
	}
	m, sc, err := r.scope(ctx, c)
	if err != nil {
		return nil, err
	}
	var lib int64
	var ver, language string
	switch {
	case library != "":
		e, err := r.libraryOf(ctx, sc, library, "")
		if err != nil {
			return fail(err)
		}
		lib, language = e.LibraryID, e.Language
		if e.Alias == domain.WorkspaceAlias {
			ver = domain.WorkspaceVersion
			break
		}
		ok, err := r.canMaintain(ctx, m, e.LibraryID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return fail(search.InputError(fmt.Sprintf("you may read %s but not index into it", e.Alias)))
		}
		ver = version
		if ver == "" {
			_, ver, _ = strings.Cut(library, "@")
		}
		if err := domain.CheckVersion(ver); err != nil {
			return fail(search.InputError(err.Error()))
		}
	default:
		language = sc.Language()
		if language == "" {
			language = "java"
		}
		if lib, language, err = r.workspace(ctx, m, c.ProjectID, language); err != nil {
			return nil, err
		}
		ver = domain.WorkspaceVersion
	}
	ext, ok := index.ForLanguage(language)
	if !ok {
		return fail(search.InputError(fmt.Sprintf("no extractor for %s", language)))
	}
	build, sources := map[string]string{}, map[string]string{}
	var skipped []string
	for p, t := range sent {
		switch {
		case index.IsBuildFile(p):
			build[p] = t
		case handles(ext, p):
			sources[p] = t
		default:
			skipped = append(skipped, p)
		}
	}
	slices.Sort(skipped)
	var removed []string
	for _, p := range gone {
		if handles(ext, p) {
			removed = append(removed, p)
		}
	}
	unlock := lockRelease(lib, ver) // read the release and write it back as one step
	all, err := index.ReleaseSources(ctx, r.Index.R, lib, ver)
	if err != nil {
		unlock()
		return nil, err
	}
	for p, t := range sources {
		all[p] = t
	}
	for _, p := range removed {
		delete(all, p)
	}
	rel := index.Release{Library: lib, Language: language, Version: ver, Sources: all, BuildFiles: build,
		Channel: channel, IndexedBy: &m.ID, Now: r.now}
	if len(build) == 0 {
		rel.BuildFiles = nil
	}
	report, err := index.WriteRelease(ctx, r.Index.Tx, rel)
	unlock()
	if err != nil {
		return nil, err
	}
	if _, err := index.EmbedMissing(ctx, r.Index, r.Vectors, lib); err != nil {
		return nil, err
	}
	_, now, err := r.scope(ctx, c) // the scope now includes what was just indexed
	if err != nil {
		return nil, err
	}
	problems, missing, long := []search.Obj{}, []search.Obj{}, []search.Obj{}
	var references []string
	paths := make([]string, 0, len(sources))
	for p := range sources {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, path := range paths {
		text := sources[path]
		if ext.Language() == "java" {
			res, err := r.Engine.CheckCode(ctx, now, text, search.Lookup{Language: language, LanguageVersion: sc.LanguageVersion()})
			var in search.InputError
			switch {
			case errors.As(err, &in):
			case err != nil:
				return nil, err
			default:
				if refs, ok := res["references"].([]string); ok {
					references = append(references, refs...)
				}
				ps, _ := res["problems"].([]search.Obj)
				for _, p := range ps[:min(maxReported, len(ps))] {
					o := search.Obj{"file": path}
					for k, v := range p {
						o[k] = v
					}
					problems = append(problems, o)
				}
			}
		}
	}
	issues, err := index.DocIssues(ctx, r.Index.R, lib, ver, paths)
	if err != nil {
		return nil, err
	}
	perFile := map[string]int{}
	for _, d := range issues {
		if perFile[d.File]++; perFile[d.File] > maxReported {
			continue
		}
		o := search.Obj{"file": d.File, "kind": d.Kind, "entry": d.Signature}
		if d.Missing {
			missing = append(missing, o)
			continue
		}
		o["key"], o["content_hash"], o["length"] = d.Key, d.ContentHash, d.Length
		long = append(long, o)
	}
	var links []search.Obj
	if len(problems) == 0 {
		aliases := map[string]int64{}
		for _, e := range now.Entries() {
			aliases[e.Alias] = e.LibraryID
		}
		links, _ = r.linkEdit(ctx, m, c.ProjectID, lib, report.Added, references, aliases) // never fails the edit
	}
	alias := domain.WorkspaceAlias
	for _, e := range sc.Entries() {
		if e.LibraryID == lib {
			alias = e.Alias
		}
	}
	addedNames := []string{}
	for _, a := range report.Added[:min(maxAddedShow, len(report.Added))] {
		addedNames = append(addedNames, a.FQN)
	}
	if skipped == nil {
		skipped = []string{}
	}
	out := search.Obj{"library": alias, "version": ver, "indexed": len(sources), "removed": len(removed), "skipped": skipped,
		"added_entries": addedNames, "problems": problems, "missing_docs": missing, "long_docs": long, "doc_comment": ext.DocComment(),
		"doc_example": ext.DocExample(), "language_version": report.LanguageVersion}
	if len(links) > 0 {
		out["linked_searches"] = links
	}
	r.log(ctx, c, logged{tool: "reindex", args: search.Obj{"files": len(sent)}}, search.Obj{"indexed": len(sources)},
		float64(r.now().Sub(start).Microseconds())/1000, "")
	return out, nil
}

func handles(ext index.Extractor, path string) bool {
	lower := strings.ToLower(path)
	for _, x := range ext.Extensions() {
		if strings.HasSuffix(lower, x) {
			return true
		}
	}
	return false
}

// workspace is the member's working copy of a project, created on first use; it answers its id and language.
func (r *Retrieval) workspace(ctx context.Context, m domain.Member, project int64, language string) (int64, string, error) {
	id, err := r.St.Workspace(ctx, project, m.ID)
	if err != nil {
		return 0, "", err
	}
	if id == 0 {
		err = r.St.InTx(ctx, func(tx *sql.Tx) error {
			var err error
			id, err = r.St.CreateWorkspace(ctx, tx, m.ID, project, language, r.now().UnixMilli())
			return err
		})
		if errors.Is(err, domain.ErrConflict) {
			id, err = r.St.Workspace(ctx, project, m.ID)
		}
		if err != nil {
			return 0, "", err
		}
	}
	lang, err := r.St.LibraryLanguage(ctx, id)
	return id, lang, err
}
