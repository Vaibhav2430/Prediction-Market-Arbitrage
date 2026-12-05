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
                    fees_enabled=True,fee_rate='0.01',fee_exponent=1,fee_taker_only=True,gross_shares_per_side=5,
                    cash_fee_cost_estimate_collateral='4.99' if positive else '5.01',
                    automatic_sizing=dict(status='selected',selected_gross_shares_per_side=5),
                    yes_depth_cost=dict(hypothetical_fills=[dict(price=4000,shares=5000000)]),
                    no_depth_cost=dict(hypothetical_fills=[dict(price=5000,shares=5000000)]))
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
                     patch.object(app,'check_market',side_effect=[report(False),report(True),report(False),report(False),dict(report(False),incomplete=failed_review)]) as check, \
                     patch('builtins.print'):
                    result=app.main(['--rounds','3','--interval-seconds','30','--per-family','1','--output',str(out)])
                self.assertEqual(result,1 if failed_review else 0)
                saved=json.loads((out/'report.json').read_text())
                self.assertEqual(saved['completed_rounds'],3)
                self.assertEqual(saved['incomplete'],failed_review)
                self.assertEqual(len(saved['observations']),3)
                self.assertEqual(saved['admission_summary']['admitted'],1)
                self.assertEqual(saved['scanner_requests'],15)
                self.assertEqual(sleep.call_count,2)
                self.assertEqual(check.call_count,5)
                self.assertEqual(check.call_args.args[-1],5)
                self.assertFalse(saved['positive_reviews'][0]['still_positive'])
                self.assertFalse(saved['positive_reviews'][0]['verified_arbitrage'])
                self.assertEqual(saved['summary']['markets'][0]['state'],'intermittent_or_changed_positive_needs_review')
    def test_books_disappearing_after_admission_remain_in_fixed_cohort(self):
        now=app.datetime.now(app.UTC)
        market=dict(id='1',outcomes='["Yes","No"]',active=True,closed=False,
                    acceptingOrders=True,enableOrderBook=True,
                    endDate=(now+timedelta(days=3)).isoformat(),question='Example')
        spec=dict(family='crypto',category='crypto',query='Example')
        good=self.records()[0]['report']
        good['results'][0]=self.row(False)
        good.update(gamma_requests=1,order_book_requests=2)
        stale=copy.deepcopy(good)
        stale['results'][0].update(status='stale_or_invalid_snapshot',documented_fee_benchmark_minus_cost='')
        missing=copy.deepcopy(stale)
        missing['results'][0]['status']='missing_ask'
        with tempfile.TemporaryDirectory() as folder:
            out=Path(folder)/'observations'
            with patch.object(app,'specifications',return_value=[spec]), \
                 patch.object(app,'search',return_value=(dict(events=[dict(id='e',markets=[market])]),{})), \
                 patch.object(app.subprocess,'run'),patch.object(app.time,'sleep'), \
                 patch.object(app,'check_market',side_effect=[good,good,stale,missing]) as check,patch('builtins.print'):
                code=app.main(['--output',str(out)])
            saved=json.loads((out/'report.json').read_text())
            self.assertEqual(code,0)
            self.assertEqual(check.call_count,4)
            self.assertEqual(saved['admission_summary']['admitted'],1)
            self.assertEqual(saved['summary']['totals']['priced_observations'],1)
            self.assertEqual(saved['summary']['totals']['unpriced_observations'],2)
            self.assertEqual(saved['summary']['markets'][0]['statuses'],['non_positive_estimate','stale_or_invalid_snapshot','missing_ask'])
            self.assertEqual(saved['completed_rounds'],3)

    def test_empty_qualified_sample_is_reported_without_observations(self):
        now=app.datetime.now(app.UTC)
        market=dict(id='1',outcomes='["Yes","No"]',active=True,closed=False,
                    acceptingOrders=True,enableOrderBook=True,
                    endDate=(now+timedelta(days=3)).isoformat(),question='Example')
        spec=dict(family='crypto',category='crypto',query='Example')
        bad=self.records()[0]['report']
        bad['results'][0].update(status='missing_ask',reason='NO asks unavailable')
        bad.update(gamma_requests=1,order_book_requests=2)
        with tempfile.TemporaryDirectory() as folder:
            out=Path(folder)/'observations'
            with patch.object(app,'specifications',return_value=[spec]), \
                 patch.object(app,'search',return_value=(dict(events=[dict(id='e',markets=[market])]),{})), \
                 patch.object(app.subprocess,'run'),patch.object(app.time,'sleep') as sleep, \
                 patch.object(app,'check_market',return_value=bad) as check,patch('builtins.print'):
                code=app.main(['--output',str(out)])
            saved=json.loads((out/'report.json').read_text())
            self.assertEqual(code,0)
            self.assertFalse(saved['incomplete'])
            self.assertEqual(saved['stop_reason'],'no_candidates_passed_admission')
            self.assertEqual(saved['completed_rounds'],0)
            self.assertEqual(saved['summary']['totals']['priced_observations'],0)
            self.assertEqual(saved['admission_summary']['rejected'],1)
            self.assertEqual(check.call_count,1)
            sleep.assert_not_called()

    def test_check_rejects_a_different_market_id(self):
        report=dict(mode='read_only_same_condition_complete_set_cost_scan',results=[dict(market_id='wrong')],gamma_requests=1,order_book_requests=2)
        process=subprocess.CompletedProcess([],0,json.dumps(report),'')
        with patch.object(app.subprocess,'run',return_value=process):
            with self.assertRaisesRegex(ValueError,'market identity'):
                app.check_market(Path('/tmp/scanner'),'1')

    def test_admission_rejects_unusable_and_failed_snapshots(self):
        valid=self.records()[0]
        for sign in [False,True]:
            record=copy.deepcopy(valid)
            record['report']['results']=[self.row(sign)]
            self.assertTrue(app.admission_decision(record)[0])
        for status in ['missing_ask','stale_or_invalid_snapshot','snapshot_skew',
                       'insufficient_depth_liquidity','below_minimum','fees_unknown','identity_mismatch']:
            record=copy.deepcopy(valid)
            record['report']['results'][0].update(status=status,reason='Exact rejection detail')
            accepted,reason,detail=app.admission_decision(record)
            self.assertFalse(accepted)
            self.assertEqual(reason,status)
            self.assertEqual(detail,'Exact rejection detail')
        for field,value in [('yes_depth_cost',None),('no_depth_cost',None),
                            ('automatic_sizing',None),('gross_shares_per_side',10001),
                            ('documented_fee_benchmark_minus_cost','NaN')]:
            record=copy.deepcopy(valid);record['report']['results'][0][field]=value
            self.assertEqual(app.admission_decision(record)[1],'invalid_admission_evidence')
        record=copy.deepcopy(valid);record['report']['incomplete']=True
        self.assertEqual(app.admission_decision(record)[1],'check_failed')
        record=copy.deepcopy(valid);record['report']['process_exit_code']=1
        self.assertEqual(app.admission_decision(record)[1],'check_failed')

    def test_candidate_pool_is_bounded_and_every_decision_retained(self):
        markets=[dict(id=str(i),family='test') for i in range(1,5)]
        entry=dict(candidates=markets,selected=[])
        state=dict(admission_checks=[],incomplete=False)
        good=self.records()[0]['report']
        bad=copy.deepcopy(good)
        bad['results'][0].update(status='missing_ask',reason='NO book has no asks')
        with patch.object(app,'check_market',side_effect=[bad,good]) as check,patch('builtins.print'):
            app.screen_candidates(Path('/tmp/scanner'),entry,1,state,lambda:None)
        self.assertEqual(check.call_count,2)
        self.assertEqual([m['id'] for m in entry['selected']],['2'])
        self.assertEqual(state['admission_checks'][0]['status'],'missing_ask')
        self.assertEqual(len(entry['not_screened']),2)
        self.assertFalse(state['incomplete'])
        self.assertEqual([r['admitted'] for r in state['admission_checks']],[False,True])

    def test_failed_admission_preserves_error_and_does_not_admit(self):
        entry=dict(candidates=[dict(id='1',family='test')],selected=[])
        state=dict(admission_checks=[],incomplete=False)
        with patch.object(app,'check_market',side_effect=RuntimeError('timeout')),patch('builtins.print'):
            app.screen_candidates(Path('/tmp/scanner'),entry,1,state,lambda:None)
        self.assertTrue(state['incomplete'])
        self.assertEqual(entry['selected'],[])
        self.assertEqual(state['admission_checks'][0]['error'],'timeout')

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
        for args in [['--rounds','1'],['--rounds','6'],['--interval-seconds','0'],['--per-family','4'],['--candidates-per-family','0'],['--candidates-per-family','11'],['--per-family','3','--candidates-per-family','2']]:
            with self.assertRaises(SystemExit):app.options(args)

if __name__=='__main__':unittest.main()
