# Prediction-Market-Arbitrage
Real-time cross-platform arbitrage detection engine for Polymarket and Kalshi, built with Go and WebSockets.


## Read-only Go scanner

The backend discovers active Polymarket markets through Gamma and fetches
public CLOB order books for their YES and NO assets. Kalshi market discovery
and order books are available with `-venue kalshi`. No credentials are needed.
The scanner does not place orders or detect arbitrage. A separate matcher
ranks potential contract pairs for manual review; it never verifies equivalence.

```sh
go run ./cmd/scanner -limit 3 -offset 0
# Next API page (offset counts API records, including omitted/invalid records):
go run ./cmd/scanner -limit 3 -offset 3 -timeout 30s
# Original Gamma-only view (no order-book requests):
go run ./cmd/scanner -indicative -limit 20
```

Use the Go version declared in `go.mod` (currently Go 1.27.4). There are no
third-party dependencies. Each HTTP request has a 10-second timeout; the
`-timeout` flag bounds the entire run. Ctrl-C cancels the request. HTTP errors
and invalid top-level responses fail the run. Invalid individual records
produce warnings on stderr while valid records remain available.

With `-indicative`, prices are **Gamma `outcomePrices`, not executable bid/ask quotes**.
They do not account for order-book depth, fees, slippage, or data freshness.
YES/NO labels are matched by name rather than array position. Missing prices
appear as `unavailable`; non-YES/NO markets are counted and omitted. A page
can therefore display fewer markets than its requested limit. No price-sum
or arbitrage calculation is performed.

Schema reference: [Polymarket list-markets documentation](https://docs.polymarket.com/api-reference/markets/list-markets).
The client requests `GET /markets?active=true&closed=false&limit=...&offset=...`,
checks returned status flags, and handles both JSON-encoded and native arrays
for `outcomes`, `outcomePrices`, and `clobTokenIds`. Prices can be numeric
strings or numbers; malformed, nonfinite, and out-of-range values are rejected.
The response body is bounded to 4 MiB.

```sh
gofmt -w cmd internal
go test ./...
go vet ./...
```

Keep real credentials out of this repository. `.gitignore` excludes local
`.env` variants, credential files, secret directories, and private key files;
only dummy values belong in example environment files. The scanner does not
read any credential files or environment variables.


## Kalshi public markets and order books

```sh
# One page of open binary markets, excluding multivariate combos:
go run ./cmd/scanner -venue kalshi -limit 3
# Filter discovery to a series:
go run ./cmd/scanner -venue kalshi -series KXHIGHNY -limit 3
# Inspect one verified active $1 binary market (use an actual current ticker):
go run ./cmd/scanner -venue kalshi -ticker YOUR-MARKET-TICKER -depth 5
# Use the exact Next cursor printed by discovery to fetch the next page:
go run ./cmd/scanner -venue kalshi -limit 3 -cursor 'CURSOR_FROM_OUTPUT'
```

The client uses the unauthenticated production REST API at
`https://external-api.kalshi.com/trade-api/v2`. It requests `status=open`;
returned open markets normally report `status=active`. Discovery retains
contract subtitles, closing time, and primary/secondary settlement rules for
future market matching. Contracts with a non-$1 notional or invalid metadata
produce warnings. Closed and nonbinary contracts are omitted. A direct ticker
lookup verifies contract metadata before requesting its order book.

Current `orderbook_fp.yes_dollars` and `no_dollars` contain bids only. The
client derives YES asks from NO bids and NO asks from YES bids at **$1 minus
the opposite bid**, preserving its contract quantity. For example, a NO bid
of $0.3500 for 12.50 contracts implies a YES ask of $0.6500 for 12.50 contracts.
Missing sides remain unavailable; an empty book is not a zero-price quote.
Kalshi can return an empty book for an unknown ticker, so book data alone is
not proof that a contract exists.

Prices use exact integer units of $0.0001 and quantities use hundredths of a
contract; floating point is not used for parsing or complements. Malformed,
negative, overflowing, over-precision, duplicate, or crossed book levels are
rejected. Levels are sorted best bid first. `-depth` selects 0 (all) or 1..100
levels per side; the CLI displays the best bid and derived ask with quantities.
The client retains all requested levels for later analysis.

Every request has a 10-second timeout and 4 MiB response cap. `-timeout` bounds
the entire scan; discovery performs one request plus one sequential order-book
request per retained market. Ctrl-C cancels work. No automatic retries or
unbounded pagination are performed. Invalid records warn; book failures warn
and cause a nonzero exit after valid books have been displayed. HTTP errors,
invalid response envelopes, and deadlines fail the run.

Quotes are snapshots, may be cached, exclude fees, and do not guarantee a fill.
The displayed receipt time is local, not an exchange timestamp. Polymarket
uses actual CLOB bid/ask snapshots by default, with `-indicative` available for
Gamma-only output. Cross-platform matching and arbitrage detection remain
unimplemented.
No credentials, account operations, or trading are used.

API references: [public market data](https://docs.kalshi.com/getting_started/quick_start_market_data),
[markets](https://docs.kalshi.com/api-reference/market/get-markets), and
[order books](https://docs.kalshi.com/api-reference/market/get-market-orderbook).


## Polymarket CLOB order books

```sh
# Default: discover a page, then fetch the actual YES and NO books:
go run ./cmd/scanner -venue polymarket -limit 3
# Gamma-only indicative prices, preserving the earlier scanner mode:
go run ./cmd/scanner -venue polymarket -indicative -limit 20
```

The scanner matches YES/NO by outcome label and requests `GET /book?token_id=...`
from `https://clob.polymarket.com` for each asset. It uses `clobTokenIds` for CTF
markets and `positionIds` for markets marked `version=v2`. Asset IDs and market
condition IDs are checked against Gamma; missing, duplicated, or mismatched
identifiers fail the affected market with a warning. One-sided and empty books
remain unavailable on their missing sides. No quotes are inferred from Gamma
prices or from the opposite outcome's book.

Prices are exact $0.0001 units and share sizes are exact millionths of a share.
Excess significant decimal precision, negatives, nonfinite values, overflow,
duplicate levels, off-tick prices, and crossed bid/ask books are rejected.
Trailing decimal zeroes are accepted without rounding. Bid levels are sorted
highest first and asks lowest first, independent of server ordering.

The CLI displays the best bid and ask with their sizes, the API snapshot time,
local receipt time, snapshot age at receipt, tick size, and minimum order size.
A displayed level can be smaller than the minimum order size; it is not a
promise that an order of that size can be placed or filled. Quotes exclude
fees and can change. A snapshot timestamp is not a freshness guarantee, and
YES/NO reads are separate snapshots rather than an atomic pair. Full depth is
retained by the client; `-depth` continues to apply only to Kalshi requests.

Each request has a 10-second timeout and a 4 MiB response cap. The overall
`-timeout` covers discovery and both sequential book reads per market; use a
small `-limit` for quick snapshots. There are no automatic retries. Book HTTP
or validation failures warn, preserve any successful side's output, and result
in a nonzero exit with an incomplete-data summary. A missing book is never
replaced with an indicative price. Credentials and trading are not used.

API references: [CLOB order book](https://docs.polymarket.com/api-reference/market-data/get-order-book)
and [prices and order books](https://docs.polymarket.com/market-data/prices-order-books).


## Candidate market matching (manual review)

```sh
# Default: up to three pages of 100 API records from each platform:
go run ./cmd/matcher
# Focus the sampled metadata on a topic and show up to 10 candidate pairs:
go run ./cmd/matcher -pages 5 -query bitcoin -top 10
# Continue discovery from a known offset/cursor or filter Kalshi to a series:
go run ./cmd/matcher -polymarket-offset 300 -kalshi-series KXBTC
# Full original metadata and warnings in structured output:
go run ./cmd/matcher -format json > candidates.json
```

The matcher uses public metadata only: it does not fetch order books, compare
prices, calculate arbitrage, or trade. Every candidate has `status=needs_review`,
including identical titles or rules. There is no automatically verified state.
A shared YES/NO label does not establish that the YES predicates align.

After recognized structured conflicts are rejected, candidates are ranked by lexical Dice overlap, taking the higher overlap of
title words and title plus event/YES-label context. At least two distinct shared
non-numeric terms are required. Common grammatical words and generic market
terms are ignored. The default `-min-score` is 0.45; scores are text similarity,
not probabilities or confidence in equivalence. This heuristic can miss aliases,
synonyms, and short titles, or suggest unrelated contracts sharing generic words.
It does not understand full settlement-rule semantics.

The text report wraps original titles, event details, outcome labels, deadlines,
and full primary/secondary rules in side-by-side columns without truncation.
JSON preserves raw text. Polymarket's Gamma description supplies its rules;
Kalshi's primary/secondary rules are retained along with expected/latest expiry
and early-close conditions when provided. Missing fields display as unavailable.
Recognized contract type, threshold, direction, observation, and source
conflicts reject pairs. Unparsed numeric/directional wording, missing metadata,
and imprecise or differing platform deadlines remain review flags. Gamma `endDate` and Kalshi `close_time` are
explicitly distinguished: matching timestamps are not evidence that event
cutoffs or resolution windows are equivalent. Review sources, thresholds,
postponements, cancellations, and exceptional settlement outcomes in full.

Discovery is bounded to `-pages` (1..10) of `-page-size` (1..100) per venue.
Records are deduplicated by venue ID. Kalshi stops at an empty or repeated
cursor. Gamma uses fixed offsets; retained record counts do not imply a complete
API page because the client filters invalid records. Reports include scanned
counts and continuation offsets/cursors. `-query` is a case-insensitive local
substring filter on sampled metadata on both platforms, not a remote catalog
search. The platforms have different listing orders; default pages may have
no overlapping events. No results means no candidates in this sample, not no
matches or arbitrage in the full catalogs.

`-top` (1..50) bounds returned pairs and ranking memory. Requests inherit the
existing 10-second timeout and 4 MiB cap; `-timeout` (default 30s) covers discovery
and comparison. Ctrl-C cancels work. Individual malformed records warn; a failed
discovery request aborts without publishing a partial candidate report.
Existing `cmd/scanner` modes are unchanged. No credentials or trading are used.


## Topic-focused discovery

```sh
# Search related Bitcoin events on both platforms (remote discovery):
go run ./cmd/matcher -topic bitcoin -top 5
# Use an exact Kalshi series rather than automatic series selection:
go run ./cmd/matcher -topic bitcoin -kalshi-series KXBTCD -top 5
# Other topics: provide Kalshi's exact, case-sensitive discovery category:
go run ./cmd/matcher -topic 'presidential election' -kalshi-category Politics
# Optionally narrow reported deadlines, using explicit timezone offsets:
go run ./cmd/matcher -topic bitcoin -deadline-after '2026-11-23T00:00:00-08:00' -deadline-before '2026-12-01T23:59:59-08:00'
# Structured review report:
go run ./cmd/matcher -topic bitcoin -format json > candidates.json
```

`-topic` changes discovery: Polymarket uses public text search and reads the
open markets nested in returned events. It validates each market's active/closed
flags because active events can still contain closed contracts. Event titles
are retained as matching context. `-topic-events` defaults to 5 events per page
(1..20); events can contain many markets. `-search-page` starts at 1 and follows
the API's `hasMore` flag, bounded by `-pages`.

Kalshi first fetches series metadata for one category, matches topic wording
against titles/tags locally, then requests open markets using each selected
`series_ticker`. Common crypto, economic, and sports topics infer a category;
other topics require `-kalshi-category` or `-kalshi-series`. This API does not
provide text search on its series-list endpoint. Title/tag matching can miss
aliases or synonyms. Automatic discovery ranks topic wording in titles, exact topic tags, modern
KX tickers, and broad price-series wording ahead of short tag-only matches;
it does not rank current liquidity or contract equivalence. It may include
series without open markets. Use an explicit series for precise targeting.

`-max-series` bounds automatic selection (default 5, maximum 10). Reports list
selected series and how many matched the topic, and warn about omitted series.
Each series has its own pagination cursor and up to `-pages` requests; cursors
are never reused across different series. With an explicit `-kalshi-series`,
`-kalshi-cursor` can resume that series. Otherwise use reported per-series
cursors only with the corresponding explicit series. Catalog mode's
`-polymarket-offset` is incompatible with topic search; use `-search-page`.

The optional inclusive `-deadline-after` and `-deadline-before` bounds filter
retrieved metadata locally. Both require RFC3339 timestamps with a timezone.
The report counts excluded contracts, including missing/imprecise dates. These
filters compare Gamma `endDate` and Kalshi `close_time`; they do not make event
cutoffs or settlement times equivalent. They are not remote full-calendar
filters. `-query` remains an additional local substring filter on fetched data.

Topic mode caps retained markets at 1000 per venue and keeps existing request
size/time limits and cancellation. A cap produces a warning; continuation may
skip unprocessed nested records on the capped page. Reduce `-topic-events` if
a search response exceeds 4 MiB. HTTP/validation failures stop the report rather
than silently falling back to unrelated catalogs. No related series or no
candidate pairs is a valid bounded search result, not proof of no overlap.
Every candidate remains `needs_review`. No prices, arbitrage, or trading are
introduced. Existing catalog matching and price scanner commands still work.

References: [Polymarket public search](https://docs.polymarket.com/api-reference/search/search-markets-events-and-profiles)
and [Kalshi series discovery](https://docs.kalshi.com/api-reference/market/get-series-list).


## Structured compatibility checks

The matcher now rejects recognized conflicts before returning ranked candidates.
The report counts text-similar pairs, rejected pairs, and rejection reasons;
one pair can have multiple reasons. Both JSON and text retain the surviving
candidates' parsed details, alongside original rules. Every survivor still has
`needs_review` status: absence of a recognized conflict is not equivalence.

Checks distinguish ranges from thresholds, compare both range boundaries,
compare exact amounts without floating point ($54,000 and $54k normalize to
54000), and preserve strict versus inclusive inequalities. Primary rules take
precedence over display labels when their predicate is recognized. Observation
mode (point versus touch), measurement (e.g. candle close versus index average),
known asset identity, source family, observation dates, and explicit clocks/time
zones are compared. No threshold tolerance, price rounding, or assumed mapping
between Binance and CF Benchmarks is used.

Observation dates and clocks come from title/rule wording, not Gamma endDate
or Kalshi close_time. Missing years are left unknown. Explicit ET clocks use
America/New_York timezone rules when a year/date is known; EST/EDT are fixed
stated offsets. Unknown or ambiguous details are disclosed for manual review.
The parser recognizes a limited set of English price predicates, assets,
sources, month/ISO dates, and explicit time zones. It is not a general natural
language settlement verifier, and unsupported wording can remain a candidate
with unknown details. Existing deadline-window filters remain discovery filters.

The previously shown range of $54,000-$56,000 on November 24 (Binance candle
close) versus above $51,100 on November 23 (CF Benchmarks average) is covered by
a regression test and is rejected rather than filling the top results. This
change does not introduce pricing comparisons, credentials, trading, automatic
approval, or a verified arbitrage claim.


## Explicit pair check (conditional pricing only)

```sh
# November CPI <=3.3% on Polymarket versus >3.3% on Kalshi:
# YES predicates are inverted in the ordinary on-time BLS release scenario.
go run ./cmd/paircheck -polymarket-id 7004029 -kalshi-ticker KXCPIYOY-26NOV-T3.3 -relation inverted -quantity 5
# Include complete current rules, books and fee metadata:
go run ./cmd/paircheck -polymarket-id 7004029 -kalshi-ticker KXCPIYOY-26NOV-T3.3 -relation inverted -quantity 5 -format json
```

This command does not establish equivalence. `-relation same` assumes that the
YES predicates align and compares Polymarket YES + Kalshi NO, and vice versa.
`-relation inverted` assumes opposite YES predicates and compares YES + YES
and NO + NO. The relation is a caller-supplied scenario, not an approval.
Every result remains unverified; a detected delay/cancellation policy mismatch
is explicitly marked incompatible. In particular, the CPI example can use a
previous-month fallback on Polymarket while Kalshi extends settlement during a
government shutdown. Its normal-release comparison is not a guaranteed hedge.
The Fed December no-change candidates also have different cancellation handling.

Metadata is checked first, then both Polymarket token books and the Kalshi
book are fetched concurrently. These are separate snapshots. Whole quantities
are limited to available best-ask sizes and Polymarket's minimum order size;
the tool does not consume deeper levels. Missing liquidity, unsupported fees,
or stale Polymarket timestamps do not produce a net comparison. The default
`-max-age` is 60s; Kalshi's REST book supplies no exchange timestamp, so receipt
time alone cannot establish its freshness. The default overall timeout is 30s.

Fees use public per-market Polymarket parameters and Kalshi series parameters
with event overrides. Unsupported/missing fee metadata withholds net results;
no zero-fee assumption or rebate is invented. The supported taker formula is
quantity * rate * price * (1-price). Kalshi's rate is 0.07 times the published
multiplier. Fee estimates round upward per aggregate leg to $0.00001 for
Polymarket and $0.0001 for Kalshi; actual fill splitting/rounding may differ.
Calculations use exact rationals. Funding, withdrawals, intermediary and
currency-conversion costs are excluded.

A conditional payout-minus-cost result assumes both legs fill and the stated
relation holds through settlement. It is never labeled guaranteed profit or
verified arbitrage, even when positive. All operations are public, read-only,
and unauthenticated; no orders are submitted.

Sources: [Polymarket fee formula and precision](https://docs.polymarket.com/trading/fees),
[Kalshi current fee schedule](https://kalshi.com/fee-schedule),
[Kalshi fee formula PDF](https://kalshi.com/docs/kalshi-fee-schedule.pdf), and
[Kalshi CPI contract terms](https://assets.kalshi.com/contract_terms/YOYCPI.pdf).


## Reviewed-pair registry

`data/reviewed-pairs.json` is a versioned, manually reviewed shortlist. It records
contract IDs, same/inverted YES mapping, original rule snapshots, source and
binding-term identities, SHA-256 fingerprints, reviewer/evidence fields, and
unresolved findings. Current entries are research records: the CPI pair is
rejected and the Newsom nomination pair needs further timing/exception review.
No entry is silently promoted to approved because titles or predicates match.

```sh
# Refresh current rules for all registry entries:
go run ./cmd/reviewed
# Refresh one entry:
go run ./cmd/reviewed -pair-id newsom-democratic-nominee-2028
# Capture a draft entry to stdout for review (does not edit the registry):
go run ./cmd/reviewed -capture -pair-id my-pair -polymarket-id 559652 -kalshi-ticker KXPRESNOMD-28-GN -relation same
```

A captured entry is always `needs_review`. Approval is a manual research
judgment, recorded with reviewer, timestamp, and explicit evidence for outcome,
timing, exceptional settlement, and sources; unresolved findings prohibit
approval. The file is not an authenticated approval system. Nonempty evidence
fields do not prove that a reviewer is correct. Do not approve merely to enable
quote calculations. The supplied registry deliberately contains no approved
pairs while material uncertainties remain.

The fingerprint covers original titles/rules, displayed deadlines and expiry
conditions, source identities, contract/asset IDs, outcome mapping, and the
bytes of the linked Kalshi binding-terms PDF. Binding terms are fetched only
from HTTPS `assets.kalshi.com/contract_terms/` URLs, with bounded size, timeout,
and redirects. Fees, liquidity and prices are excluded from the fingerprint;
fee parameters are refreshed before approved quotes are priced. This watches
the captured market/terms inputs, not every referenced rulebook or source webpage.
Review platform-wide rule changes separately. Byte-level PDF
or cosmetic rule changes conservatively invalidate the saved review too.

Rejected entries never fetch quotes. Pending entries refresh rules but withhold
quotes. Approved entries refresh rules and terms first: a changed fingerprint
returns `rules_changed`, and failed rule retrieval returns `unverifiable`;
both withhold pricing. The tool never updates a saved fingerprint or review
status automatically. Recapture and review material changes before replacing
an entry. The JSON reader rejects unknown fields, duplicate IDs, bad hashes,
invalid versions, and incomplete approval evidence.

Only `approved_rules_current` entries fetch concurrent books and fee metadata.
Existing exact cost/fee, outcome-mapping, minimum-size, top-of-book quantity,
and freshness checks apply. Quote changes do not invalidate approval; stale
quotes withhold the comparison. Kalshi's REST response still lacks an exchange
timestamp. Any payout-minus-cost result remains conditional on fills, collateral
parity, fee behavior, and the validity of the manual settlement review. Approval
is not a guaranteed-profit claim. This command never places orders or accesses
credentials. Existing matcher, scanner and paircheck commands are unchanged.


## Settlement-scenario validator

```sh
# Newsom payout table, first checking live rules and binding PDF fingerprint:
go run ./cmd/settlement
# Same table using saved rules only (no current-rule claim):
go run ./cmd/settlement -offline
# Structured report:
go run ./cmd/settlement -format json
```

The initial supported scenario profile is `presidential_nomination`; other
contract families need their own defined coverage profile rather than reusing
nomination cases. The Newsom registry entry includes ten documented scenarios: first
acceptance by Newsom or someone else, both replacement directions, no accepted
nominee, late acceptance between the listed terminal times, cancellation,
disputed acceptance, and death before/after acceptance. Nine categories are
required. Four ordinary/replacement scenarios align in the manual model.
Six exceptional scenarios remain unresolved, so the total
payout floor remains unknown and approval stays blocked. The validator never
turns an unclear or void outcome into a $0/$1 assumption.

For the recorded same-direction mapping it calculates Polymarket YES + Kalshi
NO and Polymarket NO + Kalshi YES. An inverted mapping uses YES + YES and
NO + NO. A known incompatible case exposes the $0/$2 payout rather than
reporting an equivalent hedge. Amounts are nominal per one unit on each venue,
before purchase costs, fees or currency effects. A positive trading margin
is not calculated by this command.

Scenario models reference exact rule fingerprints and evidence IDs. Snapshot
excerpts must occur in the cited venue's saved rule field. Binding-PDF evidence
must reference the correct document URL/hash; its quotation and interpretation
remain manually supplied, not machine-verified PDF semantics. Models declare
required scenario categories, unique case/source IDs, individual payout
assertions and reasons. Invalid evidence, wrong mappings, stale rule bindings,
missing categories, unknown or void payouts cannot clear the review.

A fully populated, arithmetically compatible table is `compatible_in_model`,
not automatically approved or proof that the scenarios exhaust all possible
settlements. Registry approval additionally requires the existing manual
review evidence and the exact scenario-model fingerprint. Editing the table
invalidates that attestation. Legacy approved entries without a scenario
model now fail validation; they must be reviewed and upgraded, not grandfathered
into quote fetching. Pending/rejected entries without models remain readable.

Default execution fetches current public metadata and the binding PDF before
showing the table. Changed rules return `rules_changed` and withhold the stale
table. Retrieval errors fail the check. `-offline` explicitly uses archived
rules only. No registry file, review status, credentials or orders are modified.


### Focused official-source review

`reports/newsom-rules-review.json` records the source-backed findings and
unanswered questions. The resolution guide distinguishes Polymarket end-date
eligibility from a hard event cutoff, and its dispute documentation permits
rare nonbinary outcomes. The table wording was corrected accordingly; four
original exceptional cases remain unresolved; the expanded model also includes
two unresolved death cases and the pair stays unapproved.

A follow-up retrieved the public clarification API successfully: no Newsom
market/question-specific entries and eight event-level candidate-addition notices
were returned. None of those notices answers the exceptional settlement cases.
This is a point-in-time API finding, not proof of absence from all channels.
The official Kalshi listing now identifies DCM Rulebook v1.32 (November 19,
2026). Rules 6.3(c), 6.3(e), 7.1 and 7.2 establish discretionary settlement,
a death-related contingency, outcome review and expiration-adjustment powers.
These provisions do not prescribe matching cross-platform payouts. Candidate
death before/after acceptance needs additional review; it is not covered by an
exhaustive scenario model. Finalized 2024 Polymarket nomination records have
different wording and do not resolve these exceptional cases. Two Kalshi
historical series queries returned no records; no absence of other precedents
is inferred. Full market-specific Additional Details remain incompletely
verified. No messages have been sent. Rule fingerprints do not cover every
external rulebook or bulletin-board update and are not an exhaustive review
guarantee. The report records sources, retrieval bounds and the rulebook hash;
registry status and the scenario model are unchanged.

`reports/november-unemployment-pair-review.json` documents an alternative
BLS U-3 pair. Its ordinary monthly predicates align inversely, but delayed
release and revision windows differ. A hypothetical delay exposes a zero-payout
package. The example numbers are illustrative, not observed unemployment data.
This candidate was not approved. No matcher thresholds or approval gates were
relaxed as a result of the research.


## Rules-first research shortlist

```sh
# Refresh eight explicitly selected candidate pairs and rank review priorities:
go run ./cmd/shortlist
# Focus on the three December central-bank decisions:
# Central-bank decision family:
go run ./cmd/shortlist -family central_bank_decision
# New daily-temperature family:
go run ./cmd/shortlist -family daily_temperature
# Full structured evidence for one pair:
go run ./cmd/shortlist -pair-id december-fed-no-change -format json
# Collect a new timestamped report (shell redirection writes the file):
go run ./cmd/shortlist -format json > reports/rules-shortlist.json
```

`data/shortlist-pairs.json` is an explicit research manifest, separate from the
approval registry. Its initial sample has December Fed, ECB and Bank of England
no-change contracts, November CPI and unemployment threshold contracts, and the
pending Newsom nomination pair, plus two December 1 NYC/Chicago daily-temperature
brackets added in a later discovery pass. This is a bounded sample, not full-catalog
coverage or a promise of equivalent markets. Use the existing topic matcher
for discovery, then add exact candidate identities and verified event/question
IDs to this manifest. The initial CPI/unemployment records do not supply event
or question IDs; the command discloses those missing clarification channels.

The command automatically fetches current active-market rules, Kalshi source
metadata and linked binding terms, public Polymarket clarification pages, and
explicitly selected general references. JSON retains original rule wording,
clarification records (including publication/state fields), reference text for
non-PDF documents, and PDF URL/hash identities. PDF bytes are fetched to hash
them; PDF prose is not automatically extracted or semantically verified.
Kalshi full market-page Additional Details and the completeness of notices
still require manual inspection. A successful pinned rulebook fetch does not
establish that it is the latest version; the official listing was manually
rechecked on November 30, 2026 and still displayed DCM v1.32.

The checklist separates event definition, outcome mapping, resolution source,
event cutoff, cancellation, postponement, revisions and disputed outcomes.
Nomination pairs additionally require death-before/after-acceptance review.
Daily-temperature pairs additionally require station, measurement method,
rounding, and missing-data review.
Unreviewed dimensions remain `unresolved`. Explicit source-backed interpretations
in the manifest are marked `aligned`, `conflict`, or `unresolved`; excerpt
matching only checks provenance, not the truth or completeness of the analysis.
PDF excerpts are manual transcriptions bound to the fetched document hash.
No title-similarity score is used to infer agreement. The expanded eight-pair saved report
records seven pairs with recognized conflicts and Newsom pending.
`reports/daily-temperature-pairs-review.json` records the bounded discovery
queries and station/source limitations for the new family. The airport METAR
contracts and the Kalshi-specified climate locations/data sources differ;
missing-data fallbacks also differ. Matching date and displayed temperature
bracket is insufficient. These weather entries remain conflict examples,
not approved equivalents. They are date-specific and may stop refreshing as
active-market entries after December 1; future dates require new discovery
and fresh review, never an automatic date/ticker substitution.

Every interpretation is bound to an evidence fingerprint covering market
snapshot fields, the assumed YES relation, returned clarifications and all
selected reference hashes/identities. Changed evidence yields `review_stale`
and withholds prior findings. `collection_incomplete` discloses request failures,
repeated pages and clarification pagination caps. These states never turn into
empty-success claims. Requests use ten-second timeouts and 4 MiB response caps;
the command has a two-minute overall timeout, configurable with `-timeout`.
Clarification pages are limited to 1..5 pages per filter (default 3, 100 per page).
Partial collections still produce a report and exit with an error.

Ranking puts pending reviews with complete requested collections first, then
stale/incomplete reviews, then recognized conflicts. Within each group it uses
unresolved/recorded-aligned checklist counts, with stable ID tie-breaking.
This orders review work; it is not a likelihood, expected return, or approval.
Even a fully aligned checklist remains `needs_review`. There are no price or
order-book requests, approvals, registry writes, credentials or trading in this
command. A future monitoring step still requires a separate defensible review
and compatible settlement model for the relevant contract family.


## Bounded multi-family discovery

```sh
# Search live catalogs, screen conflicts, and collect rules for at most 5 survivors:
go run ./cmd/discover
# Restrict to either a family or an individual profile:
go run ./cmd/discover -family daily_temperature
# Deliberately search more pages; retain any partial-response errors in the report:
go run ./cmd/discover -family unemployment -pages 2 -scan-only
# Full audit including rejection examples and a draft review manifest, if any:
go run ./cmd/discover -format json > reports/discovery-scan.json
```

Unlike `shortlist`, `discover` searches new public catalog samples. The six
profiles in `data/discovery-families.json` cover NYC/Chicago temperature,
Bitcoin, unemployment, NBA games and Fed rate decisions, using explicit related Kalshi series.
Queries are live and not pinned to specific market IDs or observation dates.
The default sample is one Polymarket search page (five events) and one page of
100 Kalshi markets per profile/series, retaining at most 200 markets per venue
and profile. Closed/invalid records, non-YES/NO outcomes, and missing or outside
reported deadlines are omitted and counted. `-horizon` defaults to 720h, with a
maximum of 2160h. This coarse upcoming window compares Gamma endDate with
Kalshi close_time; it does not prove a common observation or settlement cutoff.
NBA full-game moneylines have a separate team-label mapping path; other profiles
continue to require explicit YES/NO contracts.

The matcher screens recognized source, observation-station, measurement,
observation-date/period/time, contract-type and boundary differences before
text ranking in this mode. Weather source declarations and two verified CLI
location aliases are supported conservatively: CLINYC maps to Central Park
(KNYC), and CLIMDW to Chicago-Midway (KMDW). Other CLI aliases and ambiguous
station references remain unknown. Degree-delimited positive temperature
ranges, explicit percentage/symbol comparisons, exact-percent outcomes and
monthly unemployment/inflation periods are recognized. A month followed by a
four-digit year is not interpreted as a day. Extraction is pattern-based,
not a full semantic rules engine. Passing a filter is not agreement.

This discovery queue assumes matching direction (NBA explicitly selects the
team outcome corresponding to Kalshi YES). Recognized
opposite directions are excluded from that queue, even if an independently
reviewed inverted relation might be useful. Unknown direction, threshold,
source or timing remains an explicit review gap; it is not inferred from a
shared title or a platform closing timestamp. For each profile JSON reports
comparison counts, rejection reason counts and up to 20 rejected examples with
parsed facts and source wording. Counts can exceed textual candidates because
rule screening runs first. Different reasons may apply to the same pair.

Existing exact ID pairs in `data/shortlist-pairs.json` are excluded from the
*new* queue as already tracked, including pending pairs. This is deduplication,
not a declaration that an old conflict is still current. Refresh those pairs
with `shortlist`; existing reviews and approvals are never modified by
`discover`. Other threshold/date combinations are not suppressed merely because
they share a series with a previously reviewed pair.

At most 50 textual survivors per profile are retained, then deduplicated across
profiles and ordered by the number of unparsed fact fields, lexical overlap,
and stable IDs. The top `-top` candidates (default 5, maximum 10) generate a
separate draft shortlist with no recorded positive review. Event and question
IDs are retained from API search metadata, without guessing missing IDs.
Unless `-scan-only` is set, their current rules, linked terms identity,
clarifications and selected general references are collected using the existing
shortlist collector. Even a complete collection remains `needs_review` with
unresolved scenario checks. There are no prices or order-book requests.

The command only writes stdout. JSON contains `draft_shortlist` and
`collected_evidence` when there are candidates; when none survive those fields
are omitted rather than emitting an invalid empty manifest. Nothing is appended
to saved shortlists or approval registries automatically. A later approval and
settlement-model review remain separate work.

Every request retains the existing ten-second timeout and 4 MiB response limit.
The command has a three-minute overall timeout. Page bounds (1..3), market caps,
continuation cursors, omitted records and partial failures are disclosed;
failed requests produce a partial report and a nonzero exit. Coverage warnings
set `incomplete=true` even when all requested responses succeeded. The API has
been observed returning pagination with `hasMore=true` but no events array on a
later weather page. That response remains a visible collection error, not an
empty end-of-catalog result; increasing page bounds is an explicit choice.

`reports/discovery-scan.json` records the first corrected default live sample:
five profiles, 5,994 cross-pairs screened, 5,951 recognized conflicts under the
same-direction hypothesis, one already tracked pair, and no new review
candidates. Remaining comparisons failed the text/shared-term threshold. The
sample had no request errors but did have bounded-coverage warnings. This
neither establishes full-catalog absence of overlapping contracts nor verifies
any arbitrage opportunity. Broaden profiles deliberately rather than relaxing
known rule conflicts just to populate the queue.

### Fed decision discovery

```sh
go run ./cmd/discover -family fed-decisions
go run ./cmd/discover -family fed-decisions -pages 3 -format json > /tmp/fed-discovery.json
```

The `central_bank_decision` family now includes a Fed-only profile using the
public `KXFEDDECISION` series and Gamma search for `Fed decision`. Dissent-count
and other unsupported Fed questions are omitted and counted. Calendar identity
comes from an explicit meeting month and year, never a ticker or closing time.
Title predicates distinguish cuts, hikes and holds, exact amounts, `>25bps` and
`50+ bps`; these boundaries are not treated as equal. Instrument, rounding and
exception policies are retained when recognized. Explicit next-meeting fallback
versus scheduled-date cancellation policies are screened as conflicts. Missing
policies remain unknown, and title predicates must still be reconciled with
primary rules and linked terms. Matching ordinary outcomes does not establish
identical exceptional payouts. Trading deadlines retain their existing coarse
window semantics.

The existing December Fed hold pair remains tracked with its prior conflict;
discovery neither re-approves it nor changes the shortlist or registry. New
survivors receive the existing rule-evidence collection and `needs_review`
status. No order books, fees, trading or credentials are used by this command.

`reports/fed-discovery-scan.json` records the December 2, 2026 live check:
five in-window markets per venue, 25 cross-pairs, one already tracked,
24 recognized conflicts (all include the explicit exception-policy difference),
and zero new candidates. There were no request errors; Polymarket search had
more pages, so coverage is bounded. The report is a diagnostic snapshot, not
an approval or a verified arbitrage result.

### Weather rejection audit

`reports/weather-rejection-audit.json` records a December 2, 2026 focused review,
with refreshed bounded scan evidence in `reports/weather-discovery-audit-scan.json`.
The December 3 NYC 56–57°F pair shares a displayed date/bracket but uses LaGuardia
routine METAR observations versus Central Park Weather Company values, and has
different missing-data fallback mechanisms. Chicago sampled contracts use
O’Hare versus Midway and did not share exact two-degree brackets. None was approved.

Weather date extraction now recognizes an explicit day-first apostrophe year in
the first rule paragraph (for example `3 Dec '26`) and reconciles it with the title.
Contradictory dates stay unresolved. Later fallback dates, URL dates and clocks
are not observation dates or instants. Daily local-time windows, DST, publication
cutoffs, rounding and corrections remain manual review dimensions. These parser
corrections preserve the station/source conflicts in all 528 sampled cross-pairs.

### NBA game-winner discovery

```sh
go run ./cmd/discover -family nba-games
go run ./cmd/discover -family nba-games -pages 3 -format json > /tmp/nba-discovery.json
```

The NBA profile now searches `NBA vs` rather than broad season futures. NBA
search pages are capped at two events (or a smaller `-events` value) to keep
large nested prop catalogs within the existing 4 MiB response cap. Search still
is bounded and may return futures first. Unsupported family records are counted;
page continuation is reported. Spreads, totals, props, futures, three-outcome
markets, unrecognized aliases, missing/distinct-asset failures and unsupported
rule wording are excluded. No catalog fields are guessed from array position.

Only explicitly typed `moneyline` markets with two recognized team labels,
matching matchup wording and two affirmative winner-to-outcome rule clauses
enter the NBA path. Original labels and asset IDs remain linked. The selected
team can be the first or second array outcome; JSON contains the explicit mapping
to Kalshi YES and the opponent as the ordinary-result NO hypothesis. `same` in an
NBA draft refers to this selected outcome, not a literal Polymarket YES label.
No-result payouts may break this relationship, so it is never treated as verified.

Kalshi recognition requires `KXNBAGAME`, an explicit original-date game-winner
rule and a matching YES team subtitle. A narrow NBA alias table distinguishes
Los Angeles C/Clippers from Los Angeles L/Lakers; bare Los Angeles is unknown.
Matching uses the two teams and original scheduled calendar date in rule wording,
never trading close times or ticker dates. UTC trading deadlines can be on a
following day. The original scheduled date is separately bounded with one day
of UTC/local-date tolerance; that tolerance is not used to merge game identities.
Multiple different game/market identities for the same teams/date are withheld
as ambiguous. Original start wording is retained and game identity still needs
manual review; cross-platform game IDs and identical tipoff times are not proven.

For NBA only, the reported score of 1 means parsed team/date mapping matched,
not shared-word similarity, probability, settlement equivalence or profit. Known
team/date, winner, overtime and no-result-policy differences are screened.
Missing overtime, postponement, abandonment and final-result semantics remain
unresolved. JSON additionally retains up to 20 same-game rejection examples so
relevant rule conflicts do not disappear among unrelated cross-pairs.

Survivors get a draft mapping and the existing evidence-collection workflow,
with additional game-identity, overtime, abandonment and no-result review rows.
Fresh rule capture checks the labels/assets again and fingerprints the mapping.
Literal YES/NO registry approval and price-monitoring paths remain unchanged:
team markets are supported here for discovery and research evidence only.
No approved registry entries, saved shortlist reviews, order books, prices,
credentials or orders are created by discovery.

`reports/nba-discovery-scan.json` records the December 3, 2026 three-page
read-only check: five Polymarket full-game moneylines, 36 Kalshi contracts and
180 cross-pairs. Ten comparisons shared parsed teams/original date (five games,
each with two Kalshi winner contracts); all ten had a recognized no-result
payout-policy difference. Polymarket's 50–50 clause and Kalshi's exchange fair-price
clause are retained in the same-game examples. Zero new review candidates were
produced, with no request errors and further Polymarket pages available. This
removes an outcome-format discovery gap; it does not verify equivalent payouts.

### NBA settlement scenario research

```sh
# Verify public API rules, outcome assets and linked terms PDF, then assess:
go run ./cmd/settlement -nba
# Reproduce the saved example without network access:
go run ./cmd/settlement -nba -offline
# Full bound rules, source excerpts and explicit per-leg payouts:
go run ./cmd/settlement -nba -format json
```

`data/nba-settlement-model.json` is a version-2 `nba_game` research model for
the December 3, 2026 Jazz–Trail Blazers pair. It is separate from the approval
registry and does not roll forward to new dates. `-nba-model` selects another
explicit research file. The original nomination command/profile is unchanged.
Live mode requires current active market records; failed refreshes withhold the
table. Changed rule/asset fingerprints return `rules_changed` and clear the saved
scenario payouts. Use `-offline` to inspect historical saved wording after the
example closes; offline mode does not verify current rules.

Ten documented scenarios cover both regulation winners, both overtime winners,
postponement within both windows, delay beyond Kalshi's window, no start beyond
both windows, cancellation, abandonment and a disputed result. The table is a
source-backed interpretation of explicit hypothetical facts, not automatic rule
semantics or an exhaustive review. The reviewed linked `BASKETBALLGAMEWIN` PDF
now supports a conditional full-game overtime interpretation: its default is
regulation plus overtime unless another period is specified, and the captured
winner predicate specifies no override. All five pages were extracted and visually
reviewed. The model binds the PDF URL, SHA-256 and reviewed extraction; live mode
refreshes the series link and digest as well as API rules/assets. A changed link
or digest withholds the table; fetch failures return an error without payouts.
The extraction is manually reviewed research, not an automatic legal parser.

`reports/nba-terms-review.json` records this review and its limits; the PDF is saved
under `reports/sources/`. No separate Additional Details disclosure was located
in the public game page. This does not establish that none exists. Additional
instructions, governing-league rules and Rule 7.1 review remain incompletely
verified, so the overtime interpretation cannot approve the pair.

Each known payout explicitly states both selected/opponent amounts. Nominal
arithmetic uses exact rational numbers; neither unknown nor void outcomes get
numeric payouts or inferred complements. A Polymarket 50–50 fallback therefore
shows $0.50/$0.50 while Kalshi fair-price settlement remains unknown. Each package
then pays $0.50 plus its Kalshi leg: a leg below $0.50 would make that package pay
below $1, but no realized fair price or positive payout floor is asserted.
These are payouts before purchase costs, fees or execution, not profits.

`reports/nba-settlement-scenarios.json` records the updated rule check:
five aligned modeled cases, five unresolved, zero fully quantified conflicts
and an unknown overall modeled payout floor. The zero quantified-conflict count
does not erase the discovery-stage policy difference; an unspecified fair price
prevents a complete numerical comparison. Even a fully specified compatible NBA
research table cannot return the approval-enabling `compatible_in_model` status.
No registry status, order books, pricing or trades are changed.


### Fed and unemployment settlement review

The December 3, 2026 refresh of the two tracked pairs is documented in
`reports/fed-unemployment-review.json`. Both remain blocked from price comparison
and approval. The current public API rules and linked terms match the earlier
snapshots; a change to the general Polymarket resolution reference made their
saved reviews stale. Only these two manual reviews were refreshed after reviewing
that change; other pairs retain their existing evidence bindings.

```sh
go run ./cmd/shortlist -pair-id december-fed-no-change
go run ./cmd/shortlist -pair-id november-unemployment-threshold
```

`reports/fed-settlement-scenarios.json` and
`reports/unemployment-settlement-scenarios.json` contain explicit, hypothetical
per-leg and package payouts with saved rules, source excerpts and document hashes.
These are manual research reports, not new executable settlement profiles.
Kalshi PDFs are archived in `reports/sources/`. Official schedule links and the
limits of the market-page/clarification review are recorded in the comparison.

For the Fed pair, a December cut statement first released after Polymarket's
next-meeting fallback but before Kalshi expiration can give Polymarket YES and
Kalshi NO. The two same-relation packages then pay $2/$0 rather than $1/$1 under
the captured default rules. The scenario assumes the original meeting occurred,
so it does not incorrectly invoke Kalshi's canceled-meeting fallback.
For unemployment, the last available month and a later November print can fall
on different sides of 3.8%, breaking the ordinary inverted mapping. Revision
and discretionary-review cases remain unresolved; no overall floor is asserted.
No approval registry, pricing, order books or trading behavior is changed.


### Early settlement screening in discovery

Discovery now screens supported API rule clauses before selecting its top review
candidates. The JSON `settlement_screen` separates `known_conflict`,
`documented_match` and `unresolved` checks for cancellation, missing-data
fallback/deadline policies and revisions. Recognized policy differences exclude
a candidate from the new queue; unknown or unsupported wording remains visible
and never counts as agreement. Different trigger types are not compared as if
they described the same missing-result scenario. Revision exclusion after
Expiration does not prove inclusion before Expiration and therefore stays
unresolved against a first-release policy unless inclusion is explicit.

Supported clauses are deliberately narrow. Examples, exceptions, negated
contexts and multiple recognized policies remain unresolved. Only primary and
secondary API rules are parsed; titles and trading close times do not establish
settlement policies. Linked PDFs, Additional Details, clarification completeness
and full scenario coverage remain a mandatory manual-review gap. This screen
always reports `pricing_eligible: false`, including when all three narrow policies
match; it never approves a registry entry or initiates price requests.

Candidates with more documented policy matches rank ahead of text similarity,
both before the per-profile top-50 cap and in the final review queue. Text and
structural filters still apply. Output reports settlement rejections separately
from unresolved pairs; counters cover text/structure survivors, not every raw
cross-pair. At most 20 settlement rejection examples retain source excerpts.
A high-priority candidate is an efficient review target, not a verified hedge.

A separate additional-profile manifest selects verified Kalshi GDP, payroll and
retail-sales series without expanding the default scan:

```sh
go run ./cmd/discover -profiles data/discovery-additional-families.json -pages 2 -events 3 -max-markets 100 -horizon 2160h -top 5
# Full bounded scan, rules, unknowns and continuation:
go run ./cmd/discover -profiles data/discovery-additional-families.json -pages 2 -events 3 -max-markets 100 -horizon 2160h -top 5 -format json
```

The saved December 3, 2026 run in `reports/settlement-discovery-scan.json` sampled
13 Polymarket/9 Kalshi GDP markets, 12/32 payroll markets and 22/0 retail-sales
markets inside the reported-deadline window. One GDP wording candidate survived:
Polymarket `6390711` / Kalshi `KXGDP-27JAN28-T4.0`, both about Q4 2026 growth above
4.0%. It has zero documented settlement-policy matches and four unresolved
dimensions (including full review); it is not approved or price eligible.
Detailed public evidence was collected successfully. Retail-sales search hit the
page bound, so the report is incomplete and cannot establish absence of matches.
Series-selection provenance is saved in `reports/settlement-discovery-series.json`.
The new economic families use generic structural recognition: unparsed period,
measurement, source and threshold details must still be checked manually.


### Q4 2026 GDP candidate review

The discovery candidate Polymarket `6390711` / Kalshi `KXGDP-27JAN28-T4.0` is now
tracked as `discovered-6390711-kxgdp-27jan28-t4.0`, preventing repeated inclusion
in the new discovery queue. Its current evidence-backed shortlist review reports
recognized fallback-policy conflict and leaves exact outcome mapping unresolved.
No approval registry entry or price comparison was created.

```sh
go run ./cmd/shortlist -pair-id discovered-6390711-kxgdp-27jan28-t4.0
```

`reports/gdp-pair-review.json` records API rules, market-page observations and
source limitations. `reports/gdp-settlement-scenarios.json` documents ten
hypothetical cases: four aligned under their stated assumptions and six
unresolved. These are manual research reports, not an executable settlement
profile. Kalshi's two-page GDP terms PDF is archived in `reports/sources/`.
The public Market Rules section was reviewed at Above 4.0%; its full-rules link
was verified to have the same PDF digest as the series API link.

Both contracts use the ordinary seasonally adjusted annualized BEA real GDP
Advance Estimate for Q4 2026. Polymarket's title says greater than 4.0%, but its
event bracket label is `≥4.0%` and its rule assigns a shared boundary to the
higher bracket. Kalshi explicitly uses strict greater-than. The exact-4.0
Polymarket payout remains unresolved. A separately labeled conditional branch
shows $2/$0 package payouts if the inclusive Polymarket interpretation applies;
it is not reported as a verified settlement or an actual loss.

Polymarket explicitly permits a second/third estimate if the Advance Estimate is
absent, then uses a next-quarter publication-date fallback. Kalshi has an
Advance-Estimate predicate and an expiration-based previous-quarter fallback.
Kalshi's three-month wording and API latest-expiration date are not silently
reconciled; neither are pre-expiration correction treatment and legacy Rulebook
references. No overall payout floor or equivalent-pair approval is asserted.
Supplemental event bracket evidence is in `reports/gdp-event-boundary-evidence.json`;
its extraction is separately hashed and is not automatically refreshed by the
standard shortlist fingerprint. Future review must recheck it and market-page
instructions. The earlier discovery scan is retained as historical evidence.

### Read-only Polymarket YES/NO cost scanner

```sh
go run ./cmd/complete-set -limit 5 -quantity 100
# One explicitly selected active market:
go run ./cmd/complete-set -market-id 559652 -quantity 100 -format json
# Continue a bounded catalog page:
go run ./cmd/complete-set -limit 5 -offset 5 -quantity 100
```

This command reads bounded Gamma pages (1–20 records each; one page by default)
or one market ID and the actual
YES and NO best asks. It never authenticates, submits orders, reads balances,
merges positions or redeems collateral. It does not use Gamma indicative prices
or infer an ask from the opposite bid. The default requested size is 100 gross
shares per outcome; available size is the smaller whole-share capacity at the
two best asks. Deeper levels are not consumed and fills are not guaranteed.

Market readiness, explicit protocol version, condition ID, two distinct literal
YES/NO assets and consistent negative-risk flags must be available. Standard and
negative-risk conditions are both conditional research targets; the applicable
adapter/Router route and actual merge eligibility are not individually verified.
Both CLOB minimum-size fields and Gamma's documented minimum order notional are
enforced conservatively. Each leg must pass both checks. A result below either
minimum is withheld, rather than suggesting an order that may be rejected.

Fee metadata comes from the selected market, never a category default. Fee-free
markets need explicit `feesEnabled=false`; fee-enabled markets require an
explicit rate, `exponent=1` and `takerOnly=true`. Missing/unsupported fees withhold
the net comparison. The supported estimate follows the current
[Polymarket fee formula](https://docs.polymarket.com/trading/fees.md); it rounds
upward to five decimal places per leg. Actual fees may be split and rounded per
fill, so this is an estimate rather than an execution-cost guarantee.

The primary cost estimate now uses collateral fees, supported by the current
official exchange implementations and SDK budget calculation. Candidate status
and ranking use `documented_fee_benchmark_minus_cost`, normalized per gross pair.
The older token-deduction scenario remains only as an explicitly labeled stress
comparison. Its `lower_of_fee_treatment_differences` JSON field is historical
comparison data and does not drive pricing. Actual fill accounting, net balances
and merge eligibility remain unverified. Costs and benchmarks are nominal
collateral units, not guaranteed redeemable USD.

Polymarket documents balanced-set merges in its
[position management guide](https://docs.polymarket.com/trading/positions/manage.md).
The scanner uses that mechanism only as a conditional benchmark, not proof that
each market's exceptional settlement pays $1 or that a merge can be executed.
Cancellation, split, fair-price, void and similar wording is flagged for review;
an absent flag does not verify the rules or the completeness of clarifications.
No registry approval or guaranteed-arbitrage conclusion is produced, even when
the documented-fee estimated difference is positive (`positive_candidate_needs_review`).

Both API timestamps and local receipts are checked at one final evaluation time
after all book requests complete. Defaults are `-max-age 60s` and `-max-skew 3s`;
missing/stale/future timestamps or excessive outcome-book skew withhold the
comparison. Negative results, skipped markets and partial request failures remain
visible. JSON retains original rules, fee inputs, identities and timestamped
books. A next-offset hint is not evidence that further records exist.

`reports/complete-set-scan.json` saves the five-market live smoke test: four
non-positive estimates and one market below the conservative order minimum.
No positive candidate or verified arbitrage was found in this bounded sample.
Funding, conversion, collateral depeg, transaction and redemption costs are
excluded, and the two outcomes are separate snapshots with execution risk.


### Bounded multi-page complete-set scan

```sh
go run ./cmd/complete-set -limit 20 -pages 5 -max-markets 100 -max-requests 250 -quantity 100 -top 10 -timeout 3m -report reports/complete-set-bounded-scan.json
```

The scanner supports 1–10 pages and up to 200 unique evaluated markets. Default
behavior remains one five-record page. `-max-markets` defaults to 100;
`-max-requests` defaults to 250 (maximum 500) and counts Gamma fetches plus each
individual YES/NO book fetch. Both outcome requests must fit in the remaining
budget before either starts. Pages and markets can also be capped independently.
No credentials, orders, merge calls or price-guarantee behavior was added.

Offsets advance by raw API rows, including filtered or invalid records; a page
containing only filtered rows does not falsely terminate pagination. Duplicate
market IDs are evaluated once. The final page is narrowed to the remaining
market allowance, avoiding silent loss of an unprocessed page remainder. Offset
pagination may still shift as the live catalog changes, so bounded coverage is
not a full-catalog or stable-snapshot claim. The next-offset hint describes
catalog progress only: failed or budget-skipped books need a retry by market ID.

The report summarizes priced, skipped, unavailable and positive-candidate counts.
Priced rows sort by the documented collateral-fee difference per gross pair, descending,
using exact decimal arithmetic. Unpriced rows follow. `-top` limits detailed text
output only; JSON and the saved report retain every evaluated market, including
negative results and the reasons a comparison was withheld. A positive estimated
difference still means manual review, fresh quotes and net-balance/merge-path
verification are required; it never establishes executable arbitrage.

`-report` writes a complete JSON report to the explicit path. The parent directory
must exist. The write uses a private temporary file and atomic replacement so a
failed write does not truncate the previous report. Successful partial results
are saved even if a later catalog or book request fails; that run returns an
error after printing its partial report. Intentional request-budget omissions are
reported separately. The `incomplete` flag indicates failed requests/validation,
invalid records or budget omissions; missing asks or stale exchange snapshots
are separately counted as unavailable comparisons. Reaching an intentional page
or market limit always leaves full-catalog coverage unproven.

The saved 100-market run in `reports/complete-set-bounded-scan.json` used five
Gamma requests and 200 book requests: 10 priced, 50 skipped and 40 unavailable,
with zero positive candidates. The skipped rows were 48 below minimum and two
with insufficient top liquidity; unavailable rows were 14 missing asks and 26
stale/invalid snapshots. These observations describe this sample only. Original
freshness, minimum-size and fee gates remain in force; no missing quote was
turned into a zero-cost leg or a positive estimate.


### Coverage: automatic size, one stale-book refresh and continuation

The preceding pagination work is committed separately. Coverage options remain
opt-in; fixed `-quantity` and the default single-page behavior are preserved.

```sh
# Rerun the first bounded sample using the smallest feasible gross size:
go run ./cmd/complete-set -limit 20 -pages 5 -max-markets 100 -max-requests 250 -auto-size -max-auto-quantity 10000 -refresh-stale -max-refreshes 20 -timeout 3m -report reports/complete-set-coverage-scan.json
# Continue at the saved next_offset, rather than scanning the first page again:
go run ./cmd/complete-set -resume-from reports/complete-set-coverage-scan.json -limit 20 -pages 5 -max-markets 100 -max-requests 250 -auto-size -max-auto-quantity 10000 -refresh-stale -max-refreshes 20 -timeout 3m -report reports/complete-set-coverage-next.json
```

`-auto-size` computes the smallest whole gross-share quantity meeting the existing
minimum-size and minimum-notional requirements on both legs. It rounds required
size upward, requires that size at both actual best asks, and respects
`-max-auto-quantity` (default 10,000; maximum 1,000,000). It does not consume deeper
levels, optimize profit or assume gross purchases leave equal net inventory.
When no feasible size exists, the comparison stays withheld. In auto mode,
`-quantity` is not the selected size; the result's `automatic_sizing` records the
required minimum, top capacity, cap, selected size and reasoning.

Because selected sizes can differ, ranking compares the documented collateral-fee
margin divided by gross quantity using exact rational arithmetic. JSON and text
also show a per-gross-pair estimate (displayed to twelve decimal places). Neither
this normalization nor a positive estimate verifies profit or merge eligibility.

`-refresh-stale` rereads both outcome books once for a stale/invalid timestamp or
excessive YES/NO skew. At most `-max-refreshes` markets (default 20; maximum 200)
are retried, and each retry reserves two calls from the same `-max-requests`
budget. There are no repeated retry loops or extra unmetered requests. An
unchanged exchange timestamp remains stale even when local receipt is new.
A failed refresh cannot fall back to an earlier positive estimate. Every result
is reassessed at the final scan time, so even a refreshed quote can age out while
later requests run. Refresh attempts and resulting priced counts are reported.

`-resume-from` reads `next_offset` from a compatible complete-set JSON report,
with a 32 MiB input bound. It cannot be combined with `-offset` or `-market-id`.
`-offset` remains available for an explicit starting position. Continuation is
catalog progress only; changing catalogs can still shift offsets, and old failed
books are not automatically retried by continuing to the next page. Original
request, age, fee, identity and settlement-review safeguards remain in force.

`reports/complete-set-coverage-summary.json` compares the saved runs. The first
100-record rerun priced 53 markets (previous fixed-size run: 10), skipped two,
and withheld 45; its 20 refreshes produced no additional priced result. The
continuation sampled offsets 100–199, pricing 47, skipping 21 and withholding
32; 12 refreshes again produced no additional priced result. Neither run found
a positive candidate. These were separate live observations, so changing prices,
liquidity, timestamps and catalog ordering prevent a controlled causal comparison.
Both full reports are retained alongside the compact summary.


### Official-source cost-model validation

`reports/complete-set-cost-model-review.json` records current official document
hashes and pinned official exchange/SDK source references. This is source
validation, without empirical fills or deployed-bytecode verification.

Current CTF Exchange V2 and Polymarket V2 Exchange source charge taker BUY fees
in collateral alongside notional. The official SDK likewise includes fees in
the buy spending budget. The scanner therefore uses the documented collateral-fee
estimate as its primary model (`documented_collateral_fee_model_v2`, a model
revision that applies to both supported position systems). A token-fee inventory
haircut no longer determines ranking or candidate status. Fee estimates still
round aggregate legs upward; actual per-fill rounding remains unverified.

The official order workflow explicitly describes CLOB `min_order_size` as shares;
Market Details describes Gamma `orderMinSize` as a USDC notional minimum. They
are distinct fields and the sources do not justify removing either gate. Both
remain enforced. A successful read-only comparison is not evidence that an order
would be accepted. Full balanced-set merges are documented, but wallet balances,
approvals, contract/module availability and transaction costs remain unchecked.

The review also found a real V2 metadata issue: a condition can be a 31-byte ID
or a 32-byte form carrying the final binary outcome byte. SDK normalization is
now mirrored for Binary/NegRisk modules, and both position IDs must match that
condition's outcomes 0 and 1. This fixes rejection of supported padded weather
conditions without accepting arbitrary IDs or weakening same-condition checks.

The reproducible small-sample selections are in
`data/complete-set-validation-samples.json`; the first selection is retained in
`reports/complete-set-validation-first-selection.json`. Both are bounded topic
convenience samples, not a representative category taxonomy. At most two events
were searched per topic and three literal YES/NO markets selected per category.
After a thin initial batch, one additional batch excluded those IDs and preferred
indicative probabilities near 0.5 solely for sampling. Those indicative values
never enter the cost engine: pricing still requires actual current asks.

Each selected ID was checked read-only with at most five fetches, one stale-book
refresh and an automatic size cap of 10,000. Full category reports and the compact
`reports/complete-set-category-validation-summary.json` preserve skipped and
unavailable results as well as any priced comparisons. None of these checks
submit orders, perform merges or establish a verified arbitrage opportunity.

```sh
# Recheck a selected ID from the validation manifest:
go run ./cmd/complete-set -market-id 7527647 -auto-size -max-auto-quantity 10000 -refresh-stale -max-refreshes 1 -max-requests 5 -format json
```

The two saved category batches checked 18 distinct market IDs: three comparisons
were priced (one each in the follow-up crypto, economics and V2 weather samples),
12 were skipped for insufficient top liquidity and three were unavailable.
No positive candidate was found. Per-market fetch budgets were respected: 56
Gamma/book fetches in total across the 18 checks, plus bounded selection queries.
All failures to price remain visible; this is a narrow convenience sample and
cannot establish category-wide opportunity absence or empirically verify fills.

### Bounded ask-depth estimates

The complete-set scanner can now price a hypothetical quantity across multiple
ask price levels on each outcome. Best-ask mode remains the default. For example:

```sh
go run ./cmd/complete-set -depth-levels 50 -auto-size -max-auto-quantity 10000 -limit 20 -pages 3 -max-markets 50 -max-requests 125 -refresh-stale -max-refreshes 10 -timeout 90s -report reports/complete-set-depth-scan.json
```

`-depth-levels` accepts 1..1000 price levels per side. The share cap, request
budget and final-time freshness checks still apply. This consumes the already
fetched book locally; depth comparison adds no network calls. Automatic sizing
chooses the smallest whole-share quantity meeting both CLOB share minimums and
Gamma minimum collateral notional using cumulative premium on each leg. It does
not optimize quantity for return. Capacity is capped at the supported maximum
of 1,000,000 whole pairs; liquidity beyond the selected level bound is excluded.
Insufficient depth withholds the complete-set cost rather than pricing a partial
pair or assuming the best price applies to the remaining shares.

Text shows weighted average prices and levels consumed; JSON preserves each
hypothetical level fill, including fractional shares at the final level, its
premium and its estimated fee. Exact rational arithmetic drives the calculations.
The [documented taker fee formula](https://docs.polymarket.com/trading/fees.md)
is applied at each consumed price and rounded upward to five decimal places per
price level. A level can contain multiple actual matches; this is an estimate,
not an upper bound on fees from unknown fill-level rounding. Legacy token-fee
stress calculations also use each level's own price. They do not drive ranking.

Reports compare depth coverage against best-ask coverage using the **same books,
sizing configuration and final evaluation time**. With automatic sizing, the two
modes may choose different quantities. `same_snapshot_best_ask_priced` counts
priced baseline rows; `additional_markets_priced_with_depth` counts rows priced
only by depth. Each depth row also records the baseline status, quantity and
estimated difference, when available. Unavailable/stale books, unsupported metadata and fee uncertainty
still prevent comparison. No orders, balances, approvals, merges or redemptions
are requested, and a positive estimate remains a candidate for manual review.

The saved `reports/complete-set-depth-scan.json` is a bounded 50-market scan with
50 ask levels per side and a 10,000-share automatic-size cap. It priced 34
markets versus 31 using best asks from those same snapshots, gaining three
comparisons. No positive estimated margin was found. Fourteen markets lacked
asks and two failed freshness checks. The scan used three Gamma requests and
104 book requests, including two bounded refreshes; the request cap was 125.
These observations describe that sample at its recorded times, not current
liquidity or a full-catalog conclusion.


### Four-category depth research sample

`data/complete-set-depth-category-samples.json` records a fresh public-search
selection of 40 distinct markets: ten each from Bitcoin, US GDP growth, daily
high temperatures and NFL championship winners. These are topic convenience
samples, not representative category coverage. One search page and at most five
events were inspected per topic; eligible markets were selected round-robin in
API order, with literal YES/NO outcomes only. Sports selection excludes ads,
halftime entertainment and attendance markets. No indicative prices were used.

| Topic | Selected | Priced with depth | Priced at best asks | Additional priced |
| --- | ---: | ---: | ---: | ---: |
| Crypto | 10 | 6 | 2 | 4 |
| Economics | 10 | 7 | 5 | 2 |
| Weather | 10 | 0 | 0 | 0 |
| Sports: NFL championship | 10 | 7 | 4 | 3 |
| Total | 40 | 20 | 11 | 9 |

No positive estimated margins were found. Two markets lacked sufficient bounded
depth, nine lacked asks, and nine had stale snapshots. All ten weather markets
were unavailable; that is a coverage limitation, not evidence of no opportunity.
The scan used 40 Gamma and 98 book requests, including nine one-time refreshes.
Selection used four successful public searches; four initial Python TLS failures
were followed by the system's certificate-verified HTTPS client. TLS verification
was never disabled. All 40 checks returned reports within their five-request caps.

Full reports, including unpriced outcomes, books, rules, fee metadata, timestamps
and same-snapshot baseline comparisons, are saved in
`reports/complete-set-depth-{crypto,economics,weather,sports}.json`.
`reports/complete-set-depth-category-summary.json` records totals, sampling bounds
and limitations. Each market has its own final evaluation time; categories are
not simultaneous snapshots. The best-ask baseline within each market uses the
same books, sizing configuration and evaluation time as the depth estimate.
Twenty priced rows were independently checked with decimal arithmetic for level
premiums, per-level fee rounding, complete quantities and final differences.

To repeat one selected market, substitute an ID from the selection manifest:

```sh
go run ./cmd/complete-set -market-id 2467206 -depth-levels 50 -auto-size -max-auto-quantity 10000 -refresh-stale -max-refreshes 1 -max-requests 5 -timeout 25s -format json
```

Quotes and results can change. No positive candidate required further review in
this sample. Any future positive estimate still requires current fee, freshness
and merge-route review; fills, wallet balances, approvals and actual merge
eligibility remain unverified. No orders or position operations were performed.

### Upcoming samples and repeated observations

A finite, read-only research helper selects upcoming NYC/Chicago weather and
NBA Finals, NHL Stanley Cup and NFL championship winners, alongside Bitcoin and
GDP markets. It runs the existing complete-set scanner for the same selected IDs
in several rounds. It uses Python 3.9+, `curl` with TLS verification enabled, and
Go; no Python packages, credentials or trading connection are required.

```sh
python3 scripts/observe_complete_sets.py --rounds 3 --interval-seconds 60 --per-family 2 --candidates-per-family 6
python3 -m unittest discover -s scripts -p 'test_*.py'
```

By default each of seven family queries inspects one search page and at most five
events, forming a pool of at most six metadata candidates per family. It then
checks both books and admits at most two markets per family. Selection requires active,
open, order-accepting books with precise future reported deadlines and literal
YES/NO outcomes. Weather must match tomorrow in the city's timezone, the city,
an explicit year-bearing event slug and the question's month/day. An unknown or
conflicting observation date is omitted. These metadata checks do not verify the
market's settlement rules. Sports filters exclude ads, entertainment and
conference winners from these specific championship samples.

Within each event, selection prefers Gamma's reported liquidity, then preserves
API order for ties; it cycles across returned events. This is sampling metadata,
not executable liquidity. No indicative prices enter selection or costs. A
reported liquidity value cannot establish that either side currently has asks.
Admission requires a fully priced, automatically sized scanner result with
complete YES/NO depth records. The existing identity, fee, minimum-size,
minimum-notional, exchange-age and skew gates remain unchanged. Both positive
and negative estimates can be admitted: the sign of the margin is not a filter.
Admitted liquidity is only a snapshot; it can disappear before the next check.
Subsequent stale or missing books stay in the observations, with no replacement
within a run.

Defaults cap the sample at 14 markets and 42 observations over three rounds,
with a 60-second minimum gap after each completed round. Each observation uses
50 ask levels, a 10,000-share automatic-size cap, the existing age/skew gates,
and at most five public requests including one paired-book refresh. Up to five
positive markets receive an additional bounded check at their previously
observed quantity. The default total public-request bound, including selection
admission checks and those rechecks, is 452: seven searches, at most 42
admission checks and 42 observations at five requests each, plus up to 25
positive-recheck requests. `--rounds` accepts 2..5, `--interval-seconds` 30..300,
`--per-family` 1..3 and `--candidates-per-family` 1..10 (at least `--per-family`);
the report records the resulting bounds.

Reports retain each metadata rejection, its ID/question and reason; bounded
eligible markets not sampled are listed separately. Each admission attempt
retains its complete scanner report or error, timestamps and exact rejection
status. Candidates not checked because a family target was reached are labeled
`not_screened`, not rejected for nonexistent quote evidence. Admission requests
are counted separately from observation rounds and included in the total budget.
The observer stops cleanly with zero rounds if no candidate qualifies.

Reports are saved after each selection, admission and observation using atomic replacement
in a new `reports/complete-set-observations-TIMESTAMP/` directory. An explicit
`--output reports/NEW-DIRECTORY` is also supported; existing directories are
refused. Failed checks are retained, positive values from failed/incomplete
reports are withheld, and interrupted runs save their partial results. No
standing automation is created. No report or scanner result is auto-approved.

The summary distinguishes positives at all observed rounds, intermittent or
changed positives, identity changes, never-priced markets and markets with no
observed positive estimate. Complete positive histories require the same
identity and fee metadata in every planned round. This only describes discrete
observations; it does not establish uninterrupted availability. Automatic sizes
can change between rounds, and separate market checks are not simultaneous.
Any positive recheck records identity/fee agreement and still withholds verified
arbitrage: wallet balances, approvals, actual fills and merge-route eligibility
remain unverified.

The earlier experiment, before book admission filtering, retains both selections:

- `reports/complete-set-observations/report.json`: initial API-order sample,
  12 markets checked three times; 12 priced observations versus nine at best asks.
- `reports/complete-set-observations-refined/report.json`: liquidity-ranked sample,
  14 markets checked three times; 18 priced observations versus nine at best asks.
  All seven families were represented, including NBA, NHL and NFL. Six markets
  priced in each round, including one upcoming NYC weather market; the other
  observations lacked sufficient depth or asks. No stale result was priced.

Both runs used at least 60 seconds between completed rounds. Across them there
were 78 observations of 23 distinct IDs and no positive estimated margin. This
is a short observation window, not evidence that opportunities never occur.
No positive required a follow-up fee/freshness/merge review. The initial sample
and all unavailable outcomes are preserved; the follow-up is an explicit
sampling change, not an improvement measured on identical market selections.
`reports/complete-set-observation-summary.json` records the comparison and checks.
Thirty priced observations were independently recomputed for complete quantities,
actual consumed levels, per-level fees and final differences; all request caps
and interval bounds were respected. The two runs plus one NHL wording inspection
used 249 public requests. This total spans two separately bounded experiments.

The refined run archives its executed observer source alongside its report.
The delivered helper additionally flags an unsuccessful positive recheck as an
incomplete run; mocked end-to-end tests cover that path. No such recheck was
needed in these saved live observations.

### Book-admission experiment

`reports/complete-set-observations-admitted/report.json` preserves the complete
admission and observation run. Its bounded metadata pool contained 42 candidates.
The observer checked 32, admitted ten, and rejected 22: 19 missing asks, one stale
snapshot and two insufficient-depth results. Ten candidates were not screened
because their family admission target had already been met. Another 203 metadata
rejections and 150 eligible markets outside the candidate bounds are recorded
individually; none are silently treated as usable quotes.

All ten admitted markets remained priced in three rounds: 30 priced observations
versus 15 at best asks from the same snapshots, with no positive estimated margin.
The cohort included two Bitcoin, two GDP, two NYC weather, one Chicago weather,
one NBA and two NHL markets. No NFL market qualified in its six-candidate pool;
this does not establish absence across NFL markets. There were no replacements
between rounds. Admission describes a snapshot and cannot guarantee liquidity
at the next check or an actual fill.

The run used 195 public requests against its 452-request cap, with at least
60 seconds between completed rounds. Forty priced results (ten admission checks
and 30 observations) were independently recomputed for full quantities, consumed
ask levels, fees, minimums and final differences. No positive required a follow-up
review, and merge eligibility remains unverified. The compact findings are in
`reports/complete-set-admission-summary.json`.

This sample is conditioned on usable quotes and supported fees. Its observation
coverage cannot be compared causally with earlier runs using different selected
markets and times, and a short negative run cannot establish that opportunities
never occur.

### Sell-side complete-set research

`cmd/complete-set-sell` estimates proceeds from selling equal quantities of YES
and NO into their actual bid books. It uses a separate command and JSON schema
so sale proceeds cannot be confused with buy-side premiums or legacy token-fee
stress calculations. The buy-side command and observer remain available.

```sh
go run ./cmd/complete-set-sell -auto-size -limit 5 -depth-levels 50 -refresh-stale
go run ./cmd/complete-set-sell -market-id 559651 -quantity 100 -depth-levels 50 -format json
```

It fetches a single bounded Gamma page (`-limit` 1..20, `-offset`), or one explicit
market ID. `-max-requests` defaults to 100 and covers metadata, both outcome books
and optional one-time paired refreshes. Both requests must fit the remaining
budget before a pair begins. `-report PATH` atomically saves the full JSON report;
the destination parent must exist. Every fetched row is assessed at the final
scan time. Failures and unavailable books are retained; partial responses with
errors never provide proceeds estimates. Offsets count raw catalog records and
are continuation hints, not evidence of full coverage or successful quotes.

Bid depth is consumed in descending price order, including fractional fills at
the final level. JSON includes per-level gross proceeds/fees, weighted bid prices,
full timestamped books, required inventory, rules and fee/minimum metadata.
Fixed quantities are whole shares per side, 1..1,000,000. `-auto-size` chooses the
smallest whole-share quantity meeting both conservative minimum gates, within
`-max-auto-quantity` (default 10,000) and the configured depth bound; it neither
reads balances nor optimizes profit. Missing bids are never inferred from asks,
complements or Gamma indicative prices. Insufficient depth withholds a full-pair
comparison rather than substituting partial proceeds.

Shared code enforces the same market readiness, protocol/position identity,
negative-risk consistency, timestamps, receipt age, skew, tick and depth checks
as the buy scanner. Fee metadata must be explicit and supported. The
[documented fee formula](https://docs.polymarket.com/trading/fees.md) is applied
per consumed bid level, rounded upward to five decimals as an estimate. SELL
fees are deducted from collateral proceeds; each leg must cover its own estimated
fees. Multiple actual matches at one level can round differently.
`reports/complete-set-sell-cost-review.json` records the official documents and
pinned exchange source inspected for the model.

`net_proceeds_minus_benchmark` equals estimated gross sale proceeds minus fee
estimates minus the nominal quantity of collateral for the balanced set. A
positive value is labeled `positive_candidate_needs_inventory_review`, never
verified arbitrage. It requires existing balances or an independently verified
split route; no short selling is assumed. For existing positions, this nominal
benchmark is not actual acquisition or opportunity cost. The
[position documentation](https://docs.polymarket.com/trading/positions/manage.md)
does not establish that a particular wallet can split or sell. Balances,
approvals, operational eligibility, actual fills, split costs, gas, funding,
conversion and collateral parity remain unverified or excluded. No orders,
credentials, wallet queries, splits, merges or redemptions are performed.

The Go tests cover descending bid depth and fractional fills, price-specific
fees, automatic minima, insufficient/missing bids, metadata and freshness gates,
request reservation, bounded refreshes and partial-response failures. Existing
buy-side tests and the Python observer tests remain part of validation.

The saved live sell-side sample checked 19 distinct markets: five from a bounded
catalog page and 14 topic IDs (the first two metadata-ranked candidates per family
from the prior pool, regardless of buy-side admission). Nine markets priced;
eight lacked bids, one lacked sufficient bid depth and one remained stale after
its bounded refresh. No positive net-proceeds-minus-benchmark estimate was found.
All nine priced results were independently recomputed from consumed bid levels,
quantities, fees and minimums. The runs used 55 public requests against their
combined cap of 91. Full reports and retained unavailable outcomes are in
`reports/complete-set-sell-catalog-scan.json` and
`reports/complete-set-sell-topic-scan.json`; findings are summarized in
`reports/complete-set-sell-summary.json`. No inventory or route was verified, and
this bounded convenience sample does not establish absence of future opportunities.


### Fresh payroll cross-platform review (December 10, 2026)

A bounded payroll-family discovery run sampled 12 Polymarket and 13 Kalshi search
records and screened 156 cross-pairs. The keyword search included annual
unemployment outcomes; these counts are not twelve verified payroll contracts.
Ninety-nine cross-pairs had recognized structural conflicts, and 13 survived
wording/structure screening with unresolved settlement facts. The top three
were captured as unapproved research candidates. Raw results are in
`reports/payroll-discovery-2026-12-10.json`; no order books were requested.

Manual review narrowed to two comparisons around the December 2026 BLS payroll
release, which the official schedule currently places on January 8, 2027:

| Comparison | Proposed mapping | Finding |
| --- | --- | --- |
| Polymarket 7578669: lose jobs; Kalshi KXPAYROLLS-26DEC-T0: above zero | Inverted YES | At zero both YES outcomes are false, so inversion fails. |
| Polymarket 7578675: at least 125k; Kalshi KXPAYROLLS-26DEC-T125000: above 125,000 | Same YES | At exactly 125,000, the inclusive and strict predicates disagree. |

These are ordinary-value counterexamples, not forecasts or actual resolutions.
Each can make one putative complementary package pay zero under the stated
mapping; this does not claim every possible package fails. Six explicit cases
are retained in `reports/payroll-settlement-counterexamples-2026-12-10.json`.

Delayed releases also prevent a documented equivalence finding. Polymarket falls
back to the last available month at the next scheduled monthly release date;
Kalshi ties fallback to Expiration and allows a longer wait or earlier expiration
after a non-release announcement. Kalshi's generic three-month wording and API
April 9 latest expiration were retained without silently reconciling exact dates.
The API source URLs point to PPI despite the primary rules and terms identifying
employment; this discrepancy remains unresolved. Correction, cancellation and
dispute handling were not proven identical. Neither a common agency name nor a
similar trading-close timestamp establishes equivalent payouts.

Both pairs are now tracked in `data/shortlist-pairs.json` with current evidence
fingerprints. Revalidation reports one aligned, three conflicting and four
unresolved review dimensions for each pair. The captured API/clarification
snapshots and interpretations are in `reports/payroll-shortlist-2026-12-10.json`;
findings and source limitations are in `reports/payroll-pair-review-2026-12-10.json`.
The two-page linked Kalshi terms PDF and supplemental event bracket metadata are
archived under `reports/sources/`. Supplemental event labels are separately hashed
and must be rechecked; they are not bound by the standard shortlist fingerprint.
The BLS schedule was inspected on the official web page, but direct download
returned HTTP 403; the saved schedule file is an explicitly labeled factual
extraction, not an archived HTML body.

```sh
go run ./cmd/shortlist -pair-id december-payroll-loss-vs-above-zero
go run ./cmd/shortlist -pair-id december-payroll-at-least-125k
```

No approval registry entry was added or modified, no pair passed review, and no
cross-platform price comparison or trading was performed. API metadata may
contain prices, but those fields were not used to compare costs. Question-level
clarifications, all strike-specific Additional Details and the latest governing
rulebook listing remain unverified; the two conflicts do not constitute an
exhaustive settlement model. Changes to bound evidence invalidate the saved
interpretations rather than silently retaining them as current.

### Structured rule-field discovery

`cmd/discover` now defaults to `-rules-exact=true`. It compares documented
contract fields rather than requiring shared wording. This changes discovery's
candidate admission, not the approval registry or price-comparison gate.
The earlier historical discovery reports used the wording-based path, which is
still available with `-rules-exact=false`. `-min-score` only affects that legacy
path; it is not a confidence score or a gate/ranking signal in exact-rule mode.
`cmd/matcher` remains the separate wording-based research tool.

```sh
# Bounded rules-first payroll scan; no books, pricing or approvals:
go run ./cmd/discover -rules-exact -profiles data/discovery-additional-families.json -family payroll-releases -pages 2 -events 3 -max-markets 100 -horizon 1440h -scan-only
# Full structured diagnostics across the three additional economic profiles:
go run ./cmd/discover -rules-exact -profiles data/discovery-additional-families.json -pages 2 -events 3 -max-markets 100 -horizon 1440h -scan-only -format json
```

Each venue gets an evidence-backed `RuleSpec`: event, reference period,
measurement, units, outcome kind, comparator, threshold(s), source,
observation event/time, and narrow cancellation, missing-data and revision
policies. Each field is documented, unresolved or internally conflicting.
Numbers are normalized without floats; `125k` equals `125,000`, while `>` and
`>=` remain different. Signed thresholds retain their sign. Monthly US payroll
loss is recognized as `<0` only when the primary rules identify the BLS payroll
measure and an explicit matching month/year. A display title contradicting the
primary predicate is never resolved by choosing the convenient interpretation.
Unsupported or compound primary comparisons remain unresolved rather than being
rescued by a simpler title.

The initial dedicated monthly-payroll parser recognizes the measure, BLS report,
reference period and explicit seasonal adjustment. Existing typed crypto,
weather and Fed facts contribute when supported, but missing instrument identity,
measurement, range endpoint inclusion or period details remain unresolved. This
is a finite pattern set, not a general natural-language contract interpreter.
Unsupported facts are not assertions that the contract itself lacks those facts.
Unknown year/month values are never filled from trading-close metadata, and
fallback dates are not substituted for the target observation period. Different
time-zone expressions stay unresolved until a verified instant can be established.
A settlement cutoff remains unresolved rather than being inferred from an API
expiration field. Source-name agreement does not verify all linked source URLs.

The search separates known field conflicts from unresolved mandatory ordinary
facts. Neither reaches the new candidate queue. All mandatory ordinary fields
must be documented and equal, with no recognized policy conflict, to become a
manual-review candidate. Missing policies remain explicit unknowns on that
candidate; matching expiration-based language cannot establish the same cutoff
instant without further evidence. Revision exclusions after different cutoffs
are not treated as proof of conflicting earlier corrections. Full linked terms,
clarifications and exceptional payout scenarios remain mandatory manual review.
Every rule comparison reports `pricing_eligible: false`, including a match of
all supported fields. No field match approves a registry entry.

Ranking uses documented field matches and unresolved-field counts, not wording
similarity. At most 50 candidates per profile and the configured final `-top`
are retained. Known-conflict and unresolved diagnostics each retain at most
20 examples per profile while their counters cover all sampled comparisons.
Tracked pairs stay out of the new queue. Existing page, event, market, timeout
and reported-deadline-window bounds still apply. These are bounded same-YES
comparisons: inverted mappings, discrete-domain boundary rewrites and one-way
payout guarantees are not automatically inferred. Evidence excerpts are capped
at 512 characters; full candidate contracts remain available for manual review.

The saved live run in `reports/exact-rule-discovery-2026-12-10.json` sampled
13/9 GDP, 12/13 payroll and 5/0 retail-sales Polymarket/Kalshi records. Of 273
cross-pairs, three were already tracked. Among 270 untracked comparisons, 154
had known field conflicts and 116 had unresolved ordinary facts; none entered
the review queue. All 154 untracked payroll comparisons were excluded, removing
the prior loss/gain wording suggestions. The 116 unresolved comparisons were
in GDP and require more extraction or manual research; they are not declared
incompatible. Retail-sales search reached its page bound, so the run is marked
incomplete and cannot establish full-catalog absence of equivalent contracts.

`reports/exact-rule-payroll-regressions-2026-12-10.json` separately replays the
two archived payroll comparisons through same-YES field matching; it is an
offline regression, not fresh quotes or an inverted-relation proof. The existing
manual counterexamples retain the inverted-zero and inclusive-125k findings.
`reports/exact-rule-discovery-summary-2026-12-10.json` records reconciled counters,
implementation hashes, limitations and verification. Tests cover a genuine
supported-field match with unrelated titles, all-unknown records, contradictory
predicates, negative/malformed amounts, required fields, temporal uncertainty,
policy differences, tracking, cancellation and diagnostic bounds. No approval,
order books, cross-platform price comparisons or trading were performed.


### GDP rule extraction and unresolved-comparison audit

GDP extraction now separates full-year growth from quarterly growth reported at
an annual rate. It recognizes explicit estimate vintages, real/nominal basis,
seasonal adjustment, signed thresholds and finite ranges. “Increases by more
than” preserves a strict boundary; “decreases by more than” maps to a negative
threshold. Bare range endpoints remain unknown unless explicitly documented.
The observation period is not inferred from a ticker or trading deadline.

Polymarket bracket labels are retained alongside titles and rules. Contradictory
labels such as ≥4% versus a strict >4% title block review rather than silently
choosing one. Shared-boundary wording requires separate reconciliation. Bracket
metadata participates in newly captured rule fingerprints, so previously saved
reviews may become stale even when the primary rules text is unchanged.

The fixed-catalog audit in
`reports/gdp-unresolved-resolution-summary-2026-12-10.json` revisits the same
116 previously unresolved comparisons: 54 annual-versus-quarterly measurements,
45 finite ranges versus one-sided thresholds, nine opposite directions, and
eight contradictory bracket labels. The last group remains unresolved about
actual payout; an internal metadata conflict is not proof of incompatibility.
The other 108 have recognized same-YES ordinary-field differences. Other missing
facts still require research. None is approved or eligible for pricing.

The summary links before/after evidence, the fixed catalog, source receipts and
fresh bounded discovery. API source captures are archived under `reports/sources`;
the refreshed Kalshi GDP terms matched the existing `reports/sources/GDP.pdf`
byte-for-byte. Linked PDFs are reviewed evidence, not automatically parsed by the
matcher. Repeat public metadata discovery with:

```sh
go run ./cmd/discover -rules-exact -profiles data/discovery-additional-families.json -family gdp-releases -pages 2 -events 3 -max-markets 100 -horizon 1440h -top 5 -scan-only -timeout 120s -format json
```

No order books, registry approvals or trading were involved. These results
cover this sample and same-YES mappings, not every possible equivalent pair.


### Follow-up on the eight GDP bracket comparisons

`reports/gdp-eight-comparison-review-2026-12-15.json` closes the equivalence
triage for the eight untracked comparisons involving Polymarket 6390711 and
Kalshi thresholds from 0.0% through 3.5%. Fresh public rules retain the same
Polymarket >4% title, ≥4% bracket label and shared-boundary policy. A common
hypothetical 3.9% ordinary release gives Polymarket NO under either reading and
Kalshi YES for all eight thresholds. At 4.1%, both are YES, also excluding an
inverted-equivalence claim. These one-decimal counterexamples require no choice
about exactly 4.0%. They assume a common timely ordinary release for research;
they are not a certification of actual or exceptional settlement behavior.

The matcher now retains the common numeric threshold when two supported GDP
readings differ only at equality. The comparator remains conflicted. This
exposes the cross-contract threshold mismatch without silently changing > into
≥. Tests cover all eight thresholds, the equal-threshold case, and contradictory
numeric bounds, directions and ranges. No conflicted pair reaches the queue.

Public event and market metadata, page snapshots and source receipts are
archived with the review. Current Kalshi terms match the existing GDP.pdf.
The shared-boundary wording supports an inclusive upper bracket, but no approved
exact-4% interpretation is recorded. Empty update text in the captured public
page is not proof that no further clarification exists. The separately tracked
4.0%-versus-4.0% pair remains blocked by its prior boundary and exceptional-rule
review. No registry approvals, order books, price comparisons or trading result
from this follow-up; different-threshold rejection does not evaluate one-way
hedges or baskets.


### Retail-sales coverage check, December 15, 2026

The retail-sales profile now searches `retail` and checks `KXUSRETAIL`,
`KXRETAIL` and `RETAIL`. The current calendar series returned 11 open contracts;
the two older US retail-sales series returned none. Broad search results had
included unrelated sales and political events. A narrow family guard now requires
an explicit aggregate US retail-sales subject in a title or primary conditional
rule before either venue's market is counted. It is a relevance filter, not
proof of rule equivalence; unsupported wording is omitted and may need research.

```sh
go run ./cmd/discover -profiles data/discovery-additional-families.json -family retail-sales -pages 3 -events 10 -max-markets 500 -horizon 2160h -top 5 -timeout 120s -format json
```

The saved `reports/retail-discovery-2026-12-15.json` run retained zero Polymarket
and 11 Kalshi markets, omitting 246 unsupported search records. It exhausted the
returned query/series pages without hitting a cap and generated no review queue.
There is no retail-sales pair to compare in this sample. Additional targeted and
unfiltered-status search results are recorded in
`reports/retail-sales-review-2026-12-15.json`. Two direct economic-tag catalog
cross-checks failed with HTTP 406, so supplemental coverage remains incomplete.
Search exhaustion is not proof of full-catalog absence.

The report preserves the current event and series source differences and a
manual review of the linked ECONSTAT terms. Legacy RETAIL terms are a separate
contract template and must not be substituted for KXUSRETAIL. No release-vintage,
source or exceptional-payout ambiguity was converted into agreement. Unknown
retail rule fields still block the exact-rule candidate queue.

Public source bodies are gzip-compressed under
`reports/sources/retail-sales-2026-12-15/`; `receipts.json` records request URLs,
retrieval times, original body hashes, stored archive hashes and failures. PDFs
are stored uncompressed. Metadata may contain incidental displayed prices; no
price or order-book endpoint, registry approval or trading action was involved.
Tests cover irrelevant political/company/foreign/retail-employment results,
filtering on both venues, and missing rules remaining unresolved.


### Confirmed live PCE family overlap, December 15, 2026

`reports/live-family-overlap-2026-12-15.json` records November 2026 monthly PCE
contracts open on both platforms: seven Polymarket headline contracts versus
eight Kalshi KXPCEHEAD contracts, and seven core contracts versus five KXPCECORE
contracts. Annual PCE outcomes returned by the same search are kept separate;
headline and core are not interchangeable measures. Public catalog/open flags
are evidence of current listings, not executable liquidity or user eligibility.

The next manual-review target is Polymarket `7359707` (headline monthly PCE at
most 0.0%) and Kalshi `KXPCEHEAD-26DEC23-T0.0` (above 0.0%). Their ordinary YES
predicates are complements if the same value applies, including exactly 0.0%.
The suggested relation is inverted and remains unverified overall. Full linked
terms, clarification coverage, delayed/missing-release treatment, precision,
cutoffs, revisions and exceptional payouts still require review. Kalshi event
metadata identifies BEA but its series metadata points to a SOFR source; this
source discrepancy is retained explicitly rather than silently corrected.

Public search, series, event and direct target-market responses are archived
with hashes under `reports/sources/family-overlap-2026-12-15/`. This is a research
report, not an approved registry or shortlist change. No price or order-book
endpoints were called and no trading action was performed.
