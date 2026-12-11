import React from 'react';
import type { NavTab } from '../types';

interface AmbientBackgroundProps {
  tab: NavTab;
}

/**
 * Qingchuan Mountain Landscape Backdrop (晴川蓝 · 日夜同山).
 * - Rendered only on the `capture` home view per design specification.
 * - Uses CSS custom property `--qc-sky` so theme switches never remount the layer.
 */
export const AmbientBackground: React.FC<AmbientBackgroundProps> = ({ tab }) => {
  if (tab !== 'capture') return null;

  return <div aria-hidden="true" className="qc-sky select-none" />;
};
