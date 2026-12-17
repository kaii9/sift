import React, { createContext, useContext, useMemo } from 'react';
import type { LanguageMode } from '../types';

export interface I18nContextValue {
  lang: LanguageMode;
  isEn: boolean;
  tr: (zh: string, en: string) => string;
  tPlatform: (raw: string) => string;
  tStage: (raw: string) => string;
  tFileManager: (raw: string) => string;
  tContentType: (type: string) => string;
}

const PLATFORM_EN: Record<string, string> = {
  'B站': 'Bilibili',
  'B站番剧': 'Bilibili',
  '小红书': 'Xiaohongshu',
  '抖音': 'Douyin',
  '快手': 'Kuaishou',
  '微博': 'Weibo',
  '网页': 'Web',
  '网页/其他': 'Web / Other',
  '百度网盘': 'Baidu Netdisk',
  '夸克网盘': 'Quark Drive',
  '123云盘': '123Pan',
  '直链': 'Direct',
  '直链文件': 'Direct File',
  '网盘': 'Cloud Drive',
  'BT 磁力': 'Magnet',
  'BT 种子': 'Torrent',
  'Telegram 频道': 'TG Channel',
  'Telegram 群组': 'TG Group',
  '未知': 'Unknown',
};

const CONTENT_TYPE_ZH: Record<string, string> = {
  video: '视频',
  audio: '音频',
  gallery: '图文',
  cover: '封面',
  comments: '评论',
  pan: '网盘',
  torrent: 'BT',
  telegram: 'Telegram',
  collection: '合集',
  other: '文件',
};

const CONTENT_TYPE_EN: Record<string, string> = {
  video: 'Video',
  audio: 'Audio',
  gallery: 'Post',
  cover: 'Cover',
  comments: 'Comments',
  pan: 'Cloud',
  torrent: 'Torrent',
  telegram: 'Telegram',
  collection: 'Collection',
  other: 'File',
};

export function translatePlatform(raw: string, lang: LanguageMode): string {
  if (lang !== 'en' || !raw) return raw;
  return PLATFORM_EN[raw] || raw;
}

export function translateFileManager(raw: string, lang: LanguageMode): string {
  if (lang !== 'en') return raw || '访达';
  if (!raw || raw === '访达') return 'Finder';
  if (raw === '资源管理器') return 'Explorer';
  if (raw === '文件管理器') return 'Files';
  return raw;
}

export function translateStage(raw: string, lang: LanguageMode): string {
  if (lang !== 'en' || !raw) return raw;
  const s = raw.trim();
  const exact: Record<string, string> = {
    '等待中': 'Queued',
    '排队中': 'Queued',
    '准备下载…': 'Preparing download…',
    '准备保存图文资源…': 'Preparing post assets…',
    '正在连接媒体流…': 'Connecting stream…',
    '正在连接并解析元数据…': 'Fetching metadata…',
    '正在解析链接…': 'Parsing link…',
    '下载中': 'Downloading',
    '下载视频轨': 'Downloading video',
    '下载音频轨': 'Downloading audio',
    '处理中': 'Processing',
    '合并与后处理中…': 'Merging & post-processing…',
    '正在合并音视频…': 'Merging video & audio…',
    '正在转码音频…': 'Converting audio…',
    '正在写入封面…': 'Embedding thumbnail…',
    '正在处理封面…': 'Processing thumbnail…',
    '正在处理字幕…': 'Processing subtitles…',
    '正在获取字幕…': 'Fetching subtitles…',
    '正在烧录弹幕…': 'Burning danmaku…',
    '正在截取原网页长图…': 'Capturing webpage screenshot…',
    '正在生成 Markdown 文档…': 'Generating Markdown…',
    '已暂停': 'Paused',
    '已完成': 'Completed',
    '已存在': 'Already exists',
    '失败': 'Failed',
    '下载失败': 'Download failed',
    '已取消': 'Canceled',
    '校验中': 'Verifying…',
    '校验通过': 'Verified',
  };
  if (exact[s]) return exact[s];
  const mFrag = s.match(/^下载分片\s*(\d+\/\d+)$/);
  if (mFrag) return `Downloading fragment ${mFrag[1]}`;
  const mBurn = s.match(/^正在烧录弹幕\s*\((\d+)%\)…$/);
  if (mBurn) return `Burning danmaku (${mBurn[1]}%)…`;
  const mImg = s.match(/^下载图文\s*(\d+\/\d+)$/);
  if (mImg) return `Downloading images ${mImg[1]}`;
  return raw;
}

export function translateContentType(type: string, lang: LanguageMode): string {
  return lang === 'en' ? CONTENT_TYPE_EN[type] || 'File' : CONTENT_TYPE_ZH[type] || '文件';
}

const I18nContext = createContext<I18nContextValue>({
  lang: 'zh',
  isEn: false,
  tr: (zh) => zh,
  tPlatform: (raw) => raw,
  tStage: (raw) => raw,
  tFileManager: (raw) => raw,
  tContentType: (type) => CONTENT_TYPE_ZH[type] || '文件',
});

export const I18nProvider: React.FC<{ lang: LanguageMode; children: React.ReactNode }> = ({
  lang,
  children,
}) => {
  const value = useMemo<I18nContextValue>(() => {
    const isEn = lang === 'en';
    return {
      lang,
      isEn,
      tr: (zh, en) => (isEn ? en : zh),
      tPlatform: (raw) => translatePlatform(raw, lang),
      tStage: (raw) => translateStage(raw, lang),
      tFileManager: (raw) => translateFileManager(raw, lang),
      tContentType: (type) => translateContentType(type, lang),
    };
  }, [lang]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
};

export function useI18n(): I18nContextValue {
  return useContext(I18nContext);
}
