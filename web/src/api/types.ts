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

/** text is there only in a temporary chat, which keeps its documents in the page. */
export interface FileRef { id: string; name: string; text?: string }

export interface Message {
  id: string; role: string; content: string; thinking?: string; model?: string; status: string;
  feedback?: number; output_tokens?: number; total_ms?: number; created_at: string;
  siblings?: string[]; files?: FileRef[];
}

export interface Thread { messages: Message[]; revision: number; generation_id?: string }

export interface Started { id: string; events_url: string; user_message_id: string; revision: number; title?: string }

export interface ModelList {
  default: string; models: string[]; installed: { name: string; capabilities?: string[]; provider?: string }[];
  voice: boolean; // recordings can be turned into text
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

export interface SpaceFile { id: string; name: string; kind: string; media_type: string; bytes: number; project_id?: string; created_at: string }

/** A group of chats. Its instructions are sent with every message of them. */
export interface Project { id: string; name: string; description: string; instructions: string }

/** An entry of Dot. The app writes some itself: resource_type is then jobs or agent_run. */
export interface Note { id: string; title: string; body: string; kind: string; resource_type?: string; read_at: string | null; created_at: string }

export interface Plugin { id: string; name: string; transport: string; config: { slug?: string; description?: string; endpoint?: string }; enabled: boolean; policy_profile: string; connected: boolean }

/** count: how often the same thing happened. detail is empty unless the person is the admin. */
export interface LogEntry { time: string; level: string; event: string; detail?: string; count: number }
export interface Activity { time: string; action: string; agent?: string; decision?: string }
export interface Logs { admin: boolean; since?: string; app: LogEntry[]; activity: Activity[] }
export interface Usage {
  conversations: number; archived_chats: number; messages: number; output_tokens: number; projects: number; space_files: number;
  attachment_files: number; uploads: number; storage_bytes: number; enabled_plugins: number;
}
export interface Health { status: string; ollama: string; model_service: string; postgres: string; redis: string; default_model: string }

export interface Passkey { id: string; name: string; created_at: string; last_used_at: string | null }
export interface Mfa { totp: boolean; totp_available: boolean; recovery_left: number; passkeys: Passkey[] }

export interface JobSearch {
  titles: string[]; skills: string[]; excluded: string[]; location: string; radius_miles: number; posted_within_days: number;
  employment_types: string[]; work_modes: string[]; min_salary: number; min_day_rate: number; min_contract_months: number;
}
export interface JobSchedule { enabled: boolean; time: string; time_zone: string }
/** day: the date of a planned search, or null for one that the person started. fresh: recommended for the first time. */
export interface JobRun {
  id: string; day: string | null; status: string; sources: { source: string; status: string; found: number; note?: string }[]; rejected: Record<string, number>;
  matched: number; recommended: number; fresh: number; mail: string; started_at: string; finished_at: string | null;
}
export interface Jobs {
  search: JobSearch; schedule: JobSchedule; mail_digest: boolean; can_mail: boolean; has_key: boolean; can_keep_key: boolean;
  cv: { id: string; name: string } | null; next_run: string | null; runs: JobRun[];
}
export interface JobResult {
  id: string; state: string; is_new: boolean; score: number; recommended: boolean; reasons: string[]; risks: string[];
  posting: {
    source: string; title: string; company: string; location: string; url?: string; employment_type?: string; work_mode?: string;
    salary_min?: number; salary_max?: number; day_rate_min?: number; day_rate_max?: number; posted?: string; description?: string;
  };
}

/** A mail that the local mail server received. The list never has its text. */
export interface Mail { id: string; from: string; subject: string; date: string }
export interface Inbox { available: boolean; address: string; mails: Mail[] }

/** A frozen copy of a chat that anyone with the link can read. */
export interface Shared { title: string; created_at: string; messages: { role: string; content: string; files?: string[]; created_at: string }[] }

/** A social channel in Buffer. */
export interface Channel { id: string; name: string; service: string; usable: boolean }

/** What did not fit into the context of the model. */
export interface Fit {
  excerpts?: { name: string; pages?: number[] }[]; unread_files?: string[];
  dropped_messages?: number; recalled_messages?: number; shortened_messages?: number;
}
