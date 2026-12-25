"""Seed isolated, persistent local recovery drills without resetting match history.

Run with the same local.env used by the local server. Existing drills are left
in their current state, so rerunning this file never undoes a successful retry.
"""
import argparse
import json
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
from urllib.parse import urlparse
from urllib.request import Request, urlopen

import psycopg
from psycopg.types.json import Jsonb

ROOT = Path(__file__).resolve().parents[1]
USER = "demo-recovery-viewer"
MATCH = "demo-recovery"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--env-file', type=Path, default=ROOT / 'artifacts/local-ui/local.env')
    parser.add_argument('--base-url', default='http://127.0.0.1:18090')
    args = parser.parse_args()
    env = dict(os.environ)
    for line in args.env_file.read_text(encoding='utf-8-sig').splitlines():
        key, sep, value = line.partition('=')
        if sep and key.strip() and not key.startswith('#'):
            env[key.strip()] = value.strip()
    database = env['DATABASE_URL']
    if urlparse(args.base_url).hostname not in ('localhost', '127.0.0.1', '::1'):
        raise RuntimeError('Recovery drills require a local server')
    if urlparse(database).hostname not in ('localhost', '127.0.0.1', '::1'):
        raise RuntimeError('Recovery drills require a local database')

    token = None

    def request(path, body=None, key=None):
        headers = {'Content-Type': 'application/json'}
        if token:
            headers['Authorization'] = 'Bearer ' + token
        if key:
            headers['Idempotency-Key'] = key
        req = Request(args.base_url + path, headers=headers,
                      data=None if body is None else json.dumps(body, ensure_ascii=False).encode())
        with urlopen(req, timeout=40) as response:
            return json.load(response)

    # Credentials are kept in the process and never written to the report.
    if env.get('QIUQIU_OPERATOR_USERNAME') and env.get('QIUQIU_OPERATOR_PASSWORD'):
        token = request('/api/console/auth/login', {
            'username': env['QIUQIU_OPERATOR_USERNAME'],
            'password': env['QIUQIU_OPERATOR_PASSWORD'],
        })['accessToken']
    else:
        token = env['APP_TOKEN']
    now = datetime.now(timezone.utc)
    future = now + timedelta(days=7)
    timestamp = lambda value: value.isoformat().replace('+00:00', 'Z')

    with psycopg.connect(database) as db:
        with db.cursor() as cur:
            cur.execute('SELECT EXISTS(SELECT 1 FROM privacy_tombstones WHERE user_id=%s)', (USER,))
            if cur.fetchone()[0]:
                raise RuntimeError('Demo user has a deletion barrier; will not recreate it')
            cur.execute('SELECT home_team,away_team FROM matches WHERE id=%s', (MATCH,))
            existing = cur.fetchone()
            if existing and existing != ('西班牙', '德国'):
                raise RuntimeError('Demo match ID already belongs to different teams')

    request(f'/api/matches/{MATCH}/config', {
        'homeTeam': '西班牙', 'awayTeam': '德国', 'competition': '领域恢复演示（模拟任务）',
        'lifecycle': 'draft', 'kickoff': timestamp(now),
    }, 'recovery-demo-config-v1')
    events = request(f'/api/matches/{MATCH}/events')['events']
    for index, description in enumerate(['模拟：事实投递达到重试上限', '模拟：事实投递等待重试'], 1):
        if not any(event.get('providerEventId') == f'recovery-drill-{index}' for event in events):
            request(f'/api/matches/{MATCH}/events', {
                'source': 'operator', 'providerName': 'recovery-demo', 'providerEventId': f'recovery-drill-{index}',
                'period': 'first_half', 'clock': f'0{index}:00', 'eventType': 'shot', 'teamId': 'home',
                'teamName': '西班牙', 'playerName': '莫拉塔', 'description': description,
                'confirmed': True, 'visibility': 'internal', 'score': {'home': 0, 'away': 0},
            }, f'recovery-demo-event-{index}-v1')

    with psycopg.connect(database) as db:
        with db.cursor() as cur:
            for label, status, attempts in [('waiting', 'pending', 1), ('parked', 'failed', 10), ('retry-check', 'failed', 10)]:
                marker = f'recovery-demo:{label}'
                payload = {
                    'blob_type': 'chat', 'blob_data': {'messages': [{
                        'role': 'user', 'content': f'【恢复演示 {label}】我正在看西班牙和德国的模拟比赛。',
                        'alias': '演示球迷', 'created_at': timestamp(now),
                    }]}, 'fields': {'kind': 'emotional_exchange', 'importance': 0.6, 'ledger_sequence': 0,
                                    'demo_recovery': marker},
                }
                cur.execute("""INSERT INTO memory_backlog(user_id,payload,attempts,status,next_attempt_at,last_error)
                    SELECT %s,%s,%s,%s,%s,%s WHERE NOT EXISTS
                    (SELECT 1 FROM memory_backlog WHERE user_id=%s AND payload->'fields'->>'demo_recovery'=%s)""",
                    (USER, Jsonb(payload), attempts, status, future, '模拟：记忆服务暂时不可用', USER, marker))

            material_id = 'demo-recovery-material-v1'
            moment = {'ID': material_id, 'UserID': USER, 'Kind': 'emotional_exchange',
                      'Content': '【恢复演示】一起看西班牙和德国的模拟比赛，记住这次配合。',
                      'Importance': 0.6, 'LedgerSequence': 0, 'OccurredAt': timestamp(now), 'MatchID': MATCH}
            state = {
                'materials': {material_id: moment}, 'consumed': {}, 'materialTimes': {material_id: timestamp(now)},
                'matches': {MATCH: timestamp(now)}, 'finishedMatches': {}, 'nextIdle': timestamp(future),
                'task': {'id': 'demo-recovery-reflection-v1', 'userId': USER, 'matchId': MATCH, 'trigger': 'idle',
                         'moments': [moment], 'materialIds': [material_id], 'leaseUntil': timestamp(now-timedelta(hours=1)),
                         'lease': 1, 'attempts': 2, 'nextAttempt': timestamp(future), 'status': 'pending',
                         'reasonCode': 'flush_failed', 'steps': {}, 'reviewRejected': False},
            }
            cur.execute('INSERT INTO memory_reflection_state(user_id,state) VALUES(%s,%s) ON CONFLICT(user_id) DO NOTHING',
                        (USER, Jsonb(state)))
            for label, status, deliver, expire in [
                ('due', 'pending', now-timedelta(minutes=5), future),
                ('delivered', 'delivered', now-timedelta(hours=1), future),
                ('expired', 'suppressed', now-timedelta(hours=3), now-timedelta(hours=2)),
            ]:
                marker = 'recovery-demo:' + label
                cur.execute("""INSERT INTO proactive_reminders(user_id,match_id,home_team,away_team,kickoff_at,
                    lead_minutes,timezone,status,deliver_at,expire_at,subscription_id,kind)
                    SELECT %s,%s,%s,%s,%s,30,'Asia/Shanghai',%s,%s,%s,%s,'' WHERE NOT EXISTS
                    (SELECT 1 FROM proactive_reminders WHERE user_id=%s AND subscription_id=%s)""",
                    (USER, MATCH, '西班牙（恢复演示）', '德国', now+timedelta(minutes=25), status, deliver, expire, marker, USER, marker))

            # Capture the original publication outcome once. Never reset a drill
            # that has already been manually recovered on a later script run.
            cur.execute("""SELECT id FROM outbox_messages WHERE aggregate_type='recovery_demo_manifest'
                AND aggregate_id='recovery-demo-v1'""")
            if not cur.fetchone():
                cur.execute("""UPDATE outbox_messages o SET
                    status=CASE WHEN e.provider_event_id='recovery-drill-1' THEN 'failed' ELSE 'pending' END,
                    attempts=10,next_attempt_at=%s,last_error='模拟：事实投递暂时失败',updated_at=now()
                    FROM match_events e WHERE o.aggregate_type='match_event' AND o.payload->>'id'=e.id
                    AND e.match_id=%s AND e.provider_name='recovery-demo'""", (future, MATCH))
                cur.execute("""INSERT INTO outbox_messages(aggregate_type,aggregate_id,event_type,payload,status,next_attempt_at)
                    VALUES('recovery_demo_manifest','recovery-demo-v1','demo.created',%s,'published',now())""",
                    (Jsonb({'userId': USER, 'matchId': MATCH, 'createdAt': timestamp(now)}),))

    snapshot = request(f'/api/console/recovery?userId={USER}&matchId={MATCH}')
    report = {'userId': USER, 'matchId': MATCH, 'url': args.base_url + f'/console/#/console/recovery?userId={USER}&matchId={MATCH}',
              'createdAt': timestamp(now), 'snapshot': snapshot}
    output = ROOT / 'artifacts/local-ui/ops-pages-20261016/recovery-demo.json'
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({'userId': USER, 'matchId': MATCH, 'snapshot': snapshot}, ensure_ascii=False))


if __name__ == '__main__':
    main()
