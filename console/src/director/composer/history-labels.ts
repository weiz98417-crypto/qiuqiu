import { actionKinds, outcomeKinds } from './model';

const actions = new Map(actionKinds);
const outcomes = new Map(outcomeKinds);
const labels: Record<string, string> = {
  pending: '待判定', completed: '完成', blocked: '被封堵', saved: '被扑出', in_net: '入网', missed: '偏出／未命中',
  valid: '有效／成立', invalid: '无效／推翻', none: '无复核', checking: 'VAR 核查中', complete: '核查完成',
  partial: '部分待核实', unknown: '待核实', confirmed: '细节已核实', known: '已确认球员',
  auto: '自动反应', facts_only: '只记事实', manual: '人工话术', not_applicable: '不适用',
};

export const actionLabel = (value: string) => actions.get(value) ?? value;
export const outcomeLabel = (value: string) => outcomes.get(value) ?? value;
export const historyLabel = (value: string) => labels[value] ?? value;
