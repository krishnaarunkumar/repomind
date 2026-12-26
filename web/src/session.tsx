import { useQuery } from '@tanstack/react-query';
import { createContext, useContext, type ReactNode } from 'react';
import { api, type Session } from './api/client';
import { ErrorNotice, Spinner } from './components/legacy';
import { SignInPage } from './pages/SignInPage';

const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const value = useContext(SessionContext);
  if (!value) throw new Error('useSession must be used inside SessionGate');
  return value;
}

/** Shows the sign-in page instead of the dashboard until someone is signed in. */
export function SessionGate({ children }: { children: ReactNode }) {
  const { data, error, refetch } = useQuery({ queryKey: ['session'], queryFn: api.session, staleTime: 60_000 });
  if (!data) {
    return (
      <div className="grid min-h-dvh place-items-center p-6">
        {error ? <ErrorNotice message={error.message} onRetry={() => void refetch()} /> : <Spinner label="Loading…" />}
      </div>
    );
  }
  if (data.sign_in_required && !data.user) return <SignInPage />;
  return <SessionContext.Provider value={data}>{children}</SessionContext.Provider>;
}
