// The replies of the gateway that this app reads. samples.json holds one real reply of each kind:
// a Go test compares it with the gateway, and samples.test.ts compares it with these types.

export interface User { id: string; email: string; is_admin: boolean; created_at: string }

export interface SecondStep {
  ticket: string; totp: boolean; recovery: boolean; passkey: boolean; passkey_usable: boolean;
  challenge: string; rp_id: string; credential_ids: string[];
}
export interface PasskeyOptions { ticket: string; challenge: string; rp_id: string; credential_ids?: string[] }

export interface Conversation {
  id: string; title: string; archived: boolean; active_branch_id?: string; project_id?: string;
  created_at: string; updated_at: string; pinned_at: string | null; generating: boolean;
}

export interface FileRef { id: string; name: string }

export interface Message {
  id: string; role: string; content: string; thinking?: string; model?: string; status: string;
  feedback?: number; output_tokens?: number; total_ms?: number; created_at: string;
  siblings?: string[]; files?: FileRef[];
}

export interface Thread { messages: Message[]; revision: number; generation_id?: string }

export interface Started { id: string; events_url: string; user_message_id: string; revision: number; title?: string }

export interface ModelList {
  default: string; models: string[]; installed: { name: string; capabilities?: string[]; provider?: string }[];
  images: boolean; video: boolean; image_models: { id: string; name: string; hint: string; edits: boolean }[];
  photo_edit: { match: string; except: string }; style_match: string; // which plain messages are about a picture
}

export interface Skill { id: string; name: string; hint: string; input: string }

export interface SearchHit { id: string; conversation_id: string; content: string }

export interface AgentDef {
  id: string; name: string; description: string; tools: string[]; step_budget: number;
}

export interface AgentStep {
  id: string; seq: number; tool: string; args: unknown; action_digest: string; decision: string; result?: string;
}

export interface PendingApproval {
  step_id: string; tool: string; args: Record<string, unknown>; action_digest: string; reason: string;
  taint_forced: boolean; expires_at: string;
}

export interface AgentRun {
  id: string; agent: string; model: string; folder?: string; goal: string; created_at: string;
  state: 'thinking' | 'awaiting_approval' | 'executing' | 'done' | 'halted';
  tainted: boolean; final_answer?: string; halt_reason?: string;
  pending_approval?: PendingApproval; steps: AgentStep[];
}

/** What agents may do in a folder: read it, or also propose changes that a person approves. */
export type FolderAccess = 'read' | 'write';
export interface Folder { id: string; path: string; name: string; access: string; created_at: string }
export interface Workspace {
  status: string; // ready, offline (the runner does not answer) or off (a server without project folders)
  detail: string; root: string; can_manage: boolean; folders: Folder[];
}
export interface FolderList { path: string; folders: string[]; truncated: boolean }

export interface SpaceFile { id: string; name: string; media_type: string; bytes: number; created_at: string }

/** What did not fit into the context of the model. */
export interface Fit {
  excerpts?: { name: string; pages?: number[] }[]; unread_files?: string[];
  dropped_messages?: number; recalled_messages?: number; shortened_messages?: number;
}
