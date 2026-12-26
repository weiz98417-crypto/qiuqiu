import { describe, expect, it } from 'vitest';
import { actionResultLabel, actionResultOptions } from './catalog';

describe('football action result suggestions', () => {
  it('distinguishes a catch, parry, failed touch and no touch without inventing blame', () => {
    expect(actionResultOptions('save')).toEqual([
      ['抱住', '抱住'],
      ['挡出', '挡出'],
      ['触球但未阻止入网', '触球但未阻止入网'],
      ['未触到球', '未触到球'],
      ['pending', '待核实'],
      ['not_applicable', '不适用'],
      ['other', '其他＋说明'],
    ]);
    expect(actionResultLabel('save', '防守队员仍在争夺')).toBe('防守队员仍在争夺');
  });

  it('keeps historical result values readable in the action context', () => {
    expect(actionResultOptions('shoot')).toContainEqual(['saved', '被门将挡出']);
    expect(actionResultLabel('shoot', 'saved')).toBe('被门将挡出');
    expect(actionResultLabel('pass', 'completed')).toBe('到达本方球员');
    expect(actionResultLabel('old_import', 'saved')).toBe('被扑出');
    expect(actionResultLabel('pass', 'unknown')).toBe('待核实');
  });
});
