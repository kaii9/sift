import type { LinkItem } from '../lib/linkBatch';
import { useI18n } from '../lib/i18n';

export function LinkBatchList({ items, onRetry }: {
  items: LinkItem[];
  onRetry: (item: LinkItem) => void;
}) {
  const { tr } = useI18n();
  if (!items.length) return null;
  const failed = items.filter((item) => item.status === 'failed');
  const done = items.filter((item) => item.status === 'done').length;
  const pending = items.filter((item) => ['queued', 'working', 'selecting'].includes(item.status)).length;
  const statuses = {
    queued: tr('待处理', 'Waiting'),
    working: tr('处理中', 'Processing'),
    selecting: tr('待选择', 'Select files'),
    done: tr('已处理', 'Processed'),
    failed: tr('失败', 'Failed'),
    skipped: tr('已跳过', 'Skipped'),
  };
  return (
    <details className="rounded-xl border border-[var(--border-subtle)] bg-[var(--surface)] px-3 py-2 text-sm">
      <summary className="cursor-pointer">
        {tr(`链接 ${items.length} · 成功 ${done} · 待处理 ${pending} · 失败 ${failed.length}`,
            `Links ${items.length} · Processed ${done} · Pending ${pending} · Failed ${failed.length}`)}
      </summary>
      {failed.length > 0 && (
        <button type="button" className="my-2 underline" onClick={() => failed.forEach(onRetry)}>
          {tr('仅重试失败项', 'Retry failed links')}
        </button>
      )}
      <ul className="sift-scroll mt-2 max-h-[13rem] space-y-1 overflow-auto">
        {items.map((item) => (
          <li key={item.id} className="flex items-start gap-2 rounded-lg px-2 py-1">
            <div className="min-w-0 flex-1">
              <p className="truncate">{item.url.split(/[?#]/, 1)[0]}</p>
              {item.error && <p className="break-words text-xs text-[var(--text-secondary)]">{item.error}</p>}
            </div>
            <span className="shrink-0 text-xs text-[var(--text-secondary)]">{statuses[item.status]}</span>
            {['queued', 'failed', 'skipped'].includes(item.status) && (
              <button type="button" className="shrink-0 text-xs underline" onClick={() => onRetry(item)}>
                {item.status === 'queued' ? tr('处理', 'Open') : tr('重试', 'Retry')}
              </button>
            )}
          </li>
        ))}
      </ul>
    </details>
  );
}
