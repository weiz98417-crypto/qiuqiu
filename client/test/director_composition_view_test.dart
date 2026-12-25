import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/match_view_data.dart';

Map<String, dynamic> goal(String id, String ruling, {String? coveredBy}) => {
      'id': 'outcome-$id',
      'factId': id,
      'kind': 'goal',
      'ruling': ruling,
      'goal': {
        'scorer': {'name': '奥尔莫', 'state': 'known'},
        'assist': {'state': 'unknown'},
        if (coveredBy != null) 'calibrationFactId': coveredBy,
      },
    };

Map<String, dynamic> composition(
        {List<Map<String, dynamic>> outcomes = const [],
        String description = '亚马尔传中，诺伊尔挡出',
        int revision = 1}) =>
    {
      'id': 'attack',
      'status': 'published',
      'revision': revision,
      'period': 'second_half',
      'clock': '62:00',
      'title': '德西连续攻防',
      'description': description,
      'outcomes': outcomes,
      'actions': [
        {
          'id': 'pass',
          'kind': 'pass',
          'actors': [
            {'state': 'known', 'name': '亚马尔'}
          ],
          'result': {'main': 'completed'}
        },
        {
          'id': 'save',
          'kind': 'save',
          'actors': [
            {'state': 'known', 'name': '诺伊尔'}
          ],
          'result': {'main': 'saved'}
        },
      ],
    };

Map<String, dynamic> publication(Map<String, dynamic> draft,
        {String kind = 'initial', int home = 1}) =>
    {
      'id': 'publication-${draft['revision']}',
      'eventType': 'goal',
      'clock': '62:00',
      'description': draft['description'],
      'publication': {
        'id': 'p-${draft['revision']}',
        'kind': kind,
        'composition': draft,
        'snapshot': {
          'score': {'home': home, 'away': 0},
          'shootoutScore': {'home': 2, 'away': 1}
        }
      },
    };

void main() {
  test('an unverified event minute is never presented as just now', () {
    final draft = composition(outcomes: [goal('unknown-time', 'valid')])
      ..['clockUnknown'] = true
      ..['clock'] = '';
    final view = const MatchViewData().withSnapshot({
      'compositions': [draft],
      'recentEvents': []
    });
    expect(view.eventLabel, startsWith('时间待核实'));
    expect(view.eventLabel, isNot(contains('刚刚')));
  });
  test('snapshot shows published process once and groups its child facts', () {
    final draft = composition(outcomes: [goal('g1', 'valid')]);
    final view = const MatchViewData().withSnapshot({
      'homeTeam': '西班牙',
      'awayTeam': '德国',
      'score': {'home': 1, 'away': 0},
      'period': 'second_half',
      'clock': '63:00',
      'compositions': [draft],
      'recentEvents': [
        {
          'id': 'goal-r1',
          'factId': 'g1',
          'eventType': 'goal',
          'clock': '62:00',
          'description': '子进球结果'
        }
      ],
    });
    expect(view.recentEventLabels, hasLength(1));
    expect(view.eventLabel, contains('亚马尔'));
    expect(view.eventLabel, contains('诺伊尔'));
    expect(view.eventLabel, isNot(contains('子进球结果')));
    expect(view.latestGoalEventId, 'g1');
    final processOnly = const MatchViewData().withSnapshot({
      'compositions': [composition()],
      'recentEvents': []
    });
    expect(processOnly.eventLabel, contains('亚马尔'));
    expect(processOnly.latestGoalEventId, isEmpty);
  });

  test(
      'supplements and cancellations keep goal edges stable without hiding new results',
      () {
    final first = const MatchViewData()
        .withEvent(publication(composition(outcomes: [goal('g1', 'valid')])));
    expect(first.latestGoalEventId, 'g1');
    final supplement = first.withEvent(publication(
        composition(
            outcomes: [goal('g1', 'valid')],
            description: '补充确认亚马尔助攻',
            revision: 2),
        kind: 'supplement'));
    expect(supplement.latestGoalEventId, 'g1');
    expect(supplement.recentEventLabels, hasLength(1));
    expect(supplement.eventLabel, contains('补充确认'));
    final cancelled = supplement.withEvent(publication(
        composition(
            outcomes: [goal('g1', 'invalid')],
            description: 'VAR取消进球',
            revision: 3),
        kind: 'correction',
        home: 0));
    expect(cancelled.latestGoalEventId, 'g1');
    expect(cancelled.homeScore, 0);
    final reconfirmed = cancelled.withEvent(publication(
        composition(outcomes: [goal('g1', 'valid')], revision: 4),
        kind: 'correction'));
    expect(reconfirmed.latestGoalEventId, 'g1');
    final second = reconfirmed.withEvent(publication(
        composition(
            outcomes: [goal('g1', 'valid'), goal('g2', 'valid')], revision: 5),
        kind: 'correction',
        home: 2));
    expect(second.latestGoalEventId, 'g2');
  });

  test(
      'pending goals and covered backfills do not celebrate or mix shootout scores',
      () {
    final pending = const MatchViewData().withEvent(
        publication(composition(outcomes: [goal('g1', 'pending')]), home: 0));
    expect(pending.latestGoalEventId, isEmpty);
    final valid = pending.withEvent(
        publication(composition(outcomes: [goal('g1', 'valid')], revision: 2)));
    expect(valid.latestGoalEventId, 'g1');
    expect(valid.homeScore, 1);
    expect(valid.homeShootoutScore, 2);
    expect(valid.awayShootoutScore, 1);
    final covered = valid.withEvent(publication(
        composition(
            outcomes: [goal('g2', 'valid', coveredBy: 'calibration')],
            revision: 3),
        kind: 'supplement'));
    expect(covered.latestGoalEventId, 'g1');
    expect(covered.homeScore, 1);
    final replay = covered.withSnapshot({
      'score': {'home': 1, 'away': 0},
      'shootoutScore': {'home': 2, 'away': 1},
      'period': 'shootout',
      'compositions': [
        composition(outcomes: [goal('g2', 'valid', coveredBy: 'calibration')])
      ],
      'recentEvents': []
    });
    expect(replay.latestGoalEventId, 'g1');
    expect(replay.statusCarouselItems.join(), contains('点球 2—1'));
  });

  test('cancellation snapshots do not move the goal edge back to an older goal',
      () {
    const current = MatchViewData(latestGoalEventId: 'new-goal');
    final corrected = current.withSnapshot({
      'recentEvents': [
        {
          'id': 'cancelled',
          'factId': 'new-goal',
          'eventType': 'goal_cancelled',
          'formalOutcome': {'kind': 'goal', 'ruling': 'invalid'}
        },
        {'id': 'old', 'factId': 'old-goal', 'eventType': 'goal'},
      ]
    });
    expect(corrected.latestGoalEventId, 'new-goal');
  });

  test('a corrected event can cancel one goal and add another stable fact', () {
    final first = const MatchViewData().withSnapshot({
      'compositions': [
        composition(outcomes: [goal('g1', 'valid')])
      ]
    });
    final changed = composition(
        outcomes: [goal('g1', 'invalid'), goal('g2', 'valid')], revision: 2);
    final corrected = first.withSnapshot({
      'compositions': [changed],
      'recentEvents': [
        {'factId': 'old-goal', 'eventType': 'goal'}
      ]
    });
    expect(corrected.latestGoalEventId, 'g2');
    final dispatched =
        corrected.withEvent(publication(changed, kind: 'correction'));
    expect(dispatched.latestGoalEventId, 'g2');
    expect(dispatched.recentEventLabels, hasLength(2));
  });

  test('unconfirmed complete events never replace the current visible state',
      () {
    final first = const MatchViewData()
        .withEvent(publication(composition(outcomes: [goal('g1', 'valid')])));
    final candidate = composition(outcomes: [goal('g2', 'valid')], revision: 2)
      ..['status'] = 'candidate';
    final ignored = first.withEvent(publication(candidate, home: 2));
    expect(identical(ignored, first), isTrue);
    expect(ignored.homeScore, 1);
    expect(ignored.latestGoalEventId, 'g1');
  });

  test('publication keeps main clock separate from historical occurrence time',
      () {
    final event = publication(composition(outcomes: []));
    (event['publication'] as Map<String, dynamic>)['snapshot'] = {
      'score': {'home': 0, 'away': 0},
      'matchClock': {
        'period': 'first_half',
        'elapsedSeconds': 48 * 60 + 10,
        'running': true,
        'anchorAt': '2026-10-16T12:00:00Z',
        'version': 5
      },
    };
    final view = const MatchViewData()
        .withEvent(event, now: DateTime.parse('2026-10-16T12:00:00Z'));
    expect(view.clock, '45+03:10');
    expect(view.period, 'first_half');
    expect(view.eventLabel, startsWith('62:00'));
    final stale = publication(composition(revision: 2));
    (stale['publication'] as Map<String, dynamic>)['snapshot'] = {
      'matchClock': {
        'period': 'pre_match',
        'elapsedSeconds': 0,
        'running': false,
        'version': 4
      }
    };
    final latePublication = view.withEvent(stale);
    expect(latePublication.period, 'first_half');
    expect(latePublication.clock, '45+03:10');
    final lateSnapshot = latePublication.withSnapshot({
      'matchClock': {
        'period': 'pre_match',
        'elapsedSeconds': 0,
        'running': false,
        'version': 4
      }
    });
    expect(lateSnapshot.period, 'first_half');
    expect(lateSnapshot.clock, '45+03:10');
    for (final entry in {
      'pre_extra_time': '加时前休息',
      'extra_time_halftime': '加时中场',
      'pre_shootout': '点球准备',
      'shootout': '点球大战',
      'fulltime': '全场结束'
    }.entries) {
      final phase = view.withSnapshot({
        'matchClock': {
          'period': entry.key,
          'elapsedSeconds': 7260,
          'running': false,
          'version': 6
        },
        'recentEvents': []
      });
      expect(phase.eventLabel, startsWith(entry.value));
      expect(phase.clock, '121:00');
    }
  });
}
