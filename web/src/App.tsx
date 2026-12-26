import { lazy, Suspense } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { AppProvider } from './AppContext';
import { AppShell } from './components/layout/AppShell';
import { EmptyState, Spinner } from './components/legacy';
import { ChangesPage } from './pages/ChangesPage';
import { ContextPage } from './pages/ContextPage';
import { CityPage } from './pages/CityPage';
import { ImpactPage } from './pages/ImpactPage';
import { RepositoriesPage } from './pages/RepositoriesPage';
import { SymbolsPage } from './pages/SymbolsPage';

// The graph library is most of the bundle, so it loads with its page.
const GraphPage = lazy(() => import('./pages/GraphPage').then((m) => ({ default: m.GraphPage })));

function NotFoundPage() {
  return (
    <div className="page narrow-page">
      <EmptyState title="Page not found" icon="info">
        <p>There is nothing at this address.</p>
      </EmptyState>
    </div>
  );
}

export default function App() {
  return (
    <BrowserRouter>
      <AppProvider>
        <Routes>
          <Route element={<AppShell />}>
            <Route path="/" element={<RepositoriesPage />} />
            <Route path="/repo/:repoId" element={<Navigate to="city" replace />} />
            <Route path="/repo/:repoId/city" element={<CityPage />} />
            <Route path="/repo/:repoId/symbols" element={<SymbolsPage />} />
            <Route path="/repo/:repoId/graph" element={<Suspense fallback={<Spinner label="Loading graph…" />}><GraphPage /></Suspense>} />
            <Route path="/repo/:repoId/impact" element={<ImpactPage />} />
            <Route path="/repo/:repoId/changes" element={<ChangesPage />} />
            <Route path="/repo/:repoId/context" element={<ContextPage />} />
            <Route path="*" element={<NotFoundPage />} />
          </Route>
        </Routes>
      </AppProvider>
    </BrowserRouter>
  );
}
