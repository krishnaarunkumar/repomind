import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { AppProvider } from './AppContext';
import { Layout } from './components/Layout';
import { EmptyState } from './components/ui';
import { GraphPage } from './pages/GraphPage';
import { ImpactPage } from './pages/ImpactPage';
import { RepositoriesPage } from './pages/RepositoriesPage';
import { SymbolsPage } from './pages/SymbolsPage';

function NotFoundPage() {
  return (
    <div className="page narrow-page">
      <EmptyState title="This page wandered off the map" icon="info">
        <p>The view you asked for does not exist. Head back to your repositories.</p>
      </EmptyState>
    </div>
  );
}

export default function App() {
  return (
    <BrowserRouter>
      <AppProvider>
        <Routes>
          <Route element={<Layout />}>
            <Route path="/" element={<RepositoriesPage />} />
            <Route path="/repo/:repoId" element={<Navigate to="symbols" replace />} />
            <Route path="/repo/:repoId/symbols" element={<SymbolsPage />} />
            <Route path="/repo/:repoId/graph" element={<GraphPage />} />
            <Route path="/repo/:repoId/impact" element={<ImpactPage />} />
            <Route path="*" element={<NotFoundPage />} />
          </Route>
        </Routes>
      </AppProvider>
    </BrowserRouter>
  );
}
