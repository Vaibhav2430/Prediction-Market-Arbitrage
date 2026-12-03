package shortlist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/kalshi"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/polymarket"
	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/registry"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
)

type Services struct {
	Capture        func(context.Context, Pair) (registry.Snapshot, error)
	Clarifications func(context.Context, string, string, int, int) (polymarket.ClarificationPage, error)
	Document       func(context.Context, string) ([]byte, error)
}

func NewServices() Services {
	gamma, kal, terms := polymarket.NewClient(), kalshi.NewClient(), registry.NewTermsClient()
	return Services{Capture: func(ctx context.Context, p Pair) (registry.Snapshot, error) {
		if p.Family == "sports_game" {
			return captureNBA(ctx, p, gamma, kal, terms)
		}
		s, _, _, e := registry.Capture(ctx, gamma, kal, terms, p.PolymarketID, p.KalshiTicker)
		return s, e
	}, Clarifications: gamma.FetchClarifications, Document: NewDocumentClient().Read}
}

type DocumentClient struct{ client *http.Client }

func NewDocumentClient() *DocumentClient {
	return &DocumentClient{client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !AllowedDocument(req.URL.String()) {
			return fmt.Errorf("untrusted reference redirect")
		}
		return nil
	}}}
}
func (c *DocumentClient) Read(ctx context.Context, address string) ([]byte, error) {
	if !AllowedDocument(address) {
		return nil, fmt.Errorf("reference must use an allowed official document URL")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if e != nil {
		return nil, e
	}
	resp, e := c.client.Do(req)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reference HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if e != nil {
		return nil, e
	}
	if len(b) == 0 || len(b) > maxBytes {
		return nil, fmt.Errorf("reference empty or exceeds 4 MiB")
	}
	u, _ := url.Parse(address)
	if strings.HasSuffix(u.Path, ".pdf") && !strings.HasPrefix(string(b), "%PDF-") {
		return nil, fmt.Errorf("reference is not a PDF")
	}
	return b, nil
}

type Document struct {
	DocumentSpec
	SHA256 string `json:"sha256,omitempty"`
	Bytes  int    `json:"bytes"`
	Text   string `json:"text,omitempty"`
	Error  string `json:"error,omitempty"`
}
type Result struct {
	Rank           int                            `json:"rank"`
	Pair           Pair                           `json:"pair"`
	Status         string                         `json:"status"`
	Fingerprint    string                         `json:"evidence_fingerprint"`
	Snapshot       *registry.Snapshot             `json:"current_snapshot,omitempty"`
	Clarifications []polymarket.ClarificationPage `json:"clarifications"`
	Checks         []Check                        `json:"checks"`
	Aligned        int                            `json:"aligned_review_dimensions"`
	Conflicts      int                            `json:"conflicting_review_dimensions"`
	Unresolved     int                            `json:"unresolved_review_dimensions"`
	Errors         []string                       `json:"collection_errors"`
	Warnings       []string                       `json:"warnings"`
}
type Report struct {
	Mode        string     `json:"mode"`
	Scope       string     `json:"scope"`
	GeneratedAt time.Time  `json:"generated_at"`
	Note        string     `json:"note"`
	Documents   []Document `json:"reference_documents"`
	Results     []Result   `json:"results"`
}

func digest(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func EvidenceFingerprint(pair Pair, snapshot *registry.Snapshot, pages []polymarket.ClarificationPage, docs []Document) string {
	// Raw document text and fetch times are excluded, but every selected URL,
	// document hash, snapshot field and returned clarification record is bound.
	type identity struct{ ID, URL, Note, SHA256 string }
	refs := []identity{}
	for _, d := range docs {
		refs = append(refs, identity{d.ID, d.URL, d.Note, d.SHA256})
	}
	base := digest(struct {
		Version              int
		ID, Family, Relation string
		Snapshot             *registry.Snapshot
		Clarifications       []polymarket.ClarificationPage
		References           []identity
	}{1, pair.ID, pair.Family, pair.Relation, snapshot, pages, refs})
	if pair.NBAMapping != nil {
		return digest(struct {
			Version int
			Base    string
			Mapping *matching.NBAOutcomeMapping
		}{2, base, pair.NBAMapping})
	}
	return base
}
func Collect(ctx context.Context, cfg Config, services Services, maxPages int) (Report, error) {
	r := Report{Mode: "read_only_rules_shortlist", Scope: cfg.Scope, GeneratedAt: time.Now().UTC(), Note: "Explicit bounded candidate list, not a full-catalog search. Rank measures documented review progress, not probability, equivalence or profit. All pairs require manual review; no prices, registry approval or trading.", Documents: []Document{}, Results: []Result{}}
	if maxPages < 1 || maxPages > 5 {
		return r, fmt.Errorf("clarification pages must be 1..5")
	}
	for _, spec := range cfg.Documents {
		d := Document{DocumentSpec: spec}
		b, e := services.Document(ctx, spec.URL)
		if e != nil {
			d.Error = e.Error()
		} else {
			sum := sha256.Sum256(b)
			d.SHA256 = hex.EncodeToString(sum[:])
			d.Bytes = len(b)
			if !strings.HasPrefix(string(b), "%PDF-") {
				d.Text = string(b)
			}
		}
		r.Documents = append(r.Documents, d)
	}
	for _, p := range cfg.Pairs {
		item := Result{Pair: p, Status: "needs_review", Clarifications: []polymarket.ClarificationPage{}, Checks: []Check{}, Errors: []string{}, Warnings: []string{
			"YES relation is a supplied hypothesis; evidence excerpts are manual interpretations, not semantic proof.",
			"Reference URLs are explicit selections; successful retrieval does not verify the latest rulebook version or completeness of public notices.",
			"PDFs are identified by URL and hash; their excerpts require manual transcription review. Full binding terms are linked in the snapshot.",
			"Kalshi Additional Details are not completely represented by API rules_secondary; inspect the market page separately.",
		}}
		for _, d := range r.Documents {
			if d.Error != "" {
				item.Errors = append(item.Errors, "reference "+d.ID+": "+d.Error)
			}
		}
		snapshot, e := services.Capture(ctx, p)
		if e != nil {
			item.Errors = append(item.Errors, "rule snapshot: "+e.Error())
		} else {
			item.Snapshot = &snapshot
			if strings.TrimSpace(snapshot.Polymarket.RulesPrimary) == "" || strings.TrimSpace(snapshot.Kalshi.RulesPrimary) == "" {
				item.Errors = append(item.Errors, "primary rule wording missing from one or both venues")
			}
		}
		filters := [][2]string{{"market_id", p.PolymarketID}}
		for _, id := range p.EventIDs {
			filters = append(filters, [2]string{"event_id", id})
		}
		if p.QuestionID != "" {
			filters = append(filters, [2]string{"question_id", p.QuestionID})
		}
		if len(p.EventIDs) == 0 {
			item.Warnings = append(item.Warnings, "Event-level clarifications were not requested; supply event IDs from verified discovery.")
		}
		if p.QuestionID == "" {
			item.Warnings = append(item.Warnings, "Question-level clarifications were not requested; supply the verified question ID when available.")
		}
		for _, f := range filters {
			seen := map[string]bool{}
			for page := 0; page < maxPages; page++ {
				data, e := services.Clarifications(ctx, f[0], f[1], 100, page*100)
				if e != nil {
					item.Errors = append(item.Errors, "clarifications "+f[0]+"="+f[1]+": "+e.Error())
					break
				}
				// Prevent duplicate pages from being interpreted as complete evidence.
				duplicate := false
				for _, raw := range data.Records {
					key := string(raw)
					if seen[key] {
						duplicate = true
					}
					seen[key] = true
				}
				if duplicate {
					item.Errors = append(item.Errors, "clarification records repeated across pages")
					break
				}
				item.Clarifications = append(item.Clarifications, data)
				if !data.HasMore {
					break
				}
				if page == maxPages-1 {
					item.Errors = append(item.Errors, "clarification page cap reached; evidence incomplete")
				}
			}
		}
		item.Fingerprint = EvidenceFingerprint(p, item.Snapshot, item.Clarifications, r.Documents)
		applyReview(&item, r.Documents)
		r.Results = append(r.Results, item)
	}
	sort.SliceStable(r.Results, func(i, j int) bool {
		a, b := r.Results[i], r.Results[j]
		group := func(x Result) int {
			if x.Conflicts > 0 {
				return 2
			}
			if len(x.Errors) > 0 || x.Status == "review_stale" {
				return 1
			}
			return 0
		}
		if group(a) != group(b) {
			return group(a) < group(b)
		}
		if a.Unresolved != b.Unresolved {
			return a.Unresolved < b.Unresolved
		}
		if a.Aligned != b.Aligned {
			return a.Aligned > b.Aligned
		}
		return a.Pair.ID < b.Pair.ID
	})
	for i := range r.Results {
		r.Results[i].Rank = i + 1
	}
	return r, nil
}
func applyReview(r *Result, docs []Document) {
	review := r.Pair.Review
	current := review != nil && review.EvidenceFingerprint == r.Fingerprint && len(r.Errors) == 0
	if len(r.Errors) > 0 {
		r.Status = "collection_incomplete"
	} else if review != nil && !current {
		r.Status = "review_stale"
		r.Warnings = append(r.Warnings, "Saved interpretations are stale; none were applied to the changed evidence.")
	}
	for _, name := range Dimensions(r.Pair.Family) {
		check := Check{Dimension: name, Verdict: "unresolved", Reason: "No current source-backed manual interpretation recorded.", Evidence: []Evidence{}}
		if current {
			for _, saved := range review.Checks {
				if saved.Dimension != name {
					continue
				}
				valid := true
				for _, e := range saved.Evidence {
					if !supports(e, r.Snapshot, docs) {
						valid = false
					}
				}
				if valid {
					check = saved
				} else {
					check.Reason = "Saved evidence excerpt or document identity could not be verified; interpretation withheld."
				}
			}
		}
		r.Checks = append(r.Checks, check)
		switch check.Verdict {
		case "aligned":
			r.Aligned++
		case "conflict":
			r.Conflicts++
		default:
			r.Unresolved++
		}
	}
	if r.Conflicts > 0 {
		r.Status = "recognized_conflict"
	}
	// Even all aligned rows never approve a pair or establish an exhaustive model.
}
func supports(e Evidence, s *registry.Snapshot, docs []Document) bool {
	if s == nil {
		return false
	}
	c := s.Polymarket
	if e.Venue == "kalshi" {
		c = s.Kalshi
	}
	text := ""
	switch e.Field {
	case "title":
		text = c.Title
	case "rules_primary":
		text = c.RulesPrimary
	case "rules_secondary":
		text = c.RulesSecondary
	case "resolution_source":
		text = c.ResolutionSource
	case "terms":
		return e.Venue == "kalshi" && e.DocumentSHA256 != "" && e.DocumentSHA256 == s.TermsSHA256
	default:
		if strings.HasPrefix(e.Field, "document:") {
			for _, d := range docs {
				if d.ID == strings.TrimPrefix(e.Field, "document:") && d.Error == "" && d.SHA256 != "" && d.SHA256 == e.DocumentSHA256 {
					u, _ := url.Parse(d.URL)
					isKalshi := u.Host == "help.kalshi.com" || u.Host == "kalshi-public-docs.s3.amazonaws.com"
					if isKalshi != (e.Venue == "kalshi") {
						return false
					}
					if d.Text == "" {
						return true
					}
					text = d.Text
				}
			}
		}
	}
	normalize := func(x string) string { return strings.Join(strings.Fields(x), " ") }
	return strings.TrimSpace(e.Excerpt) != "" && strings.Contains(normalize(text), normalize(e.Excerpt))
}

type nbaRuleClient interface {
	FetchMarket(context.Context, string) (kalshi.Market, error)
	FetchRuleSources(context.Context, string) (kalshi.RuleSources, error)
}

// captureNBA is evidence-only. Registry Capture/Refresh still require literal YES/NO.
// This cannot enable NBA pricing or registry approval through the old binary path.
func captureNBA(ctx context.Context, p Pair, gamma registry.Gamma, kal nbaRuleClient, terms registry.Terms) (registry.Snapshot, error) {
	var zero registry.Snapshot
	if p.NBAMapping == nil || !matching.ValidNBAMapping(*p.NBAMapping) {
		return zero, fmt.Errorf("NBA mapping missing/invalid")
	}
	pm, e := gamma.FetchMarket(ctx, p.PolymarketID)
	if e != nil {
		return zero, e
	}
	km, e := kal.FetchMarket(ctx, p.KalshiTicker)
	if e != nil {
		return zero, e
	}
	pc, ok := matching.FromNBAPolymarket(pm)
	kc, kok := matching.FromNBAKalshi(km)
	if !ok || !kok || pm.ID != p.PolymarketID || km.Ticker != p.KalshiTicker || pm.ConditionID == "" || matching.NBAIdentity(pc) != matching.NBAIdentity(kc) {
		return zero, fmt.Errorf("NBA game identity changed or unsupported")
	}
	pc = matching.OrientNBAPolymarket(pc, kc.NBA.Winner)
	if !reflect.DeepEqual(pc.NBA.Mapping, p.NBAMapping) {
		return zero, fmt.Errorf("NBA team/asset mapping changed")
	}
	sources, e := kal.FetchRuleSources(ctx, km.EventTicker)
	if e != nil {
		return zero, e
	}
	if sources.EventTicker != km.EventTicker || sources.SeriesTicker != "KXNBAGAME" || sources.TermsURL == "" {
		return zero, fmt.Errorf("NBA source identity differs")
	}
	b, e := terms.Read(ctx, sources.TermsURL)
	if e != nil {
		return zero, e
	}
	sum := sha256.Sum256(b)
	return registry.Snapshot{Polymarket: pc, Kalshi: kc, ConditionID: pm.ConditionID, Outcomes: []registry.Outcome{{Name: p.NBAMapping.SelectedLabel, AssetID: p.NBAMapping.SelectedAsset}, {Name: p.NBAMapping.OpponentLabel, AssetID: p.NBAMapping.OpponentAsset}}, Sources: sources, TermsSHA256: hex.EncodeToString(sum[:])}, nil
}
