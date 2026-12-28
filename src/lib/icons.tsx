import type { LucideIcon } from 'lucide-react';
import {
  Library,
  Radar,
  Download,
  Tv,
  Music,
  Clapperboard,
  Settings,
  LayoutGrid,
  Server,
  Boxes,
  Globe,
  Wrench,
  FileText,
  Image,
  ListVideo,
  Users,
  Gauge,
  Database,
  Puzzle,
  ScrollText,
  Radio,
  LifeBuoy,
  Mail,
  DatabaseBackup,
  HardDrive,
  Bell,
  Workflow,
} from 'lucide-react';
import { CGlyph, TGlyph, MGlyph, ZGlyph } from '../glyphs';

// A curated icon palette (kept explicit so the bundle stays lean — a dynamic
// `lucide[name]` lookup would pull the entire icon set in). `glyph:x` names map
// to the >x brand marks; everything else is a lucide name (kebab or lower case).
const GLYPHS: Record<string, LucideIcon> = { c: CGlyph, t: TGlyph, m: MGlyph, z: ZGlyph };

const MAP: Record<string, LucideIcon> = {
  library: Library,
  workflow: Workflow,
  radar: Radar,
  download: Download,
  tv: Tv,
  music: Music,
  clapperboard: Clapperboard,
  settings: Settings,
  'layout-grid': LayoutGrid,
  server: Server,
  boxes: Boxes,
  globe: Globe,
  wrench: Wrench,
  'file-text': FileText,
  image: Image,
  'list-video': ListVideo,
  users: Users,
  gauge: Gauge,
  database: Database,
  puzzle: Puzzle, // the default icon for installed addons
};

// The icons of the settings space's tiles the server answers (H.C4), which
// the registry console's picker doesn't offer.
const SERVED: Record<string, LucideIcon> = { mail: Mail, bell: Bell, 'database-backup': DatabaseBackup, 'hard-drive': HardDrive, 'scroll-text': ScrollText, radio: Radio, 'life-buoy': LifeBuoy };

// resolveIcon turns a stored icon name into a renderable icon component. Any
// name the portal doesn't know, or none, is the puzzle, the icon of an
// installed addon, as in the apps (chapter 19.3.1).
export function resolveIcon(name: string | undefined): LucideIcon {
  if (!name) return Puzzle;
  if (name.startsWith('glyph:')) return own(GLYPHS, name.slice(6)) ?? Puzzle;
  return own(MAP, name) ?? own(SERVED, name) ?? Puzzle;
}

// own is a table's own entry: a name such as toString is no icon's.
function own(table: Record<string, LucideIcon>, name: string): LucideIcon | undefined {
  return Object.hasOwn(table, name) ? table[name] : undefined;
}

// ICON_CHOICES is the palette offered in the settings console icon picker.
export const ICON_CHOICES: string[] = [
  'glyph:c',
  'glyph:t',
  'glyph:m',
  'glyph:z',
  ...Object.keys(MAP),
];
