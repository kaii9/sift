import { Copy } from 'lucide-react';
import { useI18n } from '../lib/i18n';

interface CopyLinkButtonProps {
  url: string;
  onCopyLink: (url: string) => void;
  compact?: boolean;
}

export function CopyLinkButton({ url, onCopyLink, compact }: CopyLinkButtonProps) {
  const { tr } = useI18n();
  const link = url?.trim();
  if (!link || !/^https?:\/\/\S+$/i.test(link)) return null;

  return (
    <button
      type="button"
      onClick={() => onCopyLink(link)}
      title={tr('复制原网页链接', 'Copy original page link')}
      className={`inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-lg bg-[var(--accent-soft)] px-2.5 text-[0.75rem] font-medium transition-colors hover:bg-[var(--bg-subtle-hover)] ${compact ? 'py-1' : 'h-8'}`}
      style={{ color: 'var(--accent-text, var(--accent))' }}
    >
      <Copy aria-hidden="true" className="h-3.5 w-3.5" />
      <span>{tr('复制链接', 'Copy link')}</span>
    </button>
  );
}
