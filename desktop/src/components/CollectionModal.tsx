import React, { useEffect, useMemo, useState } from 'react';
import { CheckSquare, Loader2, Search, Sparkles, Square } from 'lucide-react';
import { ModalDialog } from './ModalDialog';
import type { ParsedCollection } from '../types';
import { useI18n } from '../lib/i18n';
import { mediaRpc } from '../lib/ipc';
import { formatDuration } from '../lib/format';

interface CollectionModalProps {
  collection: ParsedCollection | null;
  onClose: () => void;
  onUpdateCollection: (col: ParsedCollection) => void;
  onParseSelected: (urls: string[]) => void;
  onError: (msg: string) => void;
}

export const CollectionModal: React.FC<CollectionModalProps> = ({
  collection,
  onClose,
  onUpdateCollection,
  onParseSelected,
  onError,
}) => {
  const { tr, tPlatform } = useI18n();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [query, setQuery] = useState('');
  const [switching, setSwitching] = useState(false);

  useEffect(() => {
    if (!collection) {
      setSelected(new Set());
      setQuery('');
      return;
    }
    const defaults = collection.entries.filter((e) => e.selected).map((e) => e.url);
    setSelected(new Set(defaults));

    // Automatically load lazy playlist entries on open
    if (collection.lazy && collection.entries.length === 0) {
      setSwitching(true);
      mediaRpc<ParsedCollection>('collectionLoadLazy', {
        collectionId: collection.collectionId,
      })
        .then(onUpdateCollection)
        .catch((err) => onError(err instanceof Error ? err.message : String(err)))
        .finally(() => setSwitching(false));
    }
  }, [collection?.collectionId]);

  const filtered = useMemo(() => {
    if (!collection) return [];
    const q = query.trim().toLowerCase();
    if (!q) return collection.entries;
    return collection.entries.filter(
      (e) => e.title.toLowerCase().includes(q) || e.uploader.toLowerCase().includes(q),
    );
  }, [collection, query]);

  const handleSwitchSource = async (sourceKey: string) => {
    if (!collection) return;
    setSwitching(true);
    try {
      const updated = await mediaRpc<ParsedCollection>('collectionSwitch', {
        collectionId: collection.collectionId,
        sourceKey,
      });
      onUpdateCollection(updated);
      setSelected(new Set());
    } catch (err) {
      onError(err instanceof Error ? err.message : String(err));
    } finally {
      setSwitching(false);
    }
  };

  const toggle = (url: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(url)) next.delete(url);
      else next.add(url);
      return next;
    });
  };

  const toggleAllVisible = () => {
    const urls = filtered.map((e) => e.url).filter(Boolean);
    const allSelected = urls.length > 0 && urls.every((u) => selected.has(u));
    setSelected((prev) => {
      const next = new Set(prev);
      if (allSelected) urls.forEach((u) => next.delete(u));
      else urls.forEach((u) => next.add(u));
      return next;
    });
  };

  return (
    <ModalDialog
      open={Boolean(collection)}
      onClose={onClose}
      title={collection?.title || tr('选集列表', 'Collection')}
      subtitle={collection ? `${tPlatform(collection.platform)} · ${collection.summary || collection.kind}` : ''}
      widthClass="w-[min(94vw,680px)]"
      footer={
        <>
          <span className="text-[0.75rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
            {tr(
              `共 ${collection?.entries.length || 0} 项，已选 ${selected.size} 项`,
              `${collection?.entries.length || 0} total · ${selected.size} selected`,
            )}
          </span>
          <button
            type="button"
            disabled={selected.size === 0}
            onClick={() => {
              onParseSelected(Array.from(selected));
              onClose();
            }}
            className="flex items-center gap-1.5 rounded-xl px-4 py-1.5 text-[0.78125rem] font-semibold disabled:opacity-45"
            style={{ background: 'var(--accent)', color: 'var(--on-accent)' }}
          >
            <Sparkles className="h-3.5 w-3.5" />
            <span>{tr(`批量解析 (${selected.size})`, `Parse Selected (${selected.size})`)}</span>
          </button>
        </>
      }
    >
      {collection && (
        <div className="space-y-3">
          {/* Source Switcher (B站投稿 / 收藏夹 / 合集 / 稍后再看) */}
          {collection.sources.length > 1 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {collection.sources.map((src) => {
                const active = src.key === collection.activeSource;
                return (
                  <button
                    key={src.key}
                    type="button"
                    onClick={() => handleSwitchSource(src.key)}
                    className="rounded-lg px-2.5 py-1 text-[0.75rem] font-medium transition-colors"
                    style={{
                      background: active ? 'var(--accent-soft)' : 'var(--bg-subtle)',
                      color: active ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    {src.label} {src.count > 0 ? `(${src.count})` : ''}
                  </button>
                );
              })}
            </div>
          )}

          {/* Filter & Select All */}
          <div className="flex items-center justify-between gap-2">
            <div
              className="sift-search-pill flex h-8 flex-1 items-center gap-2 rounded-xl px-2.5"
              style={{ background: 'var(--bg-subtle)', border: '1px solid var(--border-subtle)' }}
            >
              <Search className="h-3.5 w-3.5" style={{ color: 'var(--text-muted)' }} />
              <input
                type="text"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={tr('筛选剧集或标题…', 'Filter episodes or titles…')}
                className="min-w-0 flex-1 bg-transparent text-[0.75rem] outline-none"
                style={{ color: 'var(--text-primary)' }}
              />
            </div>
            <button
              type="button"
              onClick={toggleAllVisible}
              className="rounded-lg px-2.5 py-1 text-[0.75rem] font-medium hover:bg-[var(--bg-subtle-hover)]"
              style={{ color: 'var(--accent)' }}
            >
              {tr('全选 / 反选', 'Toggle All')}
            </button>
          </div>

          {switching ? (
            <div className="flex items-center justify-center py-14">
              <Loader2 className="h-5 w-5 animate-spin" style={{ color: 'var(--accent)' }} />
            </div>
          ) : (
            <div className="space-y-1">
              {filtered.map((entry) => {
                const checked = selected.has(entry.url);
                return (
                  <button
                    key={`${entry.id}-${entry.index}`}
                    type="button"
                    onClick={() => toggle(entry.url)}
                    className="flex w-full items-center gap-2.5 rounded-xl px-3 py-2 text-left transition-colors hover:bg-[var(--bg-subtle)]"
                  >
                    <span style={{ color: checked ? 'var(--accent)' : 'var(--text-muted)' }}>
                      {checked ? <CheckSquare className="h-4 w-4" /> : <Square className="h-4 w-4" />}
                    </span>
                    <span className="w-6 shrink-0 text-[0.71875rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
                      {entry.index + 1}
                    </span>
                    <span className="min-w-0 flex-1 truncate text-[0.8125rem]" style={{ color: 'var(--text-primary)' }}>
                      {entry.title}
                    </span>
                    {entry.duration > 0 && (
                      <span className="shrink-0 text-[0.71875rem] tabular-nums" style={{ color: 'var(--text-muted)' }}>
                        {formatDuration(entry.duration)}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}
    </ModalDialog>
  );
};
