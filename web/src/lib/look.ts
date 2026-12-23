import { setPrefs } from '../state/app';

export const MODES = [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']] as const;
/** A preset and own colors would hide the mode, so they go when it is chosen. */
export const chooseMode = (mode: string) => setPrefs({ color_mode: mode, theme: 'default', bg_color: '', fg_color: '' });
