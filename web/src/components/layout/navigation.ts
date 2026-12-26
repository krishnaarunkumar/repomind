import { Building2, FolderGit2, GitCompareArrows, Network, Search, Zap, type LucideIcon } from 'lucide-react';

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
  { label: 'City', icon: Building2, segment: 'city', to: (id) => `/repo/${id}/city` },
  { label: 'Symbols', icon: Search, segment: 'symbols', to: (id) => `/repo/${id}/symbols` },
  { label: 'Graph', icon: Network, segment: 'graph', to: (id) => `/repo/${id}/graph` },
  { label: 'Impact', icon: Zap, segment: 'impact', to: (id) => `/repo/${id}/impact` },
  { label: 'Changes', icon: GitCompareArrows, segment: 'changes', to: (id) => `/repo/${id}/changes` },
];
