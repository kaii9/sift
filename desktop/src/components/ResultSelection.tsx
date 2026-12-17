import { useEffect, useMemo, useState } from 'react';
import { Download, Loader2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { ParsedVideo, QualityOption } from '../types';

type DownloadPair = { video: ParsedVideo; optionIndex: number };

export const videoPresets = [
  { value: 'best', zh: '最高画质', en: 'Best quality' },
  ...[2160, 1440, 1080, 720, 480, 360].map(res => ({
    value: String(res), zh: `优先 ${res}P`, en: `Prefer ${res}p`,
  })),
];

export const audioPresets = [
  { value: 'audio', zh: '最佳原轨', en: 'Best source audio' },
  { value: 'mp3', zh: '转为 MP3', en: 'Convert to MP3' },
  { value: 'aac', zh: '优先 AAC', en: 'Prefer AAC' },
  { value: 'opus', zh: '优先 Opus', en: 'Prefer Opus' },
  { value: 'zh', zh: '优先中文音轨', en: 'Chinese audio' },
  { value: 'en', zh: '优先英文音轨', en: 'English audio' },
];

const languageNames = new Map<string, Intl.DisplayNames>();

export function formatLabel(option: QualityOption, lang: string) {
  if (option.kind !== 'audio') return option.label;
  const language = option.audioLanguage;
  let label = option.label;
  if (language && label.includes(' · ' + language)) {
    try {
      if (!languageNames.has(lang)) languageNames.set(lang, new Intl.DisplayNames([lang], { type: 'language' }));
      const name = languageNames.get(lang)?.of(language.replaceAll('_', '-'));
      if (name) label = label.replace(' · ' + language, ' · ' + name);
    } catch { /* Keep source-specific language identifiers. */ }
  }
  return lang === 'en' ? label.replace(/^仅音频/, 'Audio').replace('原轨', 'Source') : label;
}

function defaultOption(video: ParsedVideo, preset: string) {
  const options = video.options;
  if (audioPresets.some(p => p.value === preset)) {
    const audio = options.filter(o => o.kind === 'audio');
    const source = audio.filter(o => !o.convert);
    let match: QualityOption | undefined;
    if (preset === 'mp3') match = audio.find(o => o.convert === 'mp3' || o.audioCodec === 'MP3');
    if (preset === 'aac' || preset === 'opus') match = source.find(o => o.audioCodec?.toLowerCase() === preset);
    if (preset === 'zh' || preset === 'en') {
      const languages = preset === 'zh' ? ['zh', 'zho', 'chi', 'cmn'] : ['en', 'eng'];
      match = source.find(o => languages.includes(o.audioLanguage?.toLowerCase().split(/[-_]/)[0] ?? ''));
    }
    return (match ?? source[0] ?? audio[0])?.index ?? 0;
  }
  // Prefer the highest resolution under the cap, or the smallest available above it.
  const cap = Number(preset);
  if (cap > 0) {
    const formats = options.filter(o => o.kind === 'video' && o.res > 0);
    const resolutions = formats.map(o => o.res);
    const below = resolutions.filter(res => res <= cap);
    const target = below.length ? Math.max(...below) : Math.min(...resolutions);
    return formats.find(o => o.res === target)?.index ?? 0;
  }
  return 0;
}

export function useResultSelection(
  videos: ParsedVideo[],
  preset: string,
  enqueue: (pairs: DownloadPair[]) => Promise<void>,
) {
  const [checked, setChecked] = useState<Set<string>>(() => new Set());
  const [overrides, setOverrides] = useState<Map<string, number>>(() => new Map());
  const [busy, setBusy] = useState(false);
  const available = useMemo(() => videos.filter(v => v.options.length > 0), [videos]);
  const selected = useMemo(() => available.filter(v => checked.has(v.videoId)), [available, checked]);

  // Only keep choices for live results. Incoming parses may prepend or reorder cards.
  useEffect(() => {
    const ids = new Set(available.map(v => v.videoId));
    setChecked(prev => [...prev].every(id => ids.has(id)) ? prev : new Set([...prev].filter(id => ids.has(id))));
    setOverrides(prev => [...prev.keys()].every(id => ids.has(id)) ? prev : new Map([...prev].filter(([id]) => ids.has(id))));
  }, [available]);

  function option(video: ParsedVideo) {
    const index = overrides.get(video.videoId);
    return index !== undefined && video.options[index] ? index : defaultOption(video, preset);
  }

  function toggle(id: string) {
    setChecked(prev => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  async function download() {
    const targets = selected.length ? selected : available;
    if (!targets.length || busy) return;
    setBusy(true);
    try {
      await enqueue(targets.map(video => ({ video, optionIndex: option(video) })));
    } finally {
      setBusy(false);
    }
  }

  return {
    busy, checked, option, toggle, download,
    count: selected.length,
    total: available.length,
    selectAll: (all: boolean) => setChecked(new Set(all ? available.map(v => v.videoId) : [])),
    choose: (id: string, index: number) => setOverrides(prev => new Map(prev).set(id, index)),
  };
}

export type ResultSelection = ReturnType<typeof useResultSelection>;

export function ResultCheckbox({ selection, video }: { selection: ResultSelection; video: ParsedVideo }) {
  const { tr } = useI18n();
  return (
    <label className="result-check">
      <input
        type="checkbox"
        aria-label={tr(`选择 ${video.title}`, `Select ${video.title}`)}
        checked={selection.checked.has(video.videoId)}
        disabled={selection.busy || !video.options.length}
        onChange={() => selection.toggle(video.videoId)}
      />
    </label>
  );
}

export function ResultActions({ selection, compact = false }: { selection: ResultSelection; compact?: boolean }) {
  const { tr } = useI18n();
  const { count, total, busy } = selection;
  const all = total > 0 && count === total;
  const label = count ? tr('下载所选', 'Download selected') : tr('全部下载', 'Download all');
  return (
    <div className={compact ? 'result-actions compact' : 'result-actions'}>
      <label className="result-check">
        <input
          type="checkbox"
          ref={el => { if (el) el.indeterminate = count > 0 && !all; }}
          checked={all}
          disabled={busy || total === 0}
          onChange={e => selection.selectAll(e.target.checked)}
        />
        {all ? tr('取消全选', 'Deselect all') : tr('全选', 'Select all')}
      </label>
      {count > 0 && !all && (
        <button type="button" className="clear-selection" disabled={busy} onClick={() => selection.selectAll(false)}>
          {tr('取消选择', 'Deselect')}
        </button>
      )}
      <button type="button" className="download-selection" disabled={busy || !total} onClick={selection.download}>
        {busy ? <Loader2 size={14} aria-hidden className="animate-spin" /> : <Download size={14} aria-hidden />}
        {label} ({count || total})
      </button>
    </div>
  );
}
