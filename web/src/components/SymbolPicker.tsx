import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { api, type Symbol } from '../api/client';
import { Icon } from './Icon';
import { KindBadge, Spinner } from './ui';

interface SymbolPickerProps {
  repoId: number;
  onSelect: (symbol: Symbol) => void;
  placeholder?: string;
  currentLabel?: string;
  onClear?: () => void;
  autoFocus?: boolean;
}

export function SymbolPicker({
  repoId,
  onSelect,
  placeholder = 'Search symbols by name or file…',
  currentLabel,
  onClear,
  autoFocus = false,
}: SymbolPickerProps) {
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<Symbol[]>([]);
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const wrapRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const handleOutside = (event: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handleOutside);
    return () => document.removeEventListener('mousedown', handleOutside);
  }, []);

  useEffect(() => {
    const trimmed = query.trim();
    if (!trimmed) {
      setResults([]);
      setError('');
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError('');
    const timer = window.setTimeout(async () => {
      try {
        const payload = await api.search(repoId, trimmed, 8);
        if (cancelled) return;
        setResults(payload.results.map((item) => item.symbol));
        setActiveIndex(0);
        setOpen(true);
      } catch (err) {
        if (cancelled) return;
        setError(err instanceof Error ? err.message : 'Search failed.');
        setResults([]);
      } finally {
        if (!cancelled) setLoading(false);
      }
    }, 220);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [query, repoId]);

  const choose = (symbol: Symbol) => {
    onSelect(symbol);
    setQuery('');
    setResults([]);
    setOpen(false);
  };

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      setOpen(true);
      setActiveIndex((i) => Math.min(results.length - 1, i + 1));
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      setActiveIndex((i) => Math.max(0, i - 1));
    } else if (event.key === 'Enter') {
      if (open && results[activeIndex]) {
        event.preventDefault();
        choose(results[activeIndex]);
      }
    } else if (event.key === 'Escape') {
      setOpen(false);
    }
  };

  return (
    <div className="symbol-picker" ref={wrapRef}>
      <div className="picker-input-wrap">
        <Icon name="search" size={16} />
        <input
          ref={inputRef}
          type="text"
          role="combobox"
          aria-expanded={open}
          aria-autocomplete="list"
          aria-label={placeholder}
          autoFocus={autoFocus}
          spellCheck={false}
          autoComplete="off"
          value={query}
          placeholder={currentLabel ? `Current: ${currentLabel} — search to change` : placeholder}
          onChange={(event) => {
            setQuery(event.target.value);
            setOpen(true);
          }}
          onFocus={() => {
            if (results.length > 0) setOpen(true);
          }}
          onKeyDown={handleKeyDown}
        />
        {loading && <Spinner />}
        {!loading && currentLabel && onClear && (
          <button type="button" className="picker-clear" onClick={onClear} aria-label="Clear selected symbol">
            <Icon name="close" size={14} />
          </button>
        )}
      </div>
      {open && query.trim() && (
        <div className="picker-dropdown" role="listbox" aria-label="Symbol results">
          {error ? (
            <div className="picker-message error">{error}</div>
          ) : loading && results.length === 0 ? (
            <div className="picker-message">Searching symbols…</div>
          ) : results.length === 0 ? (
            <div className="picker-message">No symbols match “{query.trim()}”.</div>
          ) : (
            results.map((symbol, index) => (
              <button
                key={symbol.id}
                type="button"
                role="option"
                aria-selected={index === activeIndex}
                className={`picker-option ${index === activeIndex ? 'active' : ''}`}
                onMouseEnter={() => setActiveIndex(index)}
                onMouseDown={(event) => {
                  event.preventDefault();
                  choose(symbol);
                }}
              >
                <span className="picker-option-main">
                  <KindBadge kind={symbol.kind} />
                  <span className="picker-option-name">{symbol.name}</span>
                </span>
                <span className="picker-option-loc mono">
                  {symbol.file}:{symbol.start_line}
                </span>
              </button>
            ))
          )}
        </div>
      )}
    </div>
  );
}
