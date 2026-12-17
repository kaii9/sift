import React, { useEffect, useState } from 'react';
import { KeyRound, Loader2, ShieldCheck } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { webLogin } from '../lib/ipc';

interface WebAuthGateProps {
  onAuthenticated: () => void;
  initialError?: string;
}

export const WebAuthGate: React.FC<WebAuthGateProps> = ({ onAuthenticated, initialError = '' }) => {
  const { tr } = useI18n();
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(initialError);

  // Support QR pairing URLs carrying `#pair=<token>` (hash fragments never leave the browser in HTTP requests/logs).
  useEffect(() => {
    const hash = window.location.hash || '';
    const match = hash.match(/pair=([^&]+)/);
    if (!match) return;
    const paired = decodeURIComponent(match[1]);
    // Immediately strip token from URL bar & browser history before network call.
    window.history.replaceState(null, '', window.location.pathname + window.location.search);
    if (!paired) return;
    setBusy(true);
    setError('');
    webLogin(paired)
      .then(() => onAuthenticated())
      .catch((err) => {
        setError(err instanceof Error ? err.message : tr('配对令牌无效或已过期', 'Pairing token invalid or expired'));
      })
      .finally(() => setBusy(false));
  }, [onAuthenticated, tr]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleaned = token.trim();
    if (!cleaned || busy) return;
    setBusy(true);
    setError('');
    try {
      await webLogin(cleaned);
      setToken('');
      onAuthenticated();
    } catch (err) {
      setError(err instanceof Error ? err.message : tr('访问令牌验证失败', 'Token verification failed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="relative z-10 flex min-h-[100dvh] items-center justify-center px-4 py-8">
      <div
        className="w-full max-w-[380px] rounded-3xl p-6 shadow-xl backdrop-blur-xl"
        style={{
          background: 'var(--bg-surface-solid)',
          border: '1px solid var(--border-subtle)',
        }}
      >
        <div className="flex flex-col items-center text-center">
          <img
            src="/sift-icon.png"
            alt="Sift"
            className="h-14 w-14 rounded-2xl"
            style={{ boxShadow: 'var(--qc-icon-ring)' }}
          />
          <h1 className="mt-3.5 text-[1.25rem] font-bold tracking-tight" style={{ color: 'var(--text-primary)' }}>
            {tr('Sift · 析流 远程访问', 'Sift Remote Access')}
          </h1>
          <p className="mt-1.5 text-[0.8125rem] leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {tr(
              '请扫描桌面端「偏好设置 → 网络与手机访问」中的配对二维码，或输入访问令牌登录',
              'Scan the pairing QR code in Desktop Settings → Network & Remote, or enter your access token.',
            )}
          </p>
        </div>

        <form onSubmit={handleSubmit} className="mt-5 space-y-3">
          <div>
            <label
              htmlFor="sift-remote-token"
              className="mb-1.5 block text-[0.75rem] font-medium"
              style={{ color: 'var(--text-secondary)' }}
            >
              {tr('访问令牌', 'Access Token')}
            </label>
            <div className="relative">
              <KeyRound
                aria-hidden="true"
                className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2"
                style={{ color: 'var(--text-muted)' }}
              />
              <input
                id="sift-remote-token"
                type="password"
                autoComplete="current-password"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                placeholder={tr('粘贴 Sift 桌面端显示的访问令牌', 'Paste token shown in Sift Desktop')}
                disabled={busy}
                className="h-11 w-full rounded-xl pr-3 pl-9 text-[0.875rem] outline-none"
                style={{
                  background: 'var(--bg-subtle)',
                  border: '1px solid var(--border-subtle)',
                  color: 'var(--text-primary)',
                }}
              />
            </div>
          </div>

          {error && (
            <p
              role="alert"
              className="rounded-xl px-3 py-2 text-[0.78125rem]"
              style={{ background: 'var(--danger-soft)', color: 'var(--danger)' }}
            >
              {error}
            </p>
          )}

          <button
            type="submit"
            disabled={busy || !token.trim()}
            className="flex h-11 w-full items-center justify-center gap-2 rounded-xl text-[0.875rem] font-semibold text-white transition-opacity hover:opacity-92 disabled:opacity-50"
            style={{ background: 'var(--accent)' }}
          >
            {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <ShieldCheck className="h-4 w-4" />}
            <span>{busy ? tr('正在验证…', 'Verifying…') : tr('安全连接', 'Connect Securely')}</span>
          </button>
        </form>

        <p className="mt-4 text-center text-[0.71875rem] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
          {tr(
            '所有账号 Cookie 仅保留在宿主电脑本地，推荐配合 Tailscale 私有内网加密访问。',
            'Account cookies stay strictly on your host machine. Use over Tailscale or a trusted private LAN.',
          )}
        </p>
      </div>
    </div>
  );
};
