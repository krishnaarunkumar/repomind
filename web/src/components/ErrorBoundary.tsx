import { Component, type ReactNode } from 'react';
import { Button } from '@/components/ui/button';

/** Keeps a crash in one page from taking down the navigation. */
export class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div role="alert" className="mx-auto mt-16 max-w-md text-center">
        <h1 className="text-lg font-semibold">This page stopped working</h1>
        <p className="mt-2 text-sm text-muted-foreground">{this.state.error.message}</p>
        <Button className="mt-5" onClick={() => this.setState({ error: null })}>
          Try again
        </Button>
      </div>
    );
  }
}
