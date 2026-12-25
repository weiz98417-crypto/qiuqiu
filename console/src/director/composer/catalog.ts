export type ActionResultOption = [value: string, label: string];

const asOptions = (...labels: string[]): ActionResultOption[] =>
  labels.map((label) => [label, label]);

// Suggestions describe observed football behavior, never responsibility or
// an official ruling. Free text remains a valid result for historical data.
const resultsByAction: Record<string, ActionResultOption[]> = {
  receive: asOptions('控制住球', '触球但未控制住', '未接触到球'),
  pass: [['completed', '到达本方球员'], ...asOptions('被对方截断', '未到达本方球员')],
  carry: asOptions('保持控制', '被对方夺走', '失去控制'),
  dribble: asOptions('越过防守继续推进', '受阻未能通过', '失去控球'),
  shoot: [
    ['in_net', '球入网'],
    ...asOptions('被门将抱住'),
    ['saved', '被门将挡出'],
    ['blocked', '被防守球员封堵'],
    ...asOptions('中门框未入'),
    ['missed', '未中目标'],
  ],
  run: asOptions('完成跑动', '被阻挡', '跑动中断'),
  screen: asOptions('形成阻挡', '被绕过', '未形成阻挡'),
  feint: asOptions('已实施', '动作未完成'),
  dummy: asOptions('球从身旁通过', '仍发生触球'),
  press: asOptions('仍在施压', '对手已脱离', '施压结束'),
  mark: asOptions('保持跟随', '被摆脱', '已交接盯防'),
  double_team: asOptions('形成合围', '未形成合围', '对手已脱离'),
  recover: asOptions('已追至对抗位置', '仍在回追', '停止回追但未追至对抗位置'),
  tackle: asOptions('夺得球权', '触到球但未控住', '未触到球'),
  intercept: asOptions('截得并控球', '触球改变线路', '未触到球'),
  block: asOptions('挡住来球', '触球但未阻止来球', '未触到球'),
  clear: asOptions('将球处理出原区域', '处理未完成', '未触到球'),
  save: asOptions('抱住', '挡出', '触球但未阻止入网', '未触到球'),
  come_out: asOptions('接触到球', '未接触到球', '中途返回'),
  claim: asOptions('控制住球', '脱手', '未接到球'),
  punch: asOptions('击到球', '未击到球'),
  distribute: asOptions('已释放球', '出球受阻'),
  duel: asOptions('保持身位', '被挤开', '对抗仍在持续'),
  aerial_duel: asOptions('触到球', '未触到球'),
  slide_tackle: asOptions('触到球', '仅接触对手', '同时触及球和对手', '均未触及'),
  hold: asOptions('发生拉拽', '尝试但未形成拉拽'),
  push: asOptions('发生推搡', '尝试但未形成推搡'),
  hand_contact: asOptions('手／臂触球', '未触球', '接触部位待核实'),
  other: [],
};

const common: ActionResultOption[] = [
  ['pending', '待核实'],
  ['not_applicable', '不适用'],
  ['other', '其他＋说明'],
];
const legacyLabels: Record<string, string> = {
  pending: '待核实',
  unknown: '待核实',
  not_applicable: '不适用',
  other: '其他＋说明',
  completed: '完成',
  blocked: '被封堵',
  saved: '被扑出',
  in_net: '入网',
  missed: '未中目标',
};

export function actionResultOptions(kind: string): ActionResultOption[] {
  return [...(resultsByAction[kind] ?? []), ...common].map(([value, label]) => [value, label]);
}

export function actionResultLabel(kind: string, value: string): string {
  return resultsByAction[kind]?.find(([key]) => key === value)?.[1]
    ?? legacyLabels[value]
    ?? value;
}
