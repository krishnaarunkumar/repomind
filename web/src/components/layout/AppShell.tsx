import { cn } from 'cn';
import { useState } from 'react';
import { Outlet, useLocation } from 'react-router-dom';
import { useApp } from '@/AppContext';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { ErrorNotice } from '@/components/legacy';
import { CommandPalette } from './CommandPalette';
import { TopBar } from './TopBar';

export function AppShell() {
  const { reposError, refreshRepos } = useApp();
  const { pathname } = useLocation();
  const [paletteOpen, setPaletteOpen] = useState(false);
  // The city and the repository list draw their own sky to the edges.
  const wide = pathname === '/' || pathname.endsWith('/city');
  return (
    <div className="flex min-h-dvh flex-col">
      <a href="#main" className="sr-only z-50 rounded-md bg-primary px-3 py-2 text-sm text-white focus:not-sr-only focus:fixed focus:top-2 focus:left-2">
        Skip to content
      </a>
      <TopBar onOpenPalette={() => setPaletteOpen(true)} />
      <main id="main" tabIndex={-1} className={cn('flex-1 outline-none', !wide && 'px-4 py-8 sm:px-7')}>
        {reposError && <ErrorNotice message={reposError} onRetry={() => void refreshRepos()} />}
        <ErrorBoundary key={pathname}>
          <Outlet />
        </ErrorBoundary>
      </main>
      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
  );
}
