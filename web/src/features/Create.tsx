import { useEffect } from 'react';
import { Icon, type IconName } from '../shell/Icon';
import { app, refreshModels } from '../state/app';
import { startWith } from '../state/chat';
import { useStore } from '../state/store';

const WAYS: { label: string; hint: string; icon: IconName; prompt: string; needs: 'images' | 'video' }[] = [
  { label: 'Picture', hint: 'Describe it, or attach a photo and say what to change', icon: 'image', prompt: '/generate-image ', needs: 'images' },
  { label: 'In the style of', hint: 'Attach up to 4 examples and say what to draw', icon: 'spark', prompt: '/style-images ', needs: 'images' },
  { label: 'Remix a set', hint: 'From pictures or a link, in another theme', icon: 'grid', prompt: '/remix-images ', needs: 'images' },
  { label: 'GIF', hint: 'Up to three loops of about 2 seconds', icon: 'refresh', prompt: '/generate-gifs ', needs: 'video' },
  { label: 'Video', hint: 'A 5 second portrait clip', icon: 'arrow-up', prompt: '/generate-video ', needs: 'video' },
];

export function Create() {
  const models = useStore(app, (s) => s.models);
  useEffect(() => { void refreshModels(); }, []); // the engine may have been set up since the app opened
  return (
    <div className="page" data-scroller="1">
      <h1>Create</h1>
      <p className="muted">Pictures, GIFs and videos, made on your Mac in a chat.</p>
      <div className="group">
        {WAYS.map((w) => (
          <button key={w.label} className="cell" type="button" onClick={() => void startWith(w.prompt)}>
            <Icon name={w.icon} /><span className="cell-main"><b>{w.label}</b><small>{models && !models[w.needs] ? `Not set up yet: run bash host/engines.sh${w.needs === 'video' ? ' video' : ''} on your Mac` : w.hint}</small></span><Icon name="chevron-r" size="sm" />
          </button>
        ))}
        <a className="cell" href="/carousel"><Icon name="copy" /><span className="cell-main"><b>Carousel Studio</b><small>Slides for Instagram</small></span><Icon name="chevron-r" size="sm" /></a>
      </div>
    </div>
  );
}
