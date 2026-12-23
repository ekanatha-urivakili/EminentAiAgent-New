import { expect, it } from 'vitest';
import samples from './samples.json';
import type { AgentDef, Conversation, FileRef, Health, Inbox, JobResult, JobRun, Jobs, Logs, Mfa, ModelList, Note, Plugin, Project, SearchHit, Shared, Skill, SpaceFile, Started, Thread, Usage, User, Workspace } from './types';

// The check is the type: tsc refuses this when a reply of the gateway does not fit types.ts.
const replies: {
  me: User; conversations: { conversations: Conversation[] }; conversation: { conversation: Conversation }; thread: Thread;
  started: Started; file: FileRef; models: ModelList; skills: { skills: Skill[] }; agents: { agents: AgentDef[] };
  search: { results: SearchHit[] }; notifications: { notifications: Note[]; unread: number }; share: { shared: boolean };
  workspace: Workspace; spaceFiles: { files: SpaceFile[] };
  projects: { projects: Project[] }; plugins: { plugins: Plugin[] }; temporaryFile: { name: string; text: string };
  jobs: Jobs; jobRun: { run: JobRun; results: JobResult[] }; inbox: Inbox; logs: Logs; usage: { usage: Usage }; mfa: Mfa; shared: Shared; health: Health;
} = samples;

it('has a sample with the parts that are often missing', () => {
  const reply = replies.thread.messages.at(-1)!;
  expect(reply.siblings).toHaveLength(2);
  expect(reply.feedback).toBe(1);
  expect(reply.thinking).toBeTruthy();
  expect(replies.thread.messages[0]!.files).toHaveLength(1);
  expect(replies.plugins.plugins.some((p) => p.config.slug === 'buffer')).toBe(true);
  expect(replies.agents.agents.length).toBeGreaterThanOrEqual(12);
  expect(replies.jobs.cv?.name).toBe('cv.txt');
  expect(replies.jobRun.results).toHaveLength(1);
  expect(replies.mfa.passkeys).toHaveLength(1);
  expect(JSON.stringify(replies.jobs)).not.toContain('"key"');
});
