import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import EventComposer from './EventComposer';
import { createComposition, readDraft, type Command, type Composition } from './model';
vi.mock('./VoiceInput', () => ({ default: () => null }));
beforeEach(()=>localStorage.clear());
afterEach(cleanup);
function renderComposer(initial?:Composition){
 const onPublish=vi.fn().mockResolvedValue(undefined),onPreview=vi.fn().mockResolvedValue(undefined);
 render(<EventComposer initial={initial??createComposition('test','second_half','62:00')} matchFactVersion={12} homeTeam="西班牙" awayTeam="德国" rosters={{home:[{name:'亚马尔',number:'19'},{name:'莫拉塔',number:'7'}],away:[{name:'诺伊尔',number:'1'},{name:'穆西亚拉',number:'10'}]}} onPreview={onPreview} onPublish={onPublish}/>);
 return{onPublish,onPreview};
}
it('focuses the prototype roster for substitution slots and assigns each choice to the named slot', () => {
 renderComposer();
 fireEvent.click(screen.getByRole('button', { name: '添加换人组' }));
 const group = within(screen.getByRole('heading', { name: '换人组' }).closest('article')!);
 fireEvent.click(group.getByRole('button', { name: '选择下场者' }));
 const roster = within(screen.getByRole('complementary', { name: '人员库' }));
 expect(roster.getByText('换人组 1 · 下场者')).toBeInTheDocument();
 expect(screen.getByRole('complementary', {name: '人员库'})).toHaveFocus();
 fireEvent.click(roster.getByRole('button', { name: '7 莫拉塔' }));
 expect(group.getByText('下场者：莫拉塔')).toBeInTheDocument();
 expect(roster.getByRole('button', {name: '7 莫拉塔'})).toHaveAttribute('aria-pressed', 'true');
 fireEvent.click(group.getByRole('button', { name: '选择上场者' }));
 expect(roster.getByText('换人组 1 · 上场者')).toBeInTheDocument();
 fireEvent.click(roster.getByRole('button', { name: '19 亚马尔' }));
 expect(group.getByText('上场者：亚马尔')).toBeInTheDocument();
 expect(group.getByText('下场者：莫拉塔')).toBeInTheDocument();
});

it('keeps roster browsing visibly selected without assigning a player to an unspecified slot', () => {
 renderComposer();
 const player = screen.getByRole('button', { name: '19 亚马尔' });
 fireEvent.click(player);
 expect(player).toHaveAttribute('aria-pressed', 'true');
 expect(screen.getByRole('status', { name: '人员选择提示' })).toHaveTextContent('亚马尔');
 expect(screen.getByRole('status', { name: '人员选择提示' })).toHaveTextContent('选择人员槽位');
 expect(screen.queryAllByTestId('action-card')).toHaveLength(0);
});
it('keeps both teams actions and their actors while browsing the opposite roster',()=>{
 const onPublish=vi.fn();render(<EventComposer initial={createComposition('test','second_half','62:00')} matchFactVersion={0} homeTeam="西班牙" awayTeam="德国" rosters={{home:[{name:'亚马尔',number:'19'}],away:[{name:'诺伊尔',number:'1'}]}} onPreview={vi.fn()} onPublish={onPublish}/>);
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 let cards=screen.getAllByTestId('action-card');
 fireEvent.click(within(cards[0]).getByRole('button',{name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button',{name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 cards=screen.getAllByTestId('action-card');
 fireEvent.change(within(cards[1]).getByLabelText('动作球队'),{target:{value:'away'}});
 fireEvent.click(within(cards[1]).getByRole('button',{name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button',{name:'德国名单'}));
 fireEvent.click(screen.getByRole('button',{name:'1 诺伊尔'}));
 expect(cards[0]).toHaveTextContent('亚马尔');expect(cards[1]).toHaveTextContent('诺伊尔');
 fireEvent.click(screen.getByRole('button',{name:'西班牙名单'}));
 expect(screen.getAllByTestId('action-card')[1]).toHaveTextContent('诺伊尔');
 expect(onPublish).not.toHaveBeenCalled();
});

it('keeps action links attached to stable actions after moving their display order',async()=>{
 const {onPublish}=renderComposer();
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 let cards=screen.getAllByTestId('action-card');
 fireEvent.change(within(cards[1]).getByLabelText('足球动作'),{target:{value:'shoot'}});
 const related=within(cards[1]).getByLabelText('关联动作') as HTMLSelectElement;
 const firstId=related.options[1].value;
 fireEvent.change(related,{target:{value:firstId}});
 fireEvent.change(within(cards[1]).getByLabelText('动作关系'),{target:{value:'follows'}});
 fireEvent.click(within(cards[1]).getByRole('button',{name:'动作上移'}));
 cards=screen.getAllByTestId('action-card');
 expect(within(cards[0]).getByLabelText('足球动作')).toHaveValue('shoot');
 expect(within(cards[0]).getByLabelText('关联动作')).toHaveValue(firstId);
 fireEvent.click(cards[1].querySelector('summary')!);
 fireEvent.click(within(cards[1]).getByRole('button',{name:'移除动作'}));
 expect(screen.getByText('该动作仍被引用，请先调整关联。')).toBeInTheDocument();
 expect(screen.getAllByTestId('action-card')).toHaveLength(2);
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 const cmd=onPublish.mock.calls[0][0] as Command;
 expect(cmd.composition.actions[0]).toMatchObject({kind:'shoot',targetActionId:firstId,relation:'follows'});
 expect(cmd.composition.actions[1].id).toBe(firstId);
});

it('keeps the scorer and one explicitly confirmed assist distinct from the action participants',async()=>{
 const {onPublish}=renderComposer();
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 fireEvent.click(within(screen.getByTestId('action-card')).getByRole('button',{name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button',{name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button',{name:'7 莫拉塔'}));
 fireEvent.click(screen.getByRole('button',{name:'添加结果'}));
 const goal=within(screen.getByTestId('outcome-card'));
 expect(goal.getByLabelText('正式助攻')).toHaveValue('unknown');
 fireEvent.click(goal.getByRole('button',{name:'选择射手'}));
 fireEvent.click(screen.getByRole('button',{name:'7 莫拉塔'}));
 fireEvent.change(goal.getByLabelText('正式助攻'),{target:{value:'known'}});
 fireEvent.click(goal.getByRole('button',{name:'选择助攻球员'}));
 fireEvent.click(screen.getByRole('button',{name:'19 亚马尔'}));
 fireEvent.change(goal.getByLabelText('当前判定'),{target:{value:'valid'}});
 fireEvent.change(goal.getByLabelText('复核进度'),{target:{value:'checking'}});
 fireEvent.change(goal.getByLabelText('细节核实'),{target:{value:'partial'}});
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 const cmd=onPublish.mock.calls[0][0] as Command;
 expect(cmd.composition.outcomes[0]).toMatchObject({ruling:'valid',review:'checking',verification:'partial',goal:{scorer:{name:'莫拉塔'},assist:{state:'known',player:{name:'亚马尔'}}}});
 expect(cmd.composition.actions[0].actors).toHaveLength(2);
});

it('preserves both teams substitution groups and a state with a later ending in one publication',async()=>{
 const {onPublish}=renderComposer();
 fireEvent.click(screen.getByRole('button',{name:'添加换人组'}));
 let groups=screen.getAllByRole('heading',{name:'换人组'}).map(h=>within(h.closest('article')!));
 fireEvent.click(groups[0].getByRole('button',{name:'选择下场者'}));
 fireEvent.click(screen.getByRole('button',{name:'7 莫拉塔'}));
 fireEvent.click(groups[0].getByRole('button',{name:'选择上场者'}));
 fireEvent.click(screen.getByRole('button',{name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button',{name:'德国名单'}));
 fireEvent.click(screen.getByRole('button',{name:'添加换人组'}));
 groups=screen.getAllByRole('heading',{name:'换人组'}).map(h=>within(h.closest('article')!));
 fireEvent.click(groups[1].getByRole('button',{name:'选择下场者'}));
 fireEvent.click(screen.getByRole('button',{name:'10 穆西亚拉'}));
 fireEvent.click(groups[1].getByRole('button',{name:'选择上场者'}));
 fireEvent.click(screen.getByRole('button',{name:'1 诺伊尔'}));
 fireEvent.click(screen.getByRole('button',{name:'添加持续战术状态'}));
 fireEvent.change(screen.getByLabelText('战术内容'),{target:{value:'全队高位施压'}});
 fireEvent.change(screen.getByLabelText('开始时间'),{target:{value:'61:30'}});
 expect(screen.getByLabelText('结束时间（可后补）')).toHaveValue('');
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 const cmd=onPublish.mock.calls[0][0] as Command;
 expect(cmd.composition.substitutions).toMatchObject([{teamId:'home',off:{name:'莫拉塔'},on:{name:'亚马尔'}},{teamId:'away',off:{name:'穆西亚拉'},on:{name:'诺伊尔'}}]);
 expect(cmd.composition.tacticalStates).toMatchObject([{teamId:'away',content:'全队高位施压',startClock:'61:30'}]);
});

it('sends shootout opportunity and retake identity separately from the match score',async()=>{
 const {onPublish}=renderComposer();
 fireEvent.click(screen.getByRole('button',{name:'添加点球主罚'}));
 fireEvent.change(screen.getByLabelText('主罚机会 ID'),{target:{value:'home-kick-3'}});
 fireEvent.change(screen.getByLabelText('本队第几次机会'),{target:{value:'3'}});
 fireEvent.change(screen.getByLabelText('本机会第几次尝试'),{target:{value:'2'}});
 fireEvent.change(screen.getByLabelText('关联原尝试 ID'),{target:{value:'kick-3-attempt-1'}});
 fireEvent.change(screen.getByLabelText('主罚结果'),{target:{value:'scored'}});
 fireEvent.change(screen.getByLabelText('主罚有效性'),{target:{value:'valid'}});
 fireEvent.click(screen.getByRole('button',{name:'暂存候选'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 const cmd=onPublish.mock.calls[0][0] as Command;
 expect(cmd.mode).toBe('candidate');
 expect(cmd.composition.shootoutKicks).toMatchObject([{opportunityId:'home-kick-3',kickNumber:3,attemptNumber:2,previousAttemptId:'kick-3-attempt-1',result:'scored',ruling:'valid'}]);
 expect(cmd.composition.outcomes).toEqual([]);
});

it('reloads conflicting server versions for review while retaining local edits until an explicit retry',async()=>{
 const initial={...createComposition('test','first_half','14:00'),id:'published-event',revision:2,title:'已发布事件',description:'原先描述'};
 const onPublish=vi.fn().mockRejectedValueOnce(Object.assign(new Error('版本冲突'),{status:409})).mockImplementation(async(cmd:Command)=>({composition:{...cmd.composition,revision:cmd.expectedRevision+1,status:'published'},snapshot:{score:{home:1,away:0}},matchFactVersion:15,warnings:[]}));
 const onPreview=vi.fn().mockResolvedValue(undefined);
 const onReload=vi.fn().mockResolvedValue({composition:{...initial,revision:3,description:'另一位导演已核实的服务器描述'},matchFactVersion:14});
 render(<EventComposer initial={initial} matchFactVersion={12} homeTeam="西班牙" awayTeam="德国" rosters={{home:[],away:[]}} onPreview={onPreview} onPublish={onPublish} onReload={onReload}/>);
 fireEvent.change(screen.getByLabelText('事件描述'),{target:{value:'本机正在补充的详细过程'}});
 fireEvent.change(screen.getByLabelText('补充／更正原因'),{target:{value:'根据现场画面补充'}});
 fireEvent.click(screen.getByRole('button',{name:'发布补充／更正'}));
 expect(await screen.findByText('版本冲突')).toBeInTheDocument();
 fireEvent.click(screen.getByRole('button',{name:'重读版本并核对'}));
 await waitFor(()=>expect(onReload).toHaveBeenCalledTimes(1));
 expect(screen.getByLabelText('事件描述')).toHaveValue('本机正在补充的详细过程');
 expect(await screen.findByText('另一位导演已核实的服务器描述', {selector:'p'})).toBeInTheDocument();
 expect(onPublish).toHaveBeenCalledTimes(1);
 fireEvent.click(screen.getByRole('button',{name:'发布补充／更正'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(2));
 const first=onPublish.mock.calls[0][0] as Command,next=onPublish.mock.calls[1][0] as Command;
 expect(next).toMatchObject({expectedRevision:3,expectedMatchFactVersion:14,composition:{description:'本机正在补充的详细过程'}});
 expect(next.commandId).not.toBe(first.commandId);
 await screen.findByText('完整事件已发布。');
 expect(screen.queryByText(/服务器当前版本/)).not.toBeInTheDocument();
 fireEvent.change(screen.getByLabelText('事件描述'),{target:{value:'连续编排的下一个事件'}});
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(3));
 expect(onPublish.mock.calls[2][0]).toMatchObject({expectedRevision:0,expectedMatchFactVersion:15,composition:{description:'连续编排的下一个事件'}});
});

it('keeps manual response text, intensity, animation and template preview on the unified publish command',async()=>{
 const {onPublish,onPreview}=renderComposer();
 onPreview.mockImplementation(async(cmd:Command)=>({composition:cmd.composition,snapshot:{score:{home:2,away:0}},matchFactVersion:12,warnings:['射手仍待核实']}));
 fireEvent.change(screen.getByLabelText('事件描述'),{target:{value:'导演手填整段攻防背景'}});
 fireEvent.click(screen.getByRole('button', {name:'人工话术'}));
 fireEvent.change(screen.getByLabelText('强度 1–5'),{target:{value:'5'}});
 fireEvent.change(screen.getByLabelText('球伴动作'),{target:{value:'celebrate'}});
 fireEvent.click(screen.getByText('描述／话术模板',{selector:'summary'}));
 fireEvent.change(screen.getByLabelText('模板填入位置'),{target:{value:'manualText'}});
 fireEvent.change(screen.getByLabelText('模板搜索'),{target:{value:'补射得手'}});
 fireEvent.click(screen.getByRole('button',{name:'补射得手，把比分改写。'}));
 expect(screen.getByLabelText('事件描述')).toHaveValue('导演手填整段攻防背景');
 expect(screen.getByLabelText('人工话术')).toHaveValue('补射得手，把比分改写。');
 fireEvent.click(screen.getByRole('button',{name:'发送预览'}));
 expect(await screen.findByText('射手仍待核实')).toBeInTheDocument();
 expect(screen.getByText(/预计比分.*2–0/)).toBeInTheDocument();expect(onPublish).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 expect(onPublish.mock.calls[0][0]).toMatchObject({composition:{description:'导演手填整段攻防背景',response:{mode:'manual',intensity:5,recommendedAction:'celebrate',manualText:'补射得手，把比分改写。'}}});
 expect(onPublish.mock.calls[0][0].commandId).toBe(onPreview.mock.calls[0][0].commandId);
});

it('publishes explicitly unknown event time without substituting the live match clock',async()=>{
 const {onPublish}=renderComposer();
 fireEvent.click(screen.getByLabelText('事件发生时间待核实'));
 expect(screen.getByLabelText('事件发生时间')).toBeDisabled();
 expect(screen.getByLabelText('事件发生时间')).toHaveValue('');
 expect(within(screen.getByRole('region',{name:'完整事件发布预览'})).getByText(/下半场 时间待核实/)).toBeInTheDocument();
 fireEvent.change(screen.getByLabelText('事件描述'),{target:{value:'只确认进攻发生，时间尚待核实'}});
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 expect(onPublish.mock.calls[0][0]).toMatchObject({composition:{clock:'',clockUnknown:true}});
});

it('reviews actors, goal attribution, substitutions, persistent states and revision differences together',()=>{
 const initial={...createComposition('test','first_half','14:00'),id:'preview-revision',revision:2,description:'先前描述'};
 renderComposer(initial);
 fireEvent.change(screen.getByLabelText('事件描述'),{target:{value:'核对后的完整攻防描述'}});
 fireEvent.click(screen.getByRole('button',{name:'添加动作'}));
 const action=within(screen.getByTestId('action-card'));
 fireEvent.change(action.getByLabelText('足球动作'),{target:{value:'shoot'}});
 fireEvent.change(action.getByLabelText('主要结果'),{target:{value:'in_net'}});
 fireEvent.click(action.getByRole('button',{name:'选择参与者'}));fireEvent.click(screen.getByRole('button',{name:'7 莫拉塔'}));
 fireEvent.click(screen.getByRole('button',{name:'添加结果'}));
 const goal=within(screen.getByTestId('outcome-card'));
 fireEvent.click(goal.getByRole('button',{name:'选择射手'}));fireEvent.click(screen.getByRole('button',{name:'7 莫拉塔'}));
 fireEvent.change(goal.getByLabelText('当前判定'),{target:{value:'valid'}});
 fireEvent.change(goal.getByLabelText('正式助攻'),{target:{value:'none'}});
 fireEvent.click(screen.getByRole('button',{name:'添加换人组'}));
 const group=within(screen.getByRole('heading',{name:'换人组'}).closest('article')!);
 fireEvent.click(group.getByRole('button',{name:'选择下场者'}));fireEvent.click(screen.getByRole('button',{name:'7 莫拉塔'}));
 fireEvent.click(group.getByRole('button',{name:'选择上场者'}));fireEvent.click(screen.getByRole('button',{name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button',{name:'添加持续战术状态'}));fireEvent.change(screen.getByLabelText('战术内容'),{target:{value:'全队高位压迫'}});
 const preview=within(screen.getByRole('region',{name:'完整事件发布预览'}));
 expect(preview.getByText(/莫拉塔：射门 → 球入网/,{selector:'li'})).toBeInTheDocument();
 expect(preview.getByText(/射手 西班牙 莫拉塔，正式助攻 确认无助攻/,{selector:'li'})).toBeInTheDocument();
 expect(preview.getByText(/莫拉塔下场 → 亚马尔上场/,{selector:'li'})).toBeInTheDocument();
 expect(preview.getByText(/全队高位压迫.*持续中/,{selector:'li'})).toBeInTheDocument();
 fireEvent.click(preview.getByText('展开完整事件核对清单', {selector:'summary'}));
 const diff=within(preview.getByRole('region',{name:'修订前后差异'}));
 expect(diff.getByRole('cell',{name:'先前描述'})).toBeInTheDocument();
 expect(diff.getByRole('cell',{name:'核对后的完整攻防描述'})).toBeInTheDocument();
});

it('keeps old free-text results and offers only action-specific readable result suggestions',async()=>{
 const initial=createComposition('test','first_half','14:00');
 initial.actions=[{id:'legacy-action',teamId:'home',kind:'shoot',actors:[],result:{main:'碰到门框后弹回'}}];
 const {onPublish}=renderComposer(initial);
 let action=within(screen.getByTestId('action-card'));
 expect(action.getByRole('combobox',{name:'主要结果'})).toHaveValue('碰到门框后弹回');
 expect(action.getByRole('option',{name:'碰到门框后弹回'})).toBeInTheDocument();
 fireEvent.change(action.getByLabelText('足球动作'),{target:{value:'pass'}});
 action=within(screen.getByTestId('action-card'));
 expect(within(action.getByRole('combobox',{name:'主要结果'})).queryByRole('option',{name:'球入网'})).not.toBeInTheDocument();
 expect(action.getByRole('combobox',{name:'主要结果'})).toHaveValue('碰到门框后弹回');
 fireEvent.click(screen.getByRole('button',{name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 expect(onPublish.mock.calls[0][0]).toMatchObject({composition:{actions:[{kind:'pass',result:{main:'碰到门框后弹回'}}]}});
});


it('keeps action cards compact and restores their full editor and selections when reopened', () => {
 renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'添加动作'}));
 let cards=screen.getAllByTestId('action-card');
 fireEvent.click(within(cards[0]).getByRole('button', {name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button', {name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button', {name:'添加动作'}));
 cards=screen.getAllByTestId('action-card');
 expect(cards[0].querySelector('details')).not.toHaveAttribute('open');
 expect(cards[1].querySelector('details')).toHaveAttribute('open');
 expect(cards[0].querySelector('summary')).toHaveTextContent('亚马尔');
 fireEvent.click(cards[0].querySelector('summary')!);
 expect(cards[0].querySelector('details')).toHaveAttribute('open');
 expect(cards[1].querySelector('details')).not.toHaveAttribute('open');
 expect(within(cards[0]).getByRole('button', {name:'选择参与者'})).toBeVisible();
 expect(within(cards[0]).getByText('亚马尔', {selector:'.composer-chip'})).toBeInTheDocument();
});

it('resets roster search and selects the correct team for own-goal, assist, kicker and opposing goalkeeper slots', async () => {
 const {onPublish}=renderComposer();
 fireEvent.change(screen.getByLabelText('搜索球员'), {target:{value:'不匹配'}});
 fireEvent.click(screen.getByRole('button', {name:'添加结果'}));
 const goal=within(screen.getByTestId('outcome-card'));
 fireEvent.change(goal.getByLabelText('进球归属'), {target:{value:'own_goal'}});
 fireEvent.click(goal.getByRole('button', {name:'选择乌龙球员'}));
 expect(screen.getByRole('button', {name:'德国名单'})).toHaveAttribute('aria-pressed', 'true');
 expect(screen.getByLabelText('搜索球员')).toHaveValue('');
 fireEvent.click(screen.getByRole('button', {name:'1 诺伊尔'}));
 fireEvent.change(goal.getByLabelText('进球归属'), {target:{value:'normal'}});
 fireEvent.change(goal.getByLabelText('正式助攻'), {target:{value:'known'}});
 fireEvent.click(goal.getByRole('button', {name:'选择助攻球员'}));
 expect(screen.getByRole('button', {name:'西班牙名单'})).toHaveAttribute('aria-pressed', 'true');
 fireEvent.click(screen.getByRole('button', {name:'19 亚马尔'}));
 fireEvent.click(goal.getByRole('button', {name:'选择射手'}));
 fireEvent.click(screen.getByRole('button', {name:'7 莫拉塔'}));
 fireEvent.click(screen.getByRole('button', {name:'添加点球主罚'}));
 fireEvent.click(screen.getByRole('button', {name:'选择主罚者'}));
 fireEvent.click(screen.getByRole('button', {name:'7 莫拉塔'}));
 fireEvent.click(screen.getByRole('button', {name:'选择门将'}));
 expect(screen.getByRole('button', {name:'德国名单'})).toHaveAttribute('aria-pressed', 'true');
 fireEvent.click(screen.getByRole('button', {name:'1 诺伊尔'}));
 fireEvent.click(screen.getByRole('button', {name:'发布完整事件'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 expect(onPublish.mock.calls[0][0]).toMatchObject({composition:{outcomes:[{goal:{scorer:{name:'莫拉塔',teamId:'home'},assist:{player:{name:'亚马尔',teamId:'home'}}}}],shootoutKicks:[{kicker:{name:'莫拉塔',teamId:'home'},goalkeeper:{name:'诺伊尔',teamId:'away'}}]}});
});


it('lists every unresolved player role and event time in the publish review', () => {
 renderComposer();
 fireEvent.click(screen.getByLabelText('事件发生时间待核实'));
 fireEvent.click(screen.getByRole('button', {name:'添加动作'}));
 fireEvent.click(screen.getByRole('button', {name:'添加结果'}));
 fireEvent.click(screen.getByRole('button', {name:'添加换人组'}));
 fireEvent.click(screen.getByRole('button', {name:'添加点球主罚'}));
 const review=within(screen.getByLabelText('待核实内容'));
 for (const label of ['事件时间','A1 参与者','A1 动作结果','G1 射手','G1 助攻身份','换人 1 下场者','换人 1 上场者','点球 1 主罚者','点球 1 门将']) expect(review.getByText(label)).toBeInTheDocument();
 fireEvent.change(within(screen.getByTestId('action-card')).getByLabelText('主要结果'), {target: {value: 'completed'}});
 expect(review.queryByText('A1 动作结果')).not.toBeInTheDocument();
});

it('opens the roster drawer from the selected slot at medium widths and keeps both sides intact', async () => {
 const original=window.matchMedia;
 window.matchMedia=vi.fn().mockImplementation(query=>({matches:query.includes('641px'), media:query, addListener(){},removeListener(){},addEventListener(){},removeEventListener(){},dispatchEvent(){return true;}}));
 try {
  renderComposer();
  expect(screen.getByRole('button', {name:/打开人员库/})).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', {name:'添加换人组'}));
  fireEvent.click(screen.getByRole('button', {name:'选择下场者'}));
  const drawer=within(await screen.findByRole('dialog'));
  fireEvent.click(drawer.getByRole('button', {name:'7 莫拉塔'}));
  expect(screen.getByText('下场者：莫拉塔')).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', {name:'选择上场者'}));
  const next=within(await screen.findByRole('dialog'));
  fireEvent.click(next.getByRole('button', {name:'19 亚马尔'}));
  expect(screen.getByText('上场者：亚马尔')).toBeInTheDocument();
  expect(screen.getByText('下场者：莫拉塔')).toBeInTheDocument();
 } finally {window.matchMedia=original;}
});


it('confirms a roster-first selection and offers an explicit event choice that creates a visible draft', () => {
 const {onPublish,onPreview}=renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button', {name:'确认人员，选择事件'}));
 const events=within(screen.getByRole('region', {name:'选择事件'}));
 expect(events.getByText(/亚马尔/)).toBeVisible();
 fireEvent.click(events.getByRole('button', {name:'射门'}));
 const action=within(screen.getByTestId('action-card'));
 expect(action.getByLabelText('足球动作')).toHaveValue('shoot');
 expect(action.getByText('亚马尔', {selector:'.composer-chip'})).toBeVisible();
 const draft=within(screen.getByRole('region', {name:'当前事件草稿'}));
 expect(draft.getByText(/亚马尔.*射门/)).toBeVisible();
 expect(onPublish).not.toHaveBeenCalled();
 expect(onPreview).not.toHaveBeenCalled();
});

it('finishes slot selection with a clear confirmation and keeps the selected people visible in the draft', () => {
 renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'添加动作'}));
 fireEvent.click(screen.getByRole('button', {name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button', {name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button', {name:'7 莫拉塔'}));
 fireEvent.click(screen.getByRole('button', {name:'确认人员，返回草稿'}));
 expect(screen.getByText('尚未选择人员槽位')).toBeInTheDocument();
 const draft=within(screen.getByRole('region', {name:'当前事件草稿'}));
 expect(draft.getByText(/亚马尔.*莫拉塔.*传球/)).toBeVisible();
 expect(screen.getByTestId('action-card')).toHaveFocus();
});

it('adds a selected goal event as a pending result without silently declaring it valid', async () => {
 const {onPublish}=renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'7 莫拉塔'}));
 fireEvent.click(screen.getByRole('button', {name:'确认人员，选择事件'}));
 fireEvent.click(within(screen.getByRole('region', {name:'选择事件'})).getByRole('button', {name:'进球'}));
 const outcome=within(screen.getByTestId('outcome-card'));
 expect(outcome.getByLabelText('当前判定')).toHaveValue('pending');
 expect(outcome.getByText('射手：莫拉塔')).toBeVisible();
 expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/进球.*莫拉塔.*待判定/)).toBeVisible();
 fireEvent.click(screen.getByRole('button', {name:'暂存候选'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 expect(onPublish.mock.calls[0][0]).toMatchObject({composition:{outcomes:[{ruling:'pending',goal:{scorer:{name:'莫拉塔'}}}],actions:[]}});
});

it('shows team and unknown selection feedback and carries each confirmed choice into an event draft', () => {
 renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'整队'}));
 expect(screen.getByRole('button', {name:'整队'})).toHaveAttribute('aria-pressed', 'true');
 expect(screen.getByRole('status', {name:'人员选择提示'})).toHaveTextContent('西班牙整队');
 fireEvent.click(screen.getByRole('button', {name:'确认人员，选择事件'}));
 fireEvent.click(within(screen.getByRole('region', {name:'选择事件'})).getByRole('button', {name:'传球'}));
 expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/西班牙.*整队.*传球/)).toBeVisible();
 fireEvent.click(screen.getByRole('button', {name:'展开人员名单'}));
 fireEvent.click(screen.getByRole('button', {name:'人员待核实'}));
 expect(screen.getByRole('button', {name:'人员待核实'})).toHaveAttribute('aria-pressed', 'true');
 fireEvent.click(screen.getByRole('button', {name:'确认人员，选择事件'}));
 fireEvent.click(within(screen.getByRole('region', {name:'选择事件'})).getByRole('button', {name:'射门'}));
 expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/球员待核实.*射门/)).toBeVisible();
});

it('can collapse the roster, reopen it from a slot and collapse it after confirming people', () => {
 renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'收起人员名单'}));
 expect(screen.getByRole('button', {name:'展开人员名单'})).toBeVisible();
 expect(screen.queryByRole('button', {name:'19 亚马尔'})).not.toBeInTheDocument();
 fireEvent.click(screen.getByRole('button', {name:'添加动作'}));
 fireEvent.click(screen.getByRole('button', {name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button', {name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button', {name:'确认人员，返回草稿'}));
 expect(screen.getByRole('button', {name:'展开人员名单'})).toBeVisible();
 expect(screen.queryByRole('button', {name:'19 亚马尔'})).not.toBeInTheDocument();
 expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/亚马尔.*传球/)).toBeVisible();
});

it('can close templates after changing their target and collapses the phrase list after applying one', () => {
 renderComposer();
 fireEvent.click(screen.getByText('描述／话术模板', {selector:'summary'}));
 const templates=screen.getByText('描述／话术模板', {selector:'summary'}).closest('details')!;
 fireEvent.change(within(templates).getByLabelText('模板填入位置'), {target:{value:'description'}});
 fireEvent.click(within(templates).getByRole('button', {name:'收起话术模板'}));
 expect(templates).not.toHaveAttribute('open');
 fireEvent.click(screen.getByText('描述／话术模板', {selector:'summary'}));
 const phrase=templates.querySelector('.composer-template-list button') as HTMLButtonElement;
 const text=phrase.textContent;
 fireEvent.click(phrase);
 expect(templates).not.toHaveAttribute('open');
 expect(screen.getByLabelText('事件描述')).toHaveValue(text);
});

it('confirms people from the drawer and restores the same structured draft after a remount', async () => {
 const original=window.matchMedia;
 window.matchMedia=vi.fn().mockImplementation(query=>({matches:query.includes('641px'), media:query, addEventListener(){},removeEventListener(){}}));
 try {
  renderComposer();
  fireEvent.click(within(screen.getByRole('region', {name:'选择事件'})).getByRole('button', {name:'射门'}));
  fireEvent.click(screen.getByRole('button', {name:'选择参与者'}));
  const drawer=within(await screen.findByRole('dialog'));
  fireEvent.click(drawer.getByRole('button', {name:'19 亚马尔'}));
  fireEvent.click(drawer.getByRole('button', {name:'确认人员，返回草稿'}));
  await waitFor(()=>expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  await waitFor(()=>expect(screen.getByTestId('action-card')).toHaveFocus());
  expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/亚马尔.*射门/)).toBeVisible();
  expect(readDraft('operator','test')?.composition.actions[0]).toMatchObject({kind:'shoot',actors:[{name:'亚马尔'}]});
  cleanup();
  renderComposer();
  expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/亚马尔.*射门/)).toBeVisible();
 } finally {window.matchMedia=original;}
});

it('keeps the event chooser focused after confirming a roster-first selection from the drawer', async () => {
 const original=window.matchMedia;
 window.matchMedia=vi.fn().mockImplementation(query=>({matches:query.includes('641px'), media:query, addEventListener(){},removeEventListener(){}}));
 try {
  renderComposer();
  fireEvent.click(screen.getByRole('button',{name:/打开人员库/}));
  const drawer=within(await screen.findByRole('dialog'));
  fireEvent.click(drawer.getByRole('button',{name:'19 亚马尔'}));
  fireEvent.click(drawer.getByRole('button',{name:'确认人员，选择事件'}));
  await waitFor(()=>expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  await waitFor(()=>expect(screen.getByRole('region',{name:'选择事件'})).toHaveFocus());
 } finally {window.matchMedia=original;}
});

it('keeps both teams and a whole-team slot selection while confirming and adding another event', async () => {
 const {onPublish}=renderComposer();
 const events=within(screen.getByRole('region', {name:'选择事件'}));
 fireEvent.click(events.getByRole('button', {name:'射门'}));
 fireEvent.click(screen.getByRole('button', {name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button', {name:'19 亚马尔'}));
 fireEvent.click(screen.getByRole('button', {name:'确认人员，返回草稿'}));
 fireEvent.click(screen.getByRole('button', {name:'展开人员名单'}));
 fireEvent.click(screen.getByRole('button', {name:'德国名单'}));
 fireEvent.click(screen.getByRole('button', {name:'1 诺伊尔'}));
 fireEvent.click(screen.getByRole('button', {name:'确认人员，选择事件'}));
 fireEvent.click(events.getByRole('button', {name:'扑救'}));
 let actions=screen.getAllByTestId('action-card');
 fireEvent.click(within(actions[1]).getByRole('button', {name:'选择参与者'}));
 fireEvent.click(screen.getByRole('button', {name:'整队'}));
 expect(screen.getByRole('button', {name:'整队'})).toHaveAttribute('aria-pressed','true');
 fireEvent.click(screen.getByRole('button', {name:'确认人员，返回草稿'}));
 const draft=within(screen.getByRole('region', {name:'当前事件草稿'}));
 expect(draft.getByText(/西班牙.*亚马尔.*射门/)).toBeVisible();
 expect(draft.getByText(/德国.*诺伊尔.*整队.*扑救/)).toBeVisible();
 fireEvent.click(screen.getByRole('button', {name:'暂存候选'}));
 await waitFor(()=>expect(onPublish).toHaveBeenCalledTimes(1));
 expect(onPublish.mock.calls[0][0].composition.actions).toMatchObject([{teamId:'home',actors:[{name:'亚马尔'}]},{teamId:'away',actors:[{name:'诺伊尔'},{kind:'team'}]}]);
});

it('disables whole-team selection for individual roles while unknown players can be confirmed', () => {
 renderComposer();
 fireEvent.click(screen.getByRole('button', {name:'添加换人组'}));
 fireEvent.click(screen.getByRole('button', {name:'选择下场者'}));
 expect(screen.getByRole('button', {name:'整队'})).toBeDisabled();
 fireEvent.click(screen.getByRole('button', {name:'人员待核实'}));
 expect(screen.getByRole('button', {name:'人员待核实'})).toHaveAttribute('aria-pressed','true');
 expect(screen.getByRole('status', {name:'人员选择提示'})).toHaveTextContent('待核实');
 fireEvent.click(screen.getByRole('button', {name:'确认人员，返回草稿'}));
 expect(within(screen.getByRole('region', {name:'当前事件草稿'})).getByText(/换人.*球员待核实下场/)).toBeVisible();
});
