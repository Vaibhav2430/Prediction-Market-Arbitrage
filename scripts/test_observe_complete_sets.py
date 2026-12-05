import copy
import json
import subprocess
from datetime import timedelta
from datetime import datetime, timezone
import unittest
import tempfile
from pathlib import Path
from unittest.mock import patch
import observe_complete_sets as app

NOW=datetime(2026,12,5,2,0,tzinfo=timezone.utc)

class SelectionTests(unittest.TestCase):
    def fixture(self):
        spec=next(s for s in app.specifications(NOW) if s['family']=='weather-nyc')
        market=dict(id='1', outcomes='["Yes","No"]', active=True,closed=False,
                    acceptingOrders=True,enableOrderBook=True,endDate='2026-12-06T00:00:00Z',
                    question='Will the highest temperature in New York City be 50°F on December 5?')
        event=dict(id='10',title='Highest temperature in NYC on December 5?',
                   slug='highest-temperature-in-nyc-on-december-5-2026',markets=[market])
        return spec,market,event

    def test_upcoming_city_date_and_precise_deadline(self):
        spec,m,e=self.fixture()
        self.assertIsNone(app.reject_reason(m,e,spec,NOW))
        for where,key,value,reason in [
            ('event','slug','highest-temperature-in-nyc-on-december-4-2026','different_weather_observation_date'),
            ('event','slug','missing','unknown_weather_observation_date'),
            ('event','title','Highest temperature in Chicago','different_weather_city'),
            ('market','question','Temperature on December 6?','question_event_date_disagreement'),
            ('market','endDate','2026-12-06','missing_or_imprecise_reported_deadline'),
            ('market','endDate','2026-12-05T03:00:00','missing_or_imprecise_reported_deadline'),
            ('market','endDate','2026-12-05T01:00:00Z','reported_deadline_passed'),
            ('market','closed',True,'inactive_or_closed'),
            ('market','enableOrderBook',False,'orders_or_book_not_enabled'),
            ('market','outcomes','["Knicks","Bulls"]','non_literal_yes_no')]:
            with self.subTest(reason=reason):
                a,b=copy.deepcopy(m),copy.deepcopy(e)
                (a if where=='market' else b)[key]=value
                self.assertEqual(app.reject_reason(a,b,spec,NOW),reason)
        self.assertEqual(app.reject_reason(m,e,spec,NOW.replace(day=6)),'reported_deadline_passed')

    def test_local_day_and_year_are_explicit(self):
        spec,m,e=self.fixture()
        self.assertEqual(spec['target_date'],'2026-12-05') # UTC Dec5 is still local Dec4.
        e['slug']='highest-temperature-in-nyc-on-december-5-2025'
        self.assertEqual(app.reject_reason(m,e,spec,NOW),'different_weather_observation_date')
        self.assertIsNone(app.weather_date('highest-temperature-in-nyc-on-february-30-2026'))
        upcoming=next(s for s in app.specifications(datetime(2026,12,31,23,0,tzinfo=timezone.utc)) if s['family']=='weather-nyc')
        self.assertEqual(upcoming['target_date'],'2027-01-01')

    def test_reported_liquidity_ranking_is_sampling_only(self):
        spec,m,e=self.fixture()
        e['markets']=[dict(m,id='low',liquidityNum='1'),dict(m,id='2',liquidityNum='100'),dict(m,id='3',liquidityNum='2')]
        result=app.select_markets(dict(events=[e]),spec,NOW,1,set())
        self.assertEqual(result['selected'][0]['id'],'2')
        self.assertEqual(result['selected'][0]['sampling_reported_liquidity'],'100')
        self.assertEqual(app.reported_liquidity(dict(liquidityNum='NaN')),0)
        self.assertEqual(app.reported_liquidity(dict(liquidityNum='-1')),0)
        nhl=next(s for s in app.specifications(NOW) if s['family']=='sports-nhl')
        m['question']='Will the Boston Bruins be named the 2026-27 NHL Stanley Cup Champion?'
        self.assertIsNone(app.reject_reason(m,e,nhl,NOW))
        m['question']='Will Boston Bruins be the 2027 NHL Eastern Conference Champion?'
        self.assertEqual(app.reject_reason(m,e,nhl,NOW),'unrelated_sports_contract')

    def test_sports_filters_culture_and_preserves_round_robin_cap(self):
        spec,m,e=self.fixture()
        spec=next(s for s in app.specifications(NOW) if s['family']=='sports-nba')
        m['question']='Will the Boston Celtics win the 2027 NBA Finals?'
        self.assertIsNone(app.reject_reason(m,e,spec,NOW))
        m['question']='Will a company run an NBA Finals ad?'
        self.assertEqual(app.reject_reason(m,e,spec,NOW),'unrelated_sports_contract')
        m['question']='Will the Celtics win the 2027 NBA Finals?'
        events=[]
        for event_id,ids in [('1',['1','2']),('2',['3','4'])]:
            markets=[dict(m,id=i) for i in ids]
            events.append(dict(e,id=event_id,markets=markets))
        result=app.select_markets(dict(events=events),spec,NOW,2,set())
        self.assertEqual([m['id'] for m in result['selected']],['1','3'])
        self.assertEqual(result['eligible_not_selected'],2)

class PersistenceTests(unittest.TestCase):
    def row(self, positive=True):
        return dict(market_id='1',condition_id='condition',protocol_version='v1',
                    yes_book=dict(AssetID='y'),no_book=dict(AssetID='n'),
                    status='positive_candidate_needs_review' if positive else 'non_positive_estimate',
                    documented_fee_benchmark_minus_cost='0.01' if positive else '-0.01',
                    fees_enabled=True,fee_rate='0.01',fee_exponent=1,fee_taker_only=True)
    def records(self):
        return [dict(market_id='1',round=i,report=dict(results=[self.row()],
                    process_exit_code=0,incomplete=False,same_snapshot_best_ask_priced=1,
                    additional_markets_priced_with_depth=0)) for i in [1,2,3]]
    def state(self,records):
        result=app.summarize(records,[dict(id='1',family='crypto',category='crypto')],3)
        return result['markets'][0]['state']
    def test_repeated_positive_requires_complete_stable_observations(self):
        records=self.records()
        self.assertEqual(self.state(records),'positive_at_all_observations_needs_review')
        self.assertEqual(self.state(records[:2]),'intermittent_or_changed_positive_needs_review')
        records[2]['report']['results'][0]=self.row(False)
        self.assertEqual(self.state(records),'intermittent_or_changed_positive_needs_review')
        records=self.records();records[2]['report']['results'][0]['fee_rate']='0.02'
        self.assertEqual(self.state(records),'intermittent_or_changed_positive_needs_review')
        records=self.records();records[2]['report']['results'][0]['yes_book']['AssetID']='wrong'
        self.assertEqual(self.state(records),'identity_changed_needs_review')
        records=self.records();records[2]['report']['incomplete']=True
        self.assertEqual(self.state(records),'intermittent_or_changed_positive_needs_review')
    def test_failed_and_unpriced_checks_do_not_create_positive_signals(self):
        records=self.records()
        for r in records:
            r['report']['results'][0]['documented_fee_benchmark_minus_cost']=''
            r['report']['results'][0]['status']='stale_or_invalid_snapshot'
        self.assertEqual(self.state(records),'never_priced')
        self.assertFalse(app.positive(dict(status='positive_candidate_needs_review',documented_fee_benchmark_minus_cost='NaN')))
        self.assertFalse(app.positive(dict(status='positive_candidate_needs_review',documented_fee_benchmark_minus_cost='bad')))
    def test_failed_process_cannot_supply_a_positive_row(self):
        records=self.records()
        records[0]['report']['process_exit_code']=1
        self.assertIsNone(app.observation_row(records[0]))
        self.assertEqual(self.state(records),'intermittent_or_changed_positive_needs_review')

    def test_main_saves_rounds_and_rechecks_prior_positive_quantity(self):
        now=app.datetime.now(app.UTC)
        market=dict(id='1',outcomes='["Yes","No"]',active=True,closed=False,
                    acceptingOrders=True,enableOrderBook=True,
                    endDate=(now+timedelta(days=3)).isoformat(),question='Example')
        spec=dict(family='crypto',category='crypto',query='Example')
        def report(ispositive):
            row=self.row(ispositive)
            row['gross_shares_per_side']=5
            return dict(results=[row],process_exit_code=0,incomplete=False,
                        same_snapshot_best_ask_priced=1,additional_markets_priced_with_depth=0,
                        gamma_requests=1,order_book_requests=2)
        for failed_review in [False,True]:
            with tempfile.TemporaryDirectory() as folder:
                out=Path(folder)/'observations'
                with patch.object(app,'specifications',return_value=[spec]), \
                     patch.object(app,'search',return_value=(dict(events=[dict(id='e',markets=[market])]),{})), \
                     patch.object(app.subprocess,'run'),patch.object(app.time,'sleep') as sleep, \
                     patch.object(app,'check_market',side_effect=[report(True),report(False),report(False),dict(report(False),incomplete=failed_review)]) as check, \
                     patch('builtins.print'):
                    result=app.main(['--rounds','3','--interval-seconds','30','--per-family','1','--output',str(out)])
                self.assertEqual(result,1 if failed_review else 0)
                saved=json.loads((out/'report.json').read_text())
                self.assertEqual(saved['completed_rounds'],3)
                self.assertEqual(saved['incomplete'],failed_review)
                self.assertEqual(len(saved['observations']),3)
                self.assertEqual(sleep.call_count,2)
                self.assertEqual(check.call_count,4)
                self.assertEqual(check.call_args.args[-1],5)
                self.assertFalse(saved['positive_reviews'][0]['still_positive'])
                self.assertFalse(saved['positive_reviews'][0]['verified_arbitrage'])
                self.assertEqual(saved['summary']['markets'][0]['state'],'intermittent_or_changed_positive_needs_review')
    def test_check_rejects_a_different_market_id(self):
        report=dict(mode='read_only_same_condition_complete_set_cost_scan',results=[dict(market_id='wrong')],gamma_requests=1,order_book_requests=2)
        process=subprocess.CompletedProcess([],0,json.dumps(report),'')
        with patch.object(app.subprocess,'run',return_value=process):
            with self.assertRaisesRegex(ValueError,'market identity'):
                app.check_market(Path('/tmp/scanner'),'1')

    def test_source_fingerprint_does_not_require_go_sum(self):
        with tempfile.TemporaryDirectory() as folder:
            repo=Path(folder)
            (repo/'go.mod').write_text('module example')
            (repo/'main.go').write_text('package main')
            first=app.source_fingerprint(repo)
            self.assertEqual(len(first),64)
            (repo/'main.go').write_text('package other')
            self.assertNotEqual(first,app.source_fingerprint(repo))

    def test_cli_limits_before_network(self):
        for args in [['--rounds','1'],['--rounds','6'],['--interval-seconds','0'],['--per-family','4']]:
            with self.assertRaises(SystemExit):app.options(args)

if __name__=='__main__':unittest.main()
