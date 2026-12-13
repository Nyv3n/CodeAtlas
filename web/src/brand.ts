// CodeAtlas's name and logo: a globe with its equator and one meridian, in the kit's icon style
// (24 x 24, outline). The shell, the sign-in card and the favicon draw the same entry.
import type { IconEntry } from '@webmcp-kit/ui';

export const productName = 'CodeAtlas';

export const lead = 'Search the source of your team’s libraries before writing code, for you and your agents.';

export const logo: IconEntry = [
  ['circle', { cx: '12', cy: '12', r: '9' }],
  ['path', { d: 'M3 12h18' }],
  ['path', { d: 'M12 3a14 14 0 0 1 0 18a14 14 0 0 1 0-18' }],
];
