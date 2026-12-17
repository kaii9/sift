import {
  Check, ChevronDown, CircleAlert, CircleCheck, CircleMinus, Clock3,
  Files, ListChecks, Loader2, RotateCcw,
} from 'lucide-react';
import type { LinkItem } from '../lib/linkBatch';
import { useI18n } from '../lib/i18n';

export function LinkBatchList({ items, onRetry }: {
  items: LinkItem[];
  onRetry: (item: LinkItem) => void;
}) {
  const { tr } = useI18n();
  if (!items.length) return null;
  const failed = items.filter(item => item.status === 'failed');
  const done = items.filter(item => item.status === 'done').length;
  const skipped = items.filter(item => item.status === 'skipped').length;
  const finished = done + skipped + failed.length;
  const pending = items.length - finished;
  const statuses = {
    queued: { label: tr('待处理', 'Waiting'), icon: Clock3 },
    working: { label: tr('处理中', 'Processing'), icon: Loader2 },
    selecting: { label: tr('待选择', 'Select files'), icon: Files },
    done: { label: tr('已处理', 'Processed'), icon: CircleCheck },
    failed: { label: tr('失败', 'Failed'), icon: CircleAlert },
    skipped: { label: tr('已跳过', 'Skipped'), icon: CircleMinus },
  };
  const summary = pending ? tr('正在处理链接', 'Processing links')
    : failed.length === items.length ? tr('链接处理失败', 'Link processing failed')
    : failed.length ? tr('部分链接需要重试', 'Links need attention')
    : tr('链接处理完成', 'Links processed');
  const Badge = pending ? ListChecks : failed.length ? CircleAlert : Check;
  return (
    <details className="sift-glass batch-status">
      <summary>
        <span className="batch-overview" aria-live="polite">
          <span className={`batch-badge ${pending ? 'working' : failed.length ? 'failed' : 'done'}`}>
            <Badge size={17} aria-hidden="true" />
          </span>
          <strong>{summary}</strong>
          <span className="batch-count">{finished} / {items.length}</span>
        </span>
        <span className="batch-stats">
          <span><CircleCheck size={14} aria-hidden="true" className={done ? 'done' : ''} />{tr('成功', 'Success')} <b>{done}</b></span>
          <span><Clock3 size={14} aria-hidden="true" />{tr('待处理', 'Pending')} <b>{pending}</b></span>
          {skipped > 0 && <span><CircleMinus size={14} aria-hidden="true" />{tr('跳过', 'Skipped')} <b>{skipped}</b></span>}
          <span className={failed.length ? 'failed' : ''}><CircleAlert size={14} aria-hidden="true" />{tr('失败', 'Failed')} <b>{failed.length}</b></span>
        </span>
        <ChevronDown className="batch-chevron" size={16} aria-hidden="true" />
        {pending > 0 && (
          <span className="batch-track" role="progressbar" aria-label={tr('链接处理进度', 'Link progress')}
            aria-valuemin={0} aria-valuenow={finished} aria-valuemax={items.length}>
            <span style={{ width: `${100 * finished / items.length}%` }} />
          </span>
        )}
      </summary>
      <div className="batch-details">
        {failed.length > 0 && (
          <button type="button" className="batch-retry" onClick={() => failed.forEach(onRetry)}>
            <RotateCcw size={13} aria-hidden="true" />
            {tr(`重试失败项 (${failed.length})`, `Retry failed (${failed.length})`)}
          </button>
        )}
        <ul className="sift-scroll max-h-[13rem] overflow-auto">
          {items.map(item => {
            const { label, icon: Icon } = statuses[item.status];
            return (
              <li key={item.id}>
                <Icon size={15} aria-hidden="true" className={item.status === 'working' ? 'working motion-safe:animate-spin' : item.status} />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <p className="min-w-0 truncate selectable">{item.url.split(/[?#]/, 1)[0]}</p>
                    {item.kind === 'direct' && (
                      <span
                        className="shrink-0 rounded px-1.5 py-0.5 text-[0.65rem] font-medium"
                        style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                      >
                        {tr('直链入队', 'Direct')}
                      </span>
                    )}
                  </div>
                  {item.error && <p className="failed break-words">{item.error}</p>}
                </div>
                <span className={item.status}>{label}</span>
                {['queued', 'failed', 'skipped'].includes(item.status) && (
                  <button type="button" onClick={() => onRetry(item)}>
                    {item.status === 'queued' ? tr('处理', 'Open') : tr('重试', 'Retry')}
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      </div>
    </details>
  );
}
