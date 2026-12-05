#!/usr/bin/env python3
"""Bounded public-market sampling and repeated read-only complete-set research."""
import argparse
from collections import Counter
from datetime import date, datetime, timedelta, timezone
from decimal import Decimal, InvalidOperation
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
from urllib.parse import urlencode
from zoneinfo import ZoneInfo

UTC = timezone.utc
ENDPOINT = 'https://gamma-api.polymarket.com/public-search'
MONTHS = {name.lower(): i for i, name in enumerate(
    ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August',
     'September', 'October', 'November', 'December'], 1)}
LIMITATIONS = [
    'Bounded topic convenience sample, not representative or full-catalog coverage.',
    'Literal YES/NO only; team-labelled outcomes are excluded.',
    'Weather dates come from explicit event slugs, not verified settlement rules; reported deadlines are metadata.',
    'Each market has its own evaluation time. Best-ask comparison uses the same snapshots and time within that market.',
    'Automatic quantities can differ between observations. Repeated positives do not prove continuous availability.',
    'Fees remain estimates; actual fill-level rounding and separate-leg execution are unverified.',
    'No orders, credentials, balances, approvals, merges or redemption operations. Merge eligibility remains unverified.'
]


def stamp():
    return datetime.now(UTC).isoformat()


def precise_time(value):
    try:
        if not isinstance(value, str) or 'T' not in value:
            return None
        parsed = datetime.fromisoformat(value.replace('Z', '+00:00'))
        return parsed.astimezone(UTC) if parsed.tzinfo else None
    except ValueError:
        return None


def weather_date(slug):
    match = re.search(r'-on-([a-z]+)-(\d{1,2})-(\d{4})$', str(slug))
    if not match or match[1] not in MONTHS:
        return None
    try:
        return date(int(match[3]), MONTHS[match[1]], int(match[2]))
    except ValueError:
        return None


def specifications(now):
    result = [dict(family='crypto-bitcoin', category='crypto', query='Bitcoin'),
              dict(family='economics-gdp', category='economics', query='US GDP growth')]
    for city, zone in [('NYC', 'America/New_York'), ('Chicago', 'America/Chicago')]:
        target = now.astimezone(ZoneInfo(zone)).date() + timedelta(days=1)
        query = f'highest temperature {city} {target.strftime("%B")} {target.day}'
        result.append(dict(family='weather-'+city.lower(), category='weather', query=query,
                           target_date=target.isoformat(), timezone=zone,
                           city_pattern=r'(?:new york city|nyc)' if city=='NYC' else r'chicago'))
    result.extend([
        dict(family='sports-nba', category='sports', query='NBA Finals champion',
             question_pattern=r'win the .*NBA (?:Finals|championship)'),
        dict(family='sports-nhl', category='sports', query='Stanley Cup champion',
             question_pattern=r'(?:win the .*Stanley Cup|be named the .*NHL Stanley Cup Champion)'),
        dict(family='sports-nfl', category='sports', query='Super Bowl',
             question_pattern=r'win the .*NFL league championship')])
    return result


def reject_reason(market, event, spec, now):
    try:
        outcomes = market.get('outcomes')
        if isinstance(outcomes, str):
            outcomes = json.loads(outcomes)
        binary = isinstance(outcomes, list) and sorted(str(x).strip().lower() for x in outcomes) == ['no', 'yes']
    except (ValueError, TypeError):
        binary = False
    if not binary:
        return 'non_literal_yes_no'
    if market.get('active') is not True or market.get('closed') is not False:
        return 'inactive_or_closed'
    if market.get('acceptingOrders') is not True or market.get('enableOrderBook') is not True:
        return 'orders_or_book_not_enabled'
    if not str(market.get('id', '')).isdigit():
        return 'invalid_id'
    deadline = precise_time(market.get('endDate'))
    if deadline is None:
        return 'missing_or_imprecise_reported_deadline'
    if deadline <= now:
        return 'reported_deadline_passed'
    pattern = spec.get('question_pattern')
    if pattern and not re.search(pattern, str(market.get('question', '')), re.I):
        return 'unrelated_sports_contract'
    if 'target_date' in spec:
        target = date.fromisoformat(spec['target_date'])
        if target <= now.astimezone(ZoneInfo(spec['timezone'])).date():
            return 'weather_target_not_upcoming'
        if not re.search(spec['city_pattern'], str(event.get('title', '')), re.I):
            return 'different_weather_city'
        observed = weather_date(event.get('slug'))
        if observed is None:
            return 'unknown_weather_observation_date'
        if observed != target:
            return 'different_weather_observation_date'
        # Require the question to agree with the explicit year-bearing event slug.
        question = str(market.get('question', '')).lower()
        month = next(name for name, number in MONTHS.items() if number == target.month)
        if not re.search(r'\bon '+month+r' '+str(target.day)+r'(?:\D|$)', question):
            return 'question_event_date_disagreement'
    return None


def reported_liquidity(market):
    raw = market.get('liquidityNum', market.get('liquidity'))
    try:
        value = Decimal(str(raw))
        return value if value.is_finite() and value >= 0 else Decimal(0)
    except (InvalidOperation, TypeError):
        return Decimal(0)


def select_markets(data, spec, now, cap, seen):
    counts, buckets, inspected, rejected = Counter(), [], [], []
    events = data.get('events') or []
    for event in events[:5]:
        inspected.append({key: event.get(key) for key in ['id', 'title', 'slug']})
        bucket = []
        for market in event.get('markets') or []:
            reason = reject_reason(market, event, spec, now)
            if reason:
                counts[reason] += 1
                rejected.append(dict(market_id=market.get('id'), question=market.get('question'), event_id=event.get('id'), reason=reason))
            else:
                bucket.append(dict(id=str(market['id']), question=market.get('question'),
                                   event_id=str(event.get('id', '')), event_slug=event.get('slug'),
                                   event_title=event.get('title'), reported_deadline=market.get('endDate'),
                                   observation_date=spec.get('target_date'),
                                   sampling_reported_liquidity=str(reported_liquidity(market))))
        bucket.sort(key=lambda market: -Decimal(market['sampling_reported_liquidity']))
        buckets.append(bucket)
    selected = []
    while any(buckets) and len(selected) < cap:
        for bucket in buckets:
            if len(selected) == cap:
                break
            while bucket:
                market = bucket.pop(0)
                if market['id'] in seen:
                    counts['duplicate'] += 1
                    rejected.append(dict(market_id=market['id'], question=market['question'], event_id=market['event_id'], reason='duplicate'))
                    continue
                seen.add(market['id'])
                selected.append(market)
                break
    return dict(specification=spec, selected=selected, omitted=dict(counts),
                returned_events=len(events), inspected_events=inspected,
                eligible_not_selected=sum(map(len, buckets)),
                metadata_rejections=rejected,
                not_sampled=[dict(market, reason='candidate_pool_bound') for bucket in buckets for market in bucket],
                pagination=data.get('pagination'))


def search(spec):
    params = dict(q=spec['query'], events_status='active', limit_per_type=5, page=1,
                  search_tags='false', search_profiles='false', keep_closed_markets=0)
    url = ENDPOINT + '?' + urlencode(params)
    # curl uses the system certificate store on macOS. TLS verification remains on.
    run = subprocess.run(['curl', '--fail', '--silent', '--show-error', '--max-time', '15',
                          '--max-filesize', str(8 << 20), url], capture_output=True, timeout=20)
    if run.returncode:
        raise RuntimeError(run.stderr.decode(errors='replace')[:2000])
    if len(run.stdout) > 8 << 20:
        raise ValueError('search response exceeds 8 MiB')
    data = json.loads(run.stdout)
    if not isinstance(data, dict) or not isinstance(data.get('events', []), list):
        raise ValueError('invalid search schema')
    return data, params


def atomic_json(path, data):
    handle, tmp = tempfile.mkstemp(prefix='.observe-', dir=path.parent)
    try:
        with os.fdopen(handle, 'w') as stream:
            json.dump(data, stream, indent=2)
            stream.write('\n')
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(tmp, path)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def check_market(binary, market_id, quantity=None):
    args = [str(binary), '-market-id', market_id, '-depth-levels', '50',
            '-refresh-stale', '-max-refreshes', '1', '-max-requests', '5',
            '-timeout', '25s', '-format', 'json']
    args += ['-quantity', str(quantity)] if quantity else ['-auto-size', '-max-auto-quantity', '10000']
    run = subprocess.run(args, capture_output=True, text=True, timeout=30)
    try:
        report = json.loads(run.stdout)
    except ValueError as error:
        raise RuntimeError(f'Invalid scanner report; exit={run.returncode}; {run.stderr[:2000]}') from error
    if (not isinstance(report, dict) or len(report.get('results', [])) != 1 or
            report.get('mode') != 'read_only_same_condition_complete_set_cost_scan'):
        raise ValueError('scanner returned an unexpected report schema')
    if report['results'][0].get('market_id') != market_id:
        raise ValueError('scanner market identity does not match requested ID')
    if report['gamma_requests'] + report['order_book_requests'] > 5:
        raise ValueError('scanner exceeded request cap')
    report['process_exit_code'], report['process_stderr'] = run.returncode, run.stderr[:2000]
    return report


def identity(row):
    values = tuple(row.get(key) for key in ['condition_id', 'protocol_version']) + tuple(
        (row.get(side) or {}).get('AssetID', (row.get(side) or {}).get('asset_id'))
        for side in ['yes_book', 'no_book'])
    return values if all(values) else None


def fee_signature(row):
    return hashlib.sha256(json.dumps({key: row.get(key) for key in
        ['fees_enabled', 'fee_rate', 'fee_exponent', 'fee_taker_only']}, sort_keys=True).encode()).hexdigest()


def positive(row):
    try:
        value = Decimal(row.get('documented_fee_benchmark_minus_cost', ''))
        return value.is_finite() and value > 0 and row.get('status') == 'positive_candidate_needs_review'
    except (InvalidOperation, TypeError):
        return False


def observation_row(record):
    report = record.get('report', {})
    if report.get('process_exit_code') != 0 or report.get('incomplete'):
        return None
    rows = report.get('results', [])
    return rows[0] if len(rows) == 1 else None


def admission_decision(record):
    """Only fully priced scanner results establish usable *snapshot* liquidity.

    The scanner enforces both book identities, age/skew, minimums, fees and
    bounded-depth sizing. Both negative and positive estimates may be admitted;
    this gate never selects by the sign of the estimated margin.
    """
    row = observation_row(record)
    if row is None:
        return False, 'check_failed', record.get('error', 'Scanner failed or returned an incomplete report')
    status = row.get('status', 'unknown_status')
    if status not in ['non_positive_estimate', 'positive_candidate_needs_review']:
        return False, status, row.get('reason', 'No complete fee-adjusted depth estimate')
    try:
        difference = Decimal(row.get('documented_fee_benchmark_minus_cost', ''))
        total = Decimal(row.get('cash_fee_cost_estimate_collateral', ''))
        quantity = row['gross_shares_per_side']
        sizing = row.get('automatic_sizing') or {}
        valid = (difference.is_finite() and total.is_finite() and total >= 0 and
                 isinstance(quantity, int) and not isinstance(quantity, bool) and 1 <= quantity <= 10000 and
                 identity(row) is not None and sizing.get('status') == 'selected' and
                 sizing.get('selected_gross_shares_per_side') == quantity and
                 all((row.get(leg) or {}).get('hypothetical_fills') for leg in ['yes_depth_cost', 'no_depth_cost']))
    except (InvalidOperation, KeyError, TypeError):
        valid = False
    if not valid:
        return False, 'invalid_admission_evidence', 'Complete sizing, identity, cost and both depth-fill records required'
    return True, 'admitted_at_snapshot', 'Fresh, fully sized YES/NO depth estimate passed the unchanged scanner gates; future liquidity is not guaranteed'


def screen_candidates(binary, entry, target, state, save):
    admitted = entry['selected']
    entry['not_screened'] = []
    for market in entry['candidates']:
        if len(admitted) >= target:
            entry['not_screened'].append(dict(market, reason='family_admission_target_reached'))
            continue
        record = dict(market_id=market['id'], family=market['family'], started_at=stamp())
        try:
            record['report'] = check_market(binary, market['id'])
        except Exception as error:
            record['error'] = str(error)
        accepted, status, reason = admission_decision(record)
        record.update(admitted=accepted, status=status, reason=reason, completed_at=stamp())
        if status in ['check_failed', 'invalid_admission_evidence']:
            state['incomplete'] = True
        state['admission_checks'].append(record)
        if accepted:
            admitted.append(market)
        save()
        print('admission', market['family'], market['id'], status, flush=True)


def summarize(observations, selected, rounds):
    observations_by_market = {m['id']: [] for m in selected}
    totals = Counter({key: 0 for key in ['priced_observations', 'unpriced_observations', 'positive_observations', 'best_ask_priced_observations', 'additional_depth_priced_observations', 'failed_observations']})
    statuses = Counter()
    for record in observations:
        observations_by_market[record['market_id']].append(record)
        row = observation_row(record)
        if row is None:
            totals['failed_observations'] += 1
            continue
        statuses[row['status']] += 1
        priced = bool(row.get('documented_fee_benchmark_minus_cost'))
        totals['priced_observations'] += priced
        totals['unpriced_observations'] += not priced
        totals['positive_observations'] += positive(row)
        totals['best_ask_priced_observations'] += record['report']['same_snapshot_best_ask_priced']
        totals['additional_depth_priced_observations'] += record['report']['additional_markets_priced_with_depth']
    stability = []
    for market in selected:
        records = observations_by_market[market['id']]
        rows = [observation_row(record) for record in records]
        good = [row for row in rows if row is not None]
        npositive = sum(positive(row) for row in good)
        identities = {identity(row) for row in good if identity(row) is not None}
        if len(identities) > 1:
            state = 'identity_changed_needs_review'
        elif (npositive == rounds and len(good) == rounds and len(identities)==1 and
              {record['round'] for record in records}==set(range(1, rounds+1)) and
              len({fee_signature(row) for row in good}) == 1):
            state = 'positive_at_all_observations_needs_review'
        elif npositive:
            state = 'intermittent_or_changed_positive_needs_review'
        elif any(row.get('documented_fee_benchmark_minus_cost') for row in good):
            state = 'no_positive_estimate_observed'
        else:
            state = 'never_priced'
        stability.append(dict(market_id=market['id'], family=market['family'], category=market['category'],
                              state=state, observations=len(records), positive_observations=npositive,
                              statuses=[row['status'] if row else 'failed_observation' for row in rows]))
    return dict(totals=dict(totals), status_counts=dict(statuses), markets=stability,
                verified_arbitrage=False)


def options(args=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--rounds', type=int, default=3)
    p.add_argument('--interval-seconds', type=int, default=60, help='minimum gap after each completed round')
    p.add_argument('--per-family', type=int, default=2, help='maximum admitted markets per family')
    p.add_argument('--candidates-per-family', type=int, default=6, help='bounded metadata candidate pool, 1..10 and at least per-family')
    p.add_argument('--output', type=Path, help='new directory; existing paths are refused')
    o = p.parse_args(args)
    if not (2 <= o.rounds <= 5 and 30 <= o.interval_seconds <= 300 and 1 <= o.per_family <= 3 and o.per_family <= o.candidates_per_family <= 10):
        p.error('rounds must be 2..5; interval 30..300 seconds; per-family 1..3; candidates-per-family must be per-family..10')
    return o


def source_fingerprint(repo):
    sources = list(repo.rglob('*.go')) + [repo/'go.mod']
    if (repo/'go.sum').exists():
        sources.append(repo/'go.sum')
    digest = hashlib.sha256()
    for source in sorted(sources):
        digest.update(str(source.relative_to(repo)).encode()+b'\0'+source.read_bytes())
    return digest.hexdigest()


def main(args=None):
    o = options(args)
    repo = Path(__file__).resolve().parents[1]
    output = o.output or repo/'reports'/('complete-set-observations-'+datetime.now(UTC).strftime('%Y%m%dT%H%M%SZ'))
    output.mkdir(parents=False, exist_ok=False)
    state = dict(mode='read_only_bounded_complete_set_observations', started_at=stamp(),
                 scanner_source_sha256=source_fingerprint(repo),
                 observer_source_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
                 sampling_method='Round-robin across up to five events per query, descending reported Gamma liquidity within each event; ties preserve API order. No indicative prices used. Liquidity is metadata, not a verified executable quote.',
                 selection=[], admission_checks=[], observations=[], positive_reviews=[], limitations=LIMITATIONS,
                 admission_policy='Require a complete automatically sized estimate from both fresh books, including fees and unchanged minimum/depth gates. Margin sign is not an admission criterion. No replacement within observation rounds.',
                 planned_rounds=o.rounds, interval_seconds=o.interval_seconds, per_family=o.per_family,
                 candidates_per_family=o.candidates_per_family,
                 search_requests=0, incomplete=False, completed_rounds=0,
                 bounds=dict(search_attempts=7, maximum_markets=7*o.per_family,
                             admission_checks=7*o.candidates_per_family,
                             observation_checks=7*o.per_family*o.rounds, requests_per_check=5,
                             positive_rechecks=5,
                             total_public_request_attempts=7+7*o.candidates_per_family*5+7*o.per_family*o.rounds*5+25))
    path = output/'report.json'
    selected, seen = [], set()
    try:
        with tempfile.TemporaryDirectory(prefix='complete-set-observer-') as temp:
            binary = Path(temp)/'complete-set'
            subprocess.run(['go', 'build', '-o', str(binary), './cmd/complete-set'], cwd=repo, check=True)
            for spec in specifications(datetime.now(UTC)):
                state['search_requests'] += 1
                try:
                    data, params = search(spec)
                    entry = select_markets(data, spec, datetime.now(UTC), o.candidates_per_family, seen)
                    entry['endpoint'], entry['parameters'] = ENDPOINT, params
                    entry['candidates'], entry['selected'] = entry.pop('selected'), []
                except Exception as error:
                    entry = dict(specification=spec, candidates=[], selected=[], error=str(error))
                    state['incomplete'] = True
                state['selection'].append(entry)
                for market in entry['candidates']:
                    market.update(family=spec['family'], category=spec['category'])
                screen_candidates(binary, entry, o.per_family, state, lambda: atomic_json(path, state))
                selected.extend(entry['selected'])
                atomic_json(path, state)
                print(spec['family'], len(entry['selected']), 'admitted of', len(entry['candidates']), 'candidates', flush=True)
            if not selected:
                state['stop_reason'] = 'no_candidates_passed_admission'
            for round_number in (range(1, o.rounds+1) if selected else []):
                for market in selected:
                    record = dict(market_id=market['id'], family=market['family'], round=round_number, started_at=stamp())
                    try:
                        record['report'] = check_market(binary, market['id'])
                        row = observation_row(record)
                        if row is None:
                            state['incomplete'] = True
                        print('round', round_number, market['family'], market['id'], row['status'] if row else 'failed', flush=True)
                    except Exception as error:
                        record['error'], state['incomplete'] = str(error), True
                    record['completed_at'] = stamp()
                    state['observations'].append(record)
                    state['summary'] = summarize(state['observations'], selected, o.rounds)
                    atomic_json(path, state)
                state['completed_rounds'] = round_number
                atomic_json(path, state)
                if round_number < o.rounds:
                    print('Waiting', o.interval_seconds, 'seconds before next round', flush=True)
                    time.sleep(o.interval_seconds)
            # Recheck up to five positive markets, preserving the latest positive
            # quantity. Read-only rechecks cannot establish balances/merge eligibility.
            positive_rows = {}
            for record in state['observations']:
                row = observation_row(record)
                if row and positive(row):
                    positive_rows[row['market_id']] = row
            state['positive_markets_not_rechecked_due_to_cap'] = max(0, len(positive_rows)-5)
            for market_id, prior in list(positive_rows.items())[:5]:
                review = dict(market_id=market_id, observed_quantity=prior['gross_shares_per_side'],
                              merge_eligibility='unverified: wallet, approvals and merge route not checked',
                              verified_arbitrage=False)
                try:
                    review['report'] = check_market(binary, market_id, prior['gross_shares_per_side'])
                    fresh = observation_row(dict(report=review['report']))
                    if fresh is None:
                        state['incomplete'] = True
                    review['still_positive'] = bool(fresh and positive(fresh))
                    review['same_identity'] = bool(fresh and identity(fresh) == identity(prior))
                    review['same_fee_parameters'] = bool(fresh and fee_signature(fresh) == fee_signature(prior))
                    review['status'] = 'manual_merge_and_fee_review_required' if review['still_positive'] else 'positive_not_reproduced'
                except Exception as error:
                    review['error'], state['incomplete'] = str(error), True
                state['positive_reviews'].append(review)
                atomic_json(path, state)
    except (Exception, KeyboardInterrupt) as error:
        state['error'], state['incomplete'] = str(error) or 'Interrupted', True
    state['completed_at'] = stamp()
    state['summary'] = summarize(state['observations'], selected, o.rounds)
    state['scanner_requests'] = sum(r.get('report', {}).get('gamma_requests', 0)+r.get('report', {}).get('order_book_requests', 0)
                                    for r in state['admission_checks']+state['observations']+state['positive_reviews'])
    state['admission_summary'] = dict(checked=len(state['admission_checks']),
                                      admitted=sum(r['admitted'] for r in state['admission_checks']),
                                      rejected=sum(not r['admitted'] for r in state['admission_checks']),
                                      status_counts=dict(Counter(r['status'] for r in state['admission_checks'])))
    state['total_accounted_public_requests'] = state['search_requests']+state['scanner_requests']
    state['request_accounting_note'] = 'If a scanner fails before valid JSON, its exact request count is unavailable; per-invocation five-request cap still applies.'
    atomic_json(path, state)
    print(json.dumps(dict(report=str(path), totals=state['summary']['totals'], incomplete=state['incomplete']), indent=2))
    return 1 if state['incomplete'] else 0


if __name__ == '__main__':
    raise SystemExit(main())
