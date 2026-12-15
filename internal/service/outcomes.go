package service

import (
	"context"
	"encoding/json"
	"math"
	"strings"

	"codeatlas/internal/domain"
)

// What the service learns from the agent's decisions. It is read from what the agent does next, never from a
// report: a search is logged with its results (label, matched channels and rank in every channel of each), a
// get_symbol call with the entry it opened, and when a file is written the member's recent searches are linked to
// what came of them (linkEdit). The outcome is kept with the search, longer than other requests.

// rejected is a strong or related result of a search that ended in new code: a wrong label or a duplicate.
type rejected struct {
	FQN      string         `json:"fqn"`
	Library  string         `json:"library,omitempty"`
	Rank     int            `json:"rank"`
	Match    string         `json:"match"`
	Channels map[string]any `json:"channels,omitempty"` // the channels that matched, with their label
	Ranks    map[string]any `json:"ranks,omitempty"`    // its rank in every channel
	Read     bool           `json:"read"`               // opened with get_symbol before the write
}

// outcomeDetail is the detail of an outcome (search_outcomes.detail).
type outcomeDetail struct {
	Score       float64        `json:"score,omitempty"`    // created: how well the new entry answers the search
	Rank        int            `json:"rank,omitempty"`     // used: the used result's place in the returned list
	Match       string         `json:"match,omitempty"`    // used: its label
	Channels    map[string]any `json:"channels,omitempty"` // used: the channels that matched
	Ranks       map[string]any `json:"ranks,omitempty"`    // used: its rank in every channel
	Read        bool           `json:"read,omitempty"`     // used: it was opened before the write
	Reads       []string       `json:"reads,omitempty"`    // the results opened before the write
	StrongShown bool           `json:"strong_shown,omitempty"`
	Rejected    []rejected     `json:"rejected,omitempty"` // created: the strong and related results
}

// MaxOutcomes bounds the outcomes read for a project's numbers; MaxRejections the rejections listed.
const (
	MaxOutcomes   = 5000
	MaxRejections = 50
)

// RejectionView is a search that ended in new code although it had strong or related results, for a person to
// review: only a look at the case tells a bad label from a bad decision.
type RejectionView struct {
	At       int64      `json:"at"`
	Query    string     `json:"query"`
	Sketch   string     `json:"sketch,omitempty"` // the head of the code sketch
	Created  string     `json:"created"`          // the entry that was written instead
	Rejected []rejected `json:"rejected"`
}

// OutcomesView are a member's searches with a known outcome in a project, in numbers, and the rejections.
type OutcomesView struct {
	Searches int `json:"searches"` // searches with a known outcome
	Used     int `json:"used"`     // the new code calls one of the results
	Created  int `json:"created"`  // a new entry answers the search
	// ReuseRate is used / searches; null without searches.
	ReuseRate *float64 `json:"reuse_rate"`
	// StrongShown counts the searches that showed a strong result, StrongUsed those of them where a strong result
	// was used; StrongUsedShare is their ratio (null without any).
	StrongShown     int      `json:"strong_shown"`
	StrongUsed      int      `json:"strong_used"`
	StrongUsedShare *float64 `json:"strong_used_share"`
	// UsedReadFirst counts the used results that were opened with get_symbol before the write (firm links).
	UsedReadFirst int `json:"used_read_first"`
	// UsedByChannel counts, per channel, the used results that channel had ranked: which channels find what gets used.
	UsedByChannel map[string]int `json:"used_by_channel"`
	// RejectedRead and RejectedUnread count rejected results by whether they were opened before the write.
	RejectedRead   int             `json:"rejected_read"`
	RejectedUnread int             `json:"rejected_unread"`
	Rejections     []RejectionView `json:"rejections"`
	RetentionDays  int             `json:"retention_days"`
}

func share(n, of int) *float64 {
	if of == 0 {
		return nil
	}
	v := math.Round(1000*float64(n)/float64(of)) / 1000
	return &v
}

func outcomesView(rows []domain.Outcome, retention int) OutcomesView {
	v := OutcomesView{UsedByChannel: map[string]int{}, Rejections: []RejectionView{}, RetentionDays: retention}
	for _, o := range rows {
		var d outcomeDetail
		_ = json.Unmarshal([]byte(o.Detail), &d)
		v.Searches++
		if d.StrongShown {
			v.StrongShown++
		}
		switch o.Outcome {
		case "used":
			v.Used++
			if d.Match == "strong" {
				v.StrongUsed++
			}
			if d.Read {
				v.UsedReadFirst++
			}
			for ch := range d.Ranks {
				v.UsedByChannel[ch]++
			}
		case "created":
			v.Created++
			for _, r := range d.Rejected {
				if r.Read {
					v.RejectedRead++
				} else {
					v.RejectedUnread++
				}
			}
			if len(d.Rejected) > 0 && len(v.Rejections) < MaxRejections {
				var args struct {
					Code string `json:"code"`
				}
				_ = json.Unmarshal([]byte(o.Args), &args)
				head, _, _ := strings.Cut(strings.TrimSpace(args.Code), "{")
				v.Rejections = append(v.Rejections, RejectionView{At: o.SearchedAt, Query: o.Query,
					Sketch: cutRunes(strings.TrimSpace(head), 200), Created: o.FQN, Rejected: d.Rejected})
			}
		}
	}
	v.ReuseRate, v.StrongUsedShare = share(v.Used, v.Searches), share(v.StrongUsed, v.StrongShown)
	return v
}

// Outcomes are m's own searches with a known outcome in a project they may use: the numbers and the rejections.
// They are the member's own history, like the request history: nobody else's searches are counted or shown.
func (p *Projects) Outcomes(ctx context.Context, m domain.Member, id int64) (OutcomesView, error) {
	if _, err := p.visibleProject(ctx, m, id); err != nil {
		return OutcomesView{}, err
	}
	rows, err := p.St.Outcomes(ctx, m.ID, id, MaxOutcomes)
	if err != nil {
		return OutcomesView{}, err
	}
	return outcomesView(rows, p.OutcomeDays), nil
}
