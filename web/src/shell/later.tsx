import { Component, lazy, Suspense, type ComponentType, type ReactNode } from 'react';

/** A page that is loaded when it is first opened. After an update, an open app may ask for a file that is gone. */
export function later<P extends object>(load: () => Promise<ComponentType<P>>): ComponentType<P> {
  const Page = lazy(async () => ({ default: await load() }));
  return function Later(props: P) {
    return <Missing><Suspense fallback={<div className="page" aria-busy="true"><p className="muted">Loading…</p></div>}><Page {...props} /></Suspense></Missing>;
  };
}

class Missing extends Component<{ children: ReactNode }, { failed: boolean }> {
  override state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  override render() {
    if (!this.state.failed) return this.props.children;
    return <div className="page"><div className="card stack"><p>This page could not be loaded. The app may have been updated since you opened it.</p><div><button className="btn primary" type="button" onClick={() => location.reload()}>Reload</button></div></div></div>;
  }
}
