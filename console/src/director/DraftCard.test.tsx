import { useState } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { ConfigProvider } from 'antd';
import DraftCard from './DraftCard';
import { createDraft } from './event-model';
import { formFromDraft, type DraftFormState } from './draft-form';

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  window.matchMedia = vi.fn().mockImplementation(() => ({
    matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
  }));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function DraftEditor({ eventType = null }: { eventType?: string | null }) {
  const [draft] = useState(() => createDraft({ eventType }));
  const [form, setForm] = useState(() => formFromDraft(draft));
  const updateForm = (patch: Partial<DraftFormState>) => setForm((current) => ({ ...current, ...patch }));
  return (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <DraftCard
        draft={draft}
        form={form}
        onFormChange={updateForm}
        onSelectEvent={() => {}}
        homeTeam="西班牙"
        awayTeam="德国"
        confirmedScore={{ home: 1, away: 0 }}
        correctingId=""
        busy={false}
        onSubmit={() => {}}
        onClear={() => {}}
      />
    </ConfigProvider>
  );
}

it('removes the missing-description warning immediately while retaining an unselected-event warning', () => {
  render(<DraftEditor />);
  expect(screen.getByTestId('draft-errors')).toHaveTextContent('请填写事件描述');
  fireEvent.change(screen.getByRole('textbox', { name: '事件描述' }), { target: { value: '德国队在中场组织进攻。' } });
  expect(screen.getByRole('textbox', { name: '事件描述' })).toHaveValue('德国队在中场组织进攻。');
  expect(screen.getByTestId('draft-errors')).toHaveTextContent('请选择比赛行为');
  expect(screen.getByTestId('draft-errors')).not.toHaveTextContent('请填写事件描述');
  fireEvent.change(screen.getByRole('textbox', { name: '事件描述' }), { target: { value: '   ' } });
  expect(screen.getByTestId('draft-errors')).toHaveTextContent('请填写事件描述');
});

it('validates a typed or template description without waiting for submission', () => {
  render(<DraftEditor eventType="operator_note" />);
  fireEvent.change(screen.getByRole('textbox', { name: '事件描述' }), { target: { value: '双方重新组织进攻。' } });
  expect(screen.queryByTestId('draft-errors')).not.toBeInTheDocument();
  expect(screen.getByText('草稿就绪，可发送')).toBeInTheDocument();
  fireEvent.change(screen.getByRole('textbox', { name: '事件描述' }), { target: { value: '' } });
  expect(screen.getByTestId('draft-errors')).toHaveTextContent('请填写事件描述');
  fireEvent.click(screen.getByRole('button', { name: '场上节奏变慢，双方都在重新组织。' }));
  expect(screen.queryByTestId('draft-errors')).not.toBeInTheDocument();
  expect(screen.getByRole('textbox', { name: '事件描述' })).toHaveValue('场上节奏变慢，双方都在重新组织。');
});
