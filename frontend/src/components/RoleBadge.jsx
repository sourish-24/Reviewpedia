import React from 'react';
import { Shield, Crown } from 'lucide-react';

/**
 * Displays a compact visual badge for moderator and admin roles next to usernames.
 */
export default function RoleBadge({ role, theme = 'light', size = 'sm' }) {
  if (role !== 'moderator' && role !== 'admin') return null;

  const isAdmin = role === 'admin';
  const isDark = theme === 'dark';

  const badgeStyle = isAdmin
    ? {
        backgroundColor: isDark ? 'rgba(245, 158, 11, 0.2)' : '#fef3c7',
        color: isDark ? '#fbbf24' : '#b45309',
        border: isDark ? '1px solid rgba(251, 191, 36, 0.35)' : '1px solid #fde68a'
      }
    : {
        backgroundColor: isDark ? 'rgba(14, 165, 233, 0.2)' : '#e0f2fe',
        color: isDark ? '#38bdf8' : '#0369a1',
        border: isDark ? '1px solid rgba(56, 189, 248, 0.35)' : '1px solid #bae6fd'
      };

  const isMd = size === 'md';

  return (
    <span
      title={isAdmin ? 'Administrator' : 'Moderator'}
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: '3px',
        padding: isMd ? '3px 9px' : '1px 6px',
        borderRadius: '9999px',
        fontSize: isMd ? '0.72rem' : '0.65rem',
        fontWeight: 700,
        letterSpacing: '0.04em',
        lineHeight: 1.3,
        textTransform: 'uppercase',
        flexShrink: 0,
        verticalAlign: 'middle',
        ...badgeStyle
      }}
    >
      {isAdmin ? (
        <Crown size={isMd ? 12 : 10} strokeWidth={2.5} />
      ) : (
        <Shield size={isMd ? 12 : 10} strokeWidth={2.5} />
      )}
      <span>{isAdmin ? 'ADMIN' : 'MOD'}</span>
    </span>
  );
}
