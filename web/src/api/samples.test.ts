import { expect, it } from 'vitest';
import samples from './samples.json';
import type { AgentDef, Conversation, FileRef, ModelList, SearchHit, Skill, SpaceFile, Started, Thread, User, Workspace } from './types';

// The check is the type: tsc refuses this when a reply of the gateway does not fit types.ts.
const replies: {
  me: User; conversations: { conversations: Conversation[] }; conversation: { conversation: Conversation }; thread: Thread;
  started: Started; file: FileRef; models: ModelList; skills: { skills: Skill[] }; agents: { agents: AgentDef[] };
  search: { results: SearchHit[] }; notifications: { unread: number }; share: { shared: boolean };
  workspace: Workspace; spaceFiles: { files: SpaceFile[] };
} = samples;

it('has a sample with the parts that are often missing', () => {
  const reply = replies.thread.messages.at(-1)!;
  expect(reply.siblings).toHaveLength(2);
  expect(reply.feedback).toBe(1);
  expect(reply.thinking).toBeTruthy();
  expect(replies.thread.messages[0]!.files).toHaveLength(1);
  expect(replies.agents.agents.length).toBeGreaterThanOrEqual(12);
});
