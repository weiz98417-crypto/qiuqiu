import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import MatchControlBar from './MatchControlBar';
import { api } from '../../api/client';
vi.mock('../../api/client', () => ({ api: vi.fn().mockResolvedValue({ operations: [] }) }));
afterEach(cleanup);
const paused = { period: 'first_half', elapsedSeconds: 48*60+10, running:false,version:7,minimumStoppageSeconds:120 };
it('keeps a selected phase local until its named apply action and preserves the draft controls', async()=>{
 const onCommand=vi.fn().mockResolvedValue(undefined);
 render(<MatchControlBar clock={paused} score={{home:1,away:0}} homeTeam="西班牙" awayTeam="德国" onCommand={onCommand} onScore={vi.fn()}/>);
 expect(screen.getByText('45+03:10')).toBeInTheDocument();
 expect(screen.getByText(/实际补时 03:10/)).toBeInTheDocument();
 expect(screen.getByText(/已宣布最低补时 2 分钟/)).toBeInTheDocument();
 fireEvent.change(screen.getByLabelText('目标比赛阶段'),{target:{value:'second_half'}});
 expect(onCommand).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button',{name:'开始下半场'}));
 await waitFor(()=>expect(onCommand).toHaveBeenCalledTimes(1));
 expect(onCommand.mock.calls[0][0]).toMatchObject({action:'apply_stage',period:'second_half',expectedVersion:7});
});
it('keeps rest and shootout clocks stopped and renders attributed history as readable text',()=>{
 render(<MatchControlBar clock={{...paused,period:'shootout',lastOperation:{version:7,action:'apply_stage',operatorId:'director',reason:'裁判确认进入点球大战',source:'operator',beforePeriod:'second_half',afterPeriod:'shootout',beforeSeconds:5710,afterSeconds:5710,at:'2026-10-16T12:00:00Z'}}} score={{home:1,away:1}} shootoutScore={{home:2,away:1}} homeTeam="西班牙" awayTeam="德国" onCommand={vi.fn()} onScore={vi.fn()}/>);
 expect(screen.getByRole('button',{name:'开始'})).toBeDisabled();
 expect(screen.getByRole('button',{name:'继续计时'})).toBeDisabled();
 expect(screen.getByText(/主罚推进/)).toBeInTheDocument();
 expect(screen.getByText(/director/)).toHaveTextContent('裁判确认进入点球大战');
 expect(screen.queryByText(/\{"action"/)).not.toBeInTheDocument();
});
it('loads the durable attributed history when the director page is reopened',async()=>{
 vi.mocked(api).mockResolvedValueOnce({operations:[{version:2,action:'set',operatorId:'运营员甲',reference:'官方比赛钟',reason:'中途接入对时',beforePeriod:'second_half',afterPeriod:'second_half',beforeSeconds:3600,afterSeconds:3660,at:'2026-10-16T12:00:00Z'}]});
 render(<MatchControlBar matchId="test" clock={paused} score={{home:1,away:0}} homeTeam="西班牙" awayTeam="德国" onCommand={vi.fn()} onScore={vi.fn()}/>);
 await waitFor(()=>expect(screen.getByText(/运营员甲/)).toHaveTextContent('官方比赛钟；中途接入对时'));
 expect(api).toHaveBeenCalledWith('/api/matches/test/clock/history',expect.objectContaining({signal:expect.any(AbortSignal)}));
});


it('reveals time calibration and stoppage controls without changing the authoritative clock before submit', async () => {
 const onCommand=vi.fn().mockResolvedValue(undefined);
 render(<MatchControlBar clock={paused} score={{home:1,away:0}} homeTeam="西班牙" awayTeam="德国" onCommand={onCommand} onScore={vi.fn()}/>);
 expect(screen.queryByLabelText('校准主时钟')).not.toBeInTheDocument();
 fireEvent.click(screen.getByRole('button', {name:'校准时间'}));
 fireEvent.change(screen.getByLabelText('校准主时钟'), {target:{value:'49:05'}});
 expect(screen.getByRole('button', {name:'应用校时'})).toBeDisabled();
 fireEvent.change(screen.getByLabelText('控制或校准原因'), {target:{value:'核对官方时间'}});
 expect(onCommand).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button', {name:'应用校时'}));
 await waitFor(()=>expect(onCommand).toHaveBeenCalledTimes(1));
 expect(onCommand.mock.calls[0][0]).toMatchObject({action:'set', elapsedSeconds:2945, expectedVersion:7, reason:'核对官方时间'});
 fireEvent.click(screen.getByRole('button', {name:'设置本阶段最低补时'}));
 fireEvent.change(screen.getByLabelText('最低补时分钟'), {target:{value:'4'}});
 fireEvent.click(screen.getByRole('button', {name:'宣布最低补时'}));
 await waitFor(()=>expect(onCommand).toHaveBeenCalledTimes(2));
 expect(onCommand.mock.calls[1][0]).toMatchObject({action:'announce_stoppage',minimumStoppageSeconds:240});
});
