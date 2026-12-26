import { FolderGit2, Network, Search, Zap, type LucideIcon } from 'lucide-react';

export interface NavItem {
  label: string;
  icon: LucideIcon;
  /** Pages inside a repository are built from its ID. */
  to: (repoId: number) => string;
  segment: string;
}

export const repositoriesItem = { label: 'Repositories', icon: FolderGit2, to: '/' };

/** Only pages that work are listed. Later milestones add theirs here. */
export const repositoryItems: NavItem[] = [
  { label: 'Symbols & search', icon: Search, segment: 'symbols', to: (id) => `/repo/${id}/symbols` },
  { label: 'Dependency graph', icon: Network, segment: 'graph', to: (id) => `/repo/${id}/graph` },
  { label: 'Impact analysis', icon: Zap, segment: 'impact', to: (id) => `/repo/${id}/impact` },
];
