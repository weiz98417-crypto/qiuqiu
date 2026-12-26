import fs from 'node:fs/promises';
const cacheDir = new URL('../artifacts/local-ui/espn-source/', import.meta.url);

// The sample history is intentionally limited to matches on/after the 2026
// World Cup.  IDs are from ESPN's public match-summary API; details are
// fetched at seed time so the UI never contains invented lineups or events.
export const finishedMatches = [
  { matchId: 'demo-finished-premier-league', sourceLeague: 'eng.1', sourceEventId: '401879301', competition: '英超 · 2026-27' },
  { matchId: 'demo-finished-premier-league-liverpool', sourceLeague: 'eng.1', sourceEventId: '401879314', competition: '英超 · 2026-27' },
  { matchId: 'demo-finished-la-liga', sourceLeague: 'esp.1', sourceEventId: '401882895', competition: '西甲 · 2026-27' },
  { matchId: 'demo-finished-la-liga-levante', sourceLeague: 'esp.1', sourceEventId: '401882902', competition: '西甲 · 2026-27' },
  { matchId: 'demo-finished-serie-a', sourceLeague: 'ita.1', sourceEventId: '401874937', competition: '意甲 · 2026-27' },
  { matchId: 'demo-finished-serie-a-juventus', sourceLeague: 'ita.1', sourceEventId: '401874746', competition: '意甲 · 2026-27' },
  { matchId: 'demo-finished-world-cup', sourceLeague: 'fifa.world', sourceEventId: '760495', competition: '国际足联世界杯 · 2026' },
];

export const scheduledMatches = [
  { matchId: 'demo-scheduled-premier-league', sourceLeague: 'eng.1', sourceEventId: '401879284', competition: '英超 · 2026-27' },
];

const teamNameZh = {
  Arsenal: '阿森纳', 'Coventry City': '考文垂城', Liverpool: '利物浦', 'Nottingham Forest': '诺丁汉森林',
  'Aston Villa': '阿斯顿维拉',
  'Athletic Club': '毕尔巴鄂竞技', 'Atlético Madrid': '马德里竞技', Levante: '莱万特', 'Real Betis': '皇家贝蒂斯',
  Internazionale: '国际米兰', Napoli: '那不勒斯', Juventus: '尤文图斯', Parma: '帕尔马', England: '英格兰', 'Congo DR': '刚果（金）',
};
const venueZh = {
  'Emirates Stadium': '酋长球场', Anfield: '安菲尔德球场', 'San Mamés': '圣马梅斯球场',
  'Villa Park': '维拉公园球场',
  'Estadi Ciutat de València': '瓦伦西亚市立球场', 'San Siro': '圣西罗球场', 'Allianz Stadium': '安联球场',
  'Mercedes-Benz Stadium': '梅赛德斯-奔驰体育场',
};
const refereeZh = {
  'Thomas Bramall': '托马斯·布拉莫尔', 'Samuel Barrott': '塞缪尔·巴罗特', 'José Luis Munuera Montero': '何塞·路易斯·穆努埃拉·蒙特罗',
  'Ricardo de Burgos Bengoetxea': '里卡多·德·布尔戈斯·本戈切亚', 'Simone Sozza': '西蒙尼·索扎',
  'Francesco Fourneau': '弗朗切斯科·福尔诺', 'Adham Mohammad': '阿德汉·穆罕默德',
};
const positionZh = { G: '门将', GK: '门将', D: '后卫', 'CD-L': '后卫', 'CD-R': '后卫', M: '中场', F: '前锋', LF: '前锋', RF: '前锋', AM: '前腰', CM: '中场', DM: '后腰', CB: '中后卫', LB: '左后卫', RB: '右后卫', ST: '前锋', LW: '左边锋', RW: '右边锋' };
const statisticDefinitions = [
  { key: 'possessionPct', label: '控球率', unit: '%' },
  { key: 'totalShots', label: '射门' },
  { key: 'shotsOnTarget', label: '射正' },
  { key: 'expectedGoals', label: '预期进球' },
  { key: 'wonCorners', label: '角球' },
  { key: 'foulsCommitted', label: '犯规' },
  { key: 'offsides', label: '越位' },
  { key: 'yellowCards', label: '黄牌' },
  { key: 'redCards', label: '红牌' },
  { key: 'saves', label: '扑救' },
  { key: 'accuratePasses', label: '成功传球' },
  { key: 'totalPasses', label: '传球总数' },
  { key: 'interceptions', label: '拦截' },
  { key: 'totalTackles', label: '抢断' },
  { key: 'blockedShots', label: '封堵射门' },
];

function zhTeam(name) { return teamNameZh[name] || name; }
function zhVenue(name) { return venueZh[name] || name; }
function zhReferee(name) { return refereeZh[name] || name; }
function zhRound(name) {
  return (name || '')
    .replace(/^\d{4}-\d{2} English Premier League$/i, '英格兰超级联赛')
    .replace(/^\d{4}-\d{2} Spanish LALIGA$/i, '西甲联赛')
    .replace(/^\d{4}-\d{2} Italian Serie A$/i, '意甲联赛')
    .replace(/FIFA World Cup/gi, '国际足联世界杯')
    .replace(/Round of 32/gi, '三十二强赛')
    .replace(/Round of 16/gi, '十六强赛')
    .replace(/Quarterfinals?/gi, '四分之一决赛')
    .replace(/Premier League/gi, '英格兰超级联赛')
    .replace(/La Liga/gi, '西甲联赛')
    .replace(/Serie A/gi, '意甲联赛');
}

function eventPeriod(event) {
  const n = event.period?.number;
  if (n === 1) return 'first_half';
  if (n === 2) return 'second_half';
  return 'fulltime';
}

function espnEventType(event) {
  const type = event.type?.type || '';
  if (type === 'goal' || type.startsWith('goal---') || type === 'penalty---scored') return 'goal';
  if (type === 'yellow-card') return 'yellow_card';
  if (type === 'red-card' || type === 'second-yellow') return 'red_card';
  if (type === 'substitution') return 'substitution';
  return null;
}

function teamSide(event, summary) {
  const id = event.team?.id?.toString();
  const roster = summary.rosters?.find((r) => r.team?.id?.toString() === id);
  return roster?.homeAway || '';
}

function playerNames(event) {
  return (event.participants || []).map((p) => p.athlete?.displayName).filter(Boolean);
}

function toPlayers(roster) {
  return (roster.roster || []).map((entry) => ({
    number: entry.jersey || '',
    name: entry.athlete?.displayName || '',
    position: positionZh[entry.position?.abbreviation] || entry.position?.abbreviation || '',
    lineup: entry.starter ? 'starter' : 'bench',
  })).filter((player) => player.name);
}

function statisticValue(statistic) {
  const value = Number(statistic?.value ?? statistic?.displayValue);
  return Number.isFinite(value) ? value : null;
}

function toStatistics(summary) {
  const teams = summary.boxscore?.teams || [];
  const homeStats = new Map((teams.find((team) => team.homeAway === 'home')?.statistics || []).map((stat) => [stat.name, stat]));
  const awayStats = new Map((teams.find((team) => team.homeAway === 'away')?.statistics || []).map((stat) => [stat.name, stat]));
  return statisticDefinitions.map((definition) => {
    const home = statisticValue(homeStats.get(definition.key));
    const away = statisticValue(awayStats.get(definition.key));
    if (home === null || away === null) return null;
    return { ...definition, home, away };
  }).filter(Boolean);
}

export async function loadEspnMatch(seed) {
  const url = `https://site.web.api.espn.com/apis/site/v2/sports/soccer/${seed.sourceLeague}/summary?event=${seed.sourceEventId}`;
  const response = await fetch(url, { signal: AbortSignal.timeout(45000) });
  if (!response.ok) throw new Error(`ESPN summary ${seed.sourceEventId} -> ${response.status}`);
  const summary = await response.json();
  await fs.mkdir(cacheDir, { recursive: true });
  await fs.writeFile(new URL(`${seed.sourceEventId}.json`, cacheDir), JSON.stringify(summary));
  const competition = summary.header?.competitions?.[0];
  const competitors = competition?.competitors || [];
  const home = competitors.find((c) => c.homeAway === 'home');
  const away = competitors.find((c) => c.homeAway === 'away');
  if (!home || !away) throw new Error(`ESPN summary ${seed.sourceEventId} has no home/away teams`);
  const info = summary.gameInfo || {};
  const officials = (info.officials || []).filter((o) => o.position?.name === 'Referee');
  const venue = info.venue?.fullName || competition.venue?.fullName || '';
  const events = (summary.keyEvents || []).map((event) => {
    const eventType = espnEventType(event);
    if (!eventType || event.shootout) return null;
    const side = teamSide(event, summary);
    const names = playerNames(event);
    const roles = eventType === 'goal'
      ? names.map((name, index) => ({ role: index === 0 ? 'scorer' : index === 1 ? 'assist' : 'pre_assist', name, teamId: side, teamName: zhTeam(event.team?.displayName || '') }))
      : eventType === 'substitution'
        ? names.map((name, index) => ({ role: index === 0 ? 'sub_on' : 'sub_off', name, teamId: side, teamName: zhTeam(event.team?.displayName || '') }))
        : names.map((name) => ({ role: 'player', name, teamId: side, teamName: zhTeam(event.team?.displayName || '') }));
    return {
      source: 'historical-record', providerName: 'espn-match-summary', providerEventId: event.id,
      period: eventPeriod(event), clock: event.clock?.displayValue || '0\'', eventType,
      teamId: side, teamName: zhTeam(event.team?.displayName || ''), playerName: names[0] || '',
      participants: roles,
      score: { home: 0, away: 0 }, intensity: eventType === 'goal' ? 5 : 2,
      sentiment: eventType === 'goal' ? 'celebratory' : 'neutral',
      visibility: 'public', factStatus: 'confirmed', confidence: 0.99,
      description: eventType === 'goal'
        ? `进球：${names[0] || '未知球员'}${names[1] ? `（助攻：${names[1]}）` : ''}`
        : eventType === 'yellow_card'
          ? `黄牌：${names[0] || '未知球员'}`
          : eventType === 'red_card'
            ? `红牌：${names[0] || '未知球员'}`
            : `换人：${names[0] || '未知球员'} 替换 ${names[1] || '未知球员'}`,
      evidence: { provider: 'ESPN', sourceUrl: url, originalDescription: event.text || event.shortText || '' },
    };
  }).filter(Boolean);
  return {
    ...seed,
    sourceCompleted: Boolean(competition?.status?.type?.completed),
    sourceState: competition?.status?.type?.state,
    homeTeam: zhTeam(home.team.displayName),
    awayTeam: zhTeam(away.team.displayName),
    kickoff: competition.startDate || competition.date || summary.header?.date,
    round: zhRound(summary.header?.season?.name || competition.altGameNote || summary.header?.season?.slug),
    venue: zhVenue(venue),
    referee: officials.map((o) => zhReferee(o.displayName || o.fullName)).join(' / '),
    homeScore: Number(home.score || 0), awayScore: Number(away.score || 0),
    homeFormation: summary.rosters?.find((r) => r.homeAway === 'home')?.formation || '',
    awayFormation: summary.rosters?.find((r) => r.homeAway === 'away')?.formation || '',
    homePlayers: toPlayers(summary.rosters?.find((r) => r.homeAway === 'home') || {}),
    awayPlayers: toPlayers(summary.rosters?.find((r) => r.homeAway === 'away') || {}),
    stats: toStatistics(summary),
    events,
    sourceUrl: url,
  };
}

export function finishedConfig(seed) {
  return {
    homeTeam: seed.homeTeam,
    awayTeam: seed.awayTeam,
    competition: seed.competition,
    kickoff: seed.kickoff,
    round: seed.round,
    venue: seed.venue,
    referee: seed.referee,
    homeCoach: seed.homeCoach,
    awayCoach: seed.awayCoach,
    homeFormation: seed.homeFormation,
    awayFormation: seed.awayFormation,
    homePlayers: seed.homePlayers,
    awayPlayers: seed.awayPlayers,
    stats: seed.stats,
    lifecycle: 'draft',
  };
}

export function scheduledConfig(seed) {
  return {
    homeTeam: seed.homeTeam,
    awayTeam: seed.awayTeam,
    competition: seed.competition,
    kickoff: seed.kickoff,
    round: seed.round,
    venue: seed.venue,
    referee: seed.referee,
    homeCoach: seed.homeCoach,
    awayCoach: seed.awayCoach,
    homeFormation: seed.homeFormation,
    awayFormation: seed.awayFormation,
    homePlayers: seed.homePlayers,
    awayPlayers: seed.awayPlayers,
    lifecycle: 'draft',
  };
}

