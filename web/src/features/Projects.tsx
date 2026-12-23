import { useMemo, useState, type FormEvent } from 'react';
import { messageOf } from '../api/client';
import type { Conversation, Project } from '../api/types';
import { MenuButton, Modal } from '../shell/Dialogs';
import { Icon } from '../shell/Icon';
import { app, changeConv, deleteProject, navigate, saveProject, toast, type ProjectForm } from '../state/app';
import { useStore } from '../state/store';
import { Row } from './ChatList';
import { Documents } from './Space';

export const projectMenu = (p: Project) => [
  { label: 'New chat', icon: 'compose' as const, run: () => navigate(`/app/p/${p.id}/new`) },
  { label: 'Edit', icon: 'pencil' as const, run: () => app.set({ projectForm: { project: p } }) },
  { label: 'Delete', icon: 'trash' as const, danger: true, run: () => deleteProject(p) },
];

export function ProjectPage({ id }: { id: string }) {
  const projects = useStore(app, (s) => s.projects);
  const convs = useStore(app, (s) => s.convs);
  const chats = useMemo(() => (convs ?? []).filter((c) => c.project_id === id), [convs, id]);
  const project = projects?.find((p) => p.id === id);
  if (!project) {
    return <div className="page" data-scroller="1">{projects ? <div className="notice" role="alert"><p>This project no longer exists.</p><button className="btn" type="button" onClick={() => navigate('/app/', true)}>Back to chats</button></div>
      : <span className="spinner" role="img" aria-label="Loading" />}</div>;
  }
  return (
    <div className="page page-wide" data-scroller="1">
      <button className="link-btn back-link only-narrow" type="button" onClick={() => navigate('/app/')}><Icon name="arrow-left" size="sm" />Chats</button>
      <div className="page-head-row">
        <div className="cell-main"><h1>{project.name}</h1>{project.description && <p className="muted">{project.description}</p>}</div>
        <MenuButton label={'Options for ' + project.name} items={projectMenu(project)} />
      </div>
      <div className="group">
        <button className="cell" type="button" onClick={() => app.set({ projectForm: { project } })}><Icon name="bulb" />
          <span className="cell-main"><b>Instructions</b><small className="lines">{project.instructions || 'None yet. Say what the model should know or do in every chat of this project.'}</small></span><Icon name="pencil" size="sm" /></button>
      </div>
      <section aria-label="Chats of the project">
        <div className="page-head-row"><h2>Chats</h2><button className="btn sm primary" type="button" onClick={() => navigate(`/app/p/${id}/new`)}><Icon name="plus" size="sm" />New chat</button></div>
        {chats.length ? <ul className="conv-list">{chats.map((c) => <Row key={c.id} conv={c} />)}</ul>
          : <div className="card"><p className="muted">No chats yet. Start one here, or choose “Move to project” in the options of a chat.</p></div>}
      </section>
      <Documents project={id} />
    </div>
  );
}

export function ProjectDialog({ form }: { form: ProjectForm }) {
  const { project, done } = form;
  const [name, setName] = useState(project?.name ?? '');
  const [description, setDescription] = useState(project?.description ?? '');
  const [instructions, setInstructions] = useState(project?.instructions ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const close = () => app.set({ projectForm: null });
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !name.trim()) return;
    setBusy(true);
    try {
      const saved = await saveProject({ name: name.trim(), description: description.trim(), instructions: instructions.trim() }, project);
      close();
      if (done) done(saved); else if (!project) navigate('/app/p/' + saved.id);
    } catch (err) { setError(messageOf(err)); setBusy(false); }
  };
  const title = project ? 'Edit project' : 'New project';
  return (
    <Modal title={title} onClose={close}>
      <form className="dlg" onSubmit={submit}>
        <h2>{title}</h2>
        <label className="field">Name<input className="input" value={name} onChange={(e) => setName(e.target.value)} maxLength={80} required autoFocus /></label>
        <label className="field">Description<input className="input" value={description} onChange={(e) => setDescription(e.target.value)} maxLength={400} placeholder="Optional" /></label>
        <label className="field">Instructions<textarea className="input area" rows={5} value={instructions} onChange={(e) => setInstructions(e.target.value)} maxLength={3000} placeholder="Optional. For example: Answer in British English and use metric units." /></label>
        <p className="muted small">The model gets the instructions with every message in this project, after your own. Long ones leave less room for the chat.</p>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="dlg-foot"><button className="btn" type="button" onClick={close}>Cancel</button><button className="btn primary" type="submit" disabled={busy || !name.trim()}>Save</button></div>
      </form>
    </Modal>
  );
}

export function MoveDialog({ conv }: { conv: Conversation }) {
  const projects = useStore(app, (s) => s.projects) ?? [];
  const close = () => app.set({ moving: null });
  const move = async (to: string, name = '') => {
    close();
    if (to !== (conv.project_id ?? '') && await changeConv(conv, { project_id: to })) toast(to ? `Moved to ${name}` : 'Taken out of the project');
  };
  const choice = (id: string, name: string) => (
    <button key={id} type="button" aria-current={id === (conv.project_id ?? '') ? 'true' : undefined} onClick={() => void move(id, name)}>
      <Icon name={id ? 'folder' : 'x'} /><span className="grow">{name}</span>{id === (conv.project_id ?? '') && <Icon name="check" size="sm" />}</button>
  );
  return (
    <Modal title="Move to project" onClose={close} className="sheet">
      {choice('', 'No project')}
      {projects.map((p) => choice(p.id, p.name))}
      <button type="button" onClick={() => { close(); app.set({ projectForm: { done: (p) => void move(p.id, p.name) } }); }}><Icon name="plus" />New project</button>
      <button type="button" className="cancel" onClick={close}>Cancel</button>
    </Modal>
  );
}
