import type { ReactNode } from 'react';
import type { Confidence, SymbolKind } from '../api/client';
import { Icon, type IconName } from './Icon';

const kindLabels: Record<SymbolKind, string> = {
  function: 'function',
  method: 'method',
  class: 'class',
  interface: 'interface',
  struct: 'struct',
  enum: 'enum',
  type: 'type',
  module: 'module',
};

export function KindBadge({ kind }: { kind: SymbolKind }) {
  return (
    <span className={`kind-badge kind-${kind}`}>
      <span className="kind-dot" />
      {kindLabels[kind] ?? kind}
    </span>
  );
}

export function ConfidenceBadge({ confidence, compact = false }: { confidence: Confidence; compact?: boolean }) {
  const confirmed = confidence === 'confirmed';
  return (
    <span className={`confidence-badge ${confirmed ? 'confirmed' : 'probable'} ${compact ? 'compact' : ''}`}>
      <Icon name={confirmed ? 'check' : 'alert'} size={compact ? 11 : 12} />
      {confirmed ? 'Confirmed' : 'Probable'}
    </span>
  );
}

const statusLabels: Record<string, { label: string; tone: string }> = {
  ready: { label: 'Ready', tone: 'ready' },
  indexing: { label: 'Indexing', tone: 'indexing' },
  registered: { label: 'Not indexed', tone: 'idle' },
  error: { label: 'Needs attention', tone: 'error' },
};

export function StatusPill({ status, label }: { status: string; label?: string }) {
  const meta = statusLabels[status] ?? { label: status, tone: 'idle' };
  return (
    <span className={`status-pill status-${meta.tone}`}>
      <span className="status-dot" />
      {label ?? meta.label}
    </span>
  );
}

export function Spinner({ label }: { label?: string }) {
  return (
    <span className="spinner-wrap" role="status">
      <span className="spinner" aria-hidden="true" />
      {label && <span>{label}</span>}
    </span>
  );
}

export function ErrorNotice({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="error-notice" role="alert">
      <Icon name="alert" size={17} />
      <span>{message}</span>
      {onRetry && (
        <button type="button" className="text-link" onClick={onRetry}>
          Try again
        </button>
      )}
    </div>
  );
}

export function EmptyState({
  icon = 'spark',
  title,
  children,
  action,
}: {
  icon?: IconName;
  title: string;
  children?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="empty-state">
      <div className="empty-icon">
        <Icon name={icon} size={24} />
      </div>
      <h3>{title}</h3>
      {children && <div className="empty-copy">{children}</div>}
      {action && <div className="empty-action">{action}</div>}
    </div>
  );
}

export function ProgressBar({ done, total }: { done: number; total: number }) {
  const pct = total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 8;
  return (
    <div
      className="progress-track"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={pct}
      aria-label="Indexing progress"
    >
      <span style={{ width: `${pct}%` }} />
    </div>
  );
}

export function SectionHeading({
  eyebrow,
  title,
  description,
  actions,
}: {
  eyebrow?: string;
  title: string;
  description?: string;
  actions?: ReactNode;
}) {
  return (
    <div className="section-heading">
      <div>
        {eyebrow && <div className="eyebrow">{eyebrow}</div>}
        <h2>{title}</h2>
        {description && <p>{description}</p>}
      </div>
      {actions && <div className="section-actions">{actions}</div>}
    </div>
  );
}

export function Metric({
  value,
  label,
  hint,
  tone = 'default',
}: {
  value: string | number;
  label: string;
  hint?: string;
  tone?: 'default' | 'accent' | 'teal';
}) {
  return (
    <div className={`metric metric-${tone}`}>
      <div className="metric-value">{value}</div>
      <div className="metric-label">{label}</div>
      {hint && <div className="metric-hint">{hint}</div>}
    </div>
  );
}

export function formatNumber(value: number): string {
  return new Intl.NumberFormat('en-US').format(value).replace(/,/g, '\u2009');
}

export function shortSha(sha: string): string {
  return sha ? sha.slice(0, 7) : '—';
}

export function timeAgo(iso?: string): string {
  if (!iso) return 'never';
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return 'never';
  const seconds = Math.max(0, Math.floor((Date.now() - then) / 1000));
  if (seconds < 10) return 'just now';
  if (seconds < 60) return `${seconds}s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days}d ago`;
  return new Date(iso).toLocaleDateString();
}

export function middleTruncate(text: string, max = 44): string {
  if (text.length <= max) return text;
  const keep = Math.floor((max - 1) / 2);
  return `${text.slice(0, keep)}…${text.slice(-keep)}`;
}

export function formatLocation(file?: string, line?: number): string {
  if (!file) return '';
  return line ? `${file}:${line}` : file;
}

export function phaseLabel(phase: string): string {
  switch (phase) {
    case 'queued':
      return 'Queued';
    case 'downloading':
      return 'Downloading from GitHub';
    case 'scanning':
      return 'Scanning files';
    case 'parsing':
      return 'Parsing symbols';
    case 'resolving':
      return 'Resolving relationships';
    case 'saving':
      return 'Saving index';
    case 'done':
      return 'Complete';
    case 'succeeded':
      return 'Complete';
    case 'failed':
      return 'Failed';
    default:
      return phase || 'Working';
  }
}
