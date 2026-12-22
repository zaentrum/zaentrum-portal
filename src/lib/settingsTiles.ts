// The settings space's own tiles, which the portal draws itself until the
// server's answer holds them (H.C4): they open the consoles inside the shell.
// Their words are the specification's (H.C7): a name as the tile shows it, in
// lowercase, which the top bar writes for the open console too (topBar.ts),
// and a description in sentence case. None has a badge or a status square
// (H.C9): only the people the space is for see it, and the portal checks no
// console's state. The home page draws them, and the search finds them.
import type { LucideIcon } from 'lucide-react';
import { Bell, Boxes, Database, DatabaseBackup, HardDrive, LifeBuoy, Mail, Radio, ScrollText, Settings, Users } from 'lucide-react';

export interface OwnTile {
  key: string;
  title: string;
  description: string;
  icon: LucideIcon;
  // route: the console's, inside the shell.
  route: string;
}

export const SETTINGS_TILES: readonly OwnTile[] = [
  { key: 'registry', title: 'registry', description: 'Apps, spaces, tiles and addons', icon: Settings, route: '/settings' },
  { key: 'people', title: 'people', description: 'Accounts, invites and rating caps', icon: Users, route: '/people' },
  { key: 'operator', title: 'operator', description: 'Instances, scaling and updates', icon: Boxes, route: '/operator' },
  { key: 'mail', title: 'mail', description: 'Mail server, and what is sent', icon: Mail, route: '/mail' },
  { key: 'alerts', title: 'alerts', description: 'What is watched, and what is wrong', icon: Bell, route: '/alerts' },
  { key: 'backups', title: 'backups', description: 'Backups of the databases, and restoring', icon: DatabaseBackup, route: '/backups' },
  { key: 'storage', title: 'storage', description: 'Volumes, and what takes the room', icon: HardDrive, route: '/storage' },
  { key: 'logs', title: 'logs', description: "Every container's logs, redacted", icon: ScrollText, route: '/logs' },
  { key: 'events', title: 'events', description: 'The event bus and a live tail', icon: Radio, route: '/events' },
  { key: 'database', title: 'database', description: 'Chosen tables, read-only', icon: Database, route: '/database' },
  { key: 'export', title: 'export', description: 'A support bundle, redacted', icon: LifeBuoy, route: '/export' },
];
