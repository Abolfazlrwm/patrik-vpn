package vpn

import (
	"math"
	"sort"
	"time"
)

// Candidate is a server considered for automatic selection.
type Candidate struct {
	ServerID      string
	CountryCode   string
	Region        string
	Tier          string
	Online        bool
	Maintenance   bool
	LoadPercent   float64
	AtCapacity    bool
	Protocols     []string
	HeartbeatAge  time.Duration
	LatencyMS     *float64 // measured by the client; nil if unknown
	LatencyFailed bool     // client could not reach the server at all
}

// Preference expresses user/client intent.
type Preference struct {
	Protocol    string
	CountryCode string
	Region      string
	PremiumPlan bool
}

// ScoreBreakdown explains a recommendation.
type ScoreBreakdown struct {
	ServerID  string  `json:"server_id"`
	Score     float64 `json:"score"`
	Latency   float64 `json:"latency"`
	Load      float64 `json:"load"`
	Stability float64 `json:"stability"`
	Geo       float64 `json:"geo"`
	Excluded  string  `json:"excluded,omitempty"`
}

// Weights of the score components (sum to 1 before the geo bonus).
const (
	wLatency   = 0.55
	wLoad      = 0.30
	wStability = 0.15
)

// Score computes a 0..~115 score (higher is better). Excluded candidates get
// a reason and score 0. Distance alone never decides: measured latency and
// load dominate; geography is only a tie-breaking bonus.
func Score(c Candidate, pref Preference) ScoreBreakdown {
	b := ScoreBreakdown{ServerID: c.ServerID}
	switch {
	case !c.Online:
		b.Excluded = "offline"
	case c.Maintenance:
		b.Excluded = "maintenance"
	case c.AtCapacity:
		b.Excluded = "at_capacity"
	case c.Tier == "premium" && !pref.PremiumPlan:
		b.Excluded = "plan"
	case pref.Protocol != "" && !contains(c.Protocols, pref.Protocol):
		b.Excluded = "protocol_unsupported"
	case c.LatencyFailed:
		b.Excluded = "unreachable"
	}
	if b.Excluded != "" {
		return b
	}
	if c.LatencyMS != nil {
		// 10 ms → 100, 300 ms → 0, linear in between.
		b.Latency = 100 * clamp(1-(*c.LatencyMS-10)/290, 0, 1)
	} else {
		b.Latency = 35 // unknown latency is treated as mediocre, not good
	}
	load := clamp(c.LoadPercent, 0, 100)
	b.Load = 100 * math.Pow(1-load/100, 1.5) // penalize heavily loaded servers progressively
	switch {
	case c.HeartbeatAge <= 30*time.Second:
		b.Stability = 100
	case c.HeartbeatAge <= 60*time.Second:
		b.Stability = 60
	default:
		b.Stability = 20
	}
	if pref.CountryCode != "" && pref.CountryCode == c.CountryCode {
		b.Geo = 15
	} else if pref.Region != "" && pref.Region == c.Region {
		b.Geo = 5
	}
	b.Score = round2(wLatency*b.Latency + wLoad*b.Load + wStability*b.Stability + b.Geo)
	b.Latency, b.Load = round2(b.Latency), round2(b.Load)
	return b
}

// Rank scores candidates and returns eligible ones best-first followed by
// excluded ones.
func Rank(cands []Candidate, pref Preference) []ScoreBreakdown {
	out := make([]ScoreBreakdown, 0, len(cands))
	for _, c := range cands {
		out = append(out, Score(c, pref))
	}
	sort.SliceStable(out, func(i, j int) bool {
		ei, ej := out[i].Excluded != "", out[j].Excluded != ""
		if ei != ej {
			return !ei
		}
		return out[i].Score > out[j].Score
	})
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func round2(v float64) float64 { return math.Round(v*100) / 100 }
