import React, { useState, useEffect, useCallback, useId } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  ArrowLeft, Search, Shield, Crown, Users, UserPlus, UserMinus,
  Ban, CheckCircle2, AlertCircle, ChevronLeft, ChevronRight, Loader2, Trash2, ShieldCheck
} from 'lucide-react';
import ProfileDropdown from './ProfileDropdown';
import ChatIcon from './ChatIcon';
import NotificationIcon from './NotificationIcon';
import SnippetsIcon from './SnippetsIcon';
import RoleBadge from './RoleBadge';
import ConfirmModal from './ConfirmModal';
import { useChat } from '../context/ChatContext';
import { getAuthHeaders, getJsonAuthHeaders } from '../utils/apiUtils';
import { formatDate } from '../utils/dateUtils';

const ROLE_FILTERS = [
  { id: 'all', label: 'All' },
  { id: 'moderator', label: 'Moderators' },
  { id: 'admin', label: 'Admins' },
  { id: 'user', label: 'Users' },
  { id: 'banned', label: 'Banned' }
];

async function parseJsonResponse(res) {
  const text = await res.text();
  if (!text) return {};
  try {
    return JSON.parse(text);
  } catch {
    throw new Error(`Unexpected server response (${res.status}). Ensure the backend server is up to date.`);
  }
}

export default function AdminPanel({ currentUser, logout }) {
  const navigate = useNavigate();
  const { unreadChatCount } = useChat();
  const tableCaptionId = useId();

  const [users, setUsers] = useState([]);
  const [counts, setCounts] = useState({ total: 0, user: 0, moderator: 0, admin: 0, b2b: 0, banned: 0 });
  const [searchInput, setSearchInput] = useState('');
  const [debouncedSearch, setDebouncedSearch] = useState('');
  const [roleFilter, setRoleFilter] = useState('all');
  const [page, setPage] = useState(1);
  const [totalPages, setTotalPages] = useState(1);
  const [totalMatching, setTotalMatching] = useState(0);

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [toast, setToast] = useState({ type: '', text: '' });
  const [isBackHovered, setIsBackHovered] = useState(false);

  // pendingAction: { type: 'role' | 'ban' | 'unban' | 'delete', user, nextRole? }
  const [pendingAction, setPendingAction] = useState(null);
  const [banReason, setBanReason] = useState('');
  const [isSubmittingAction, setIsSubmittingAction] = useState(false);

  const API_URL = import.meta.env.VITE_API_URL || '';

  // Debounce search query
  useEffect(() => {
    const timer = setTimeout(() => {
      setPage(1);
      setDebouncedSearch(searchInput.trim());
    }, 300);
    return () => clearTimeout(timer);
  }, [searchInput]);

  // Auto-dismiss toast notifications
  useEffect(() => {
    if (!toast.text) return;
    const timer = setTimeout(() => setToast({ type: '', text: '' }), 4000);
    return () => clearTimeout(timer);
  }, [toast]);

  const fetchUsers = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams({
        page: String(page),
        limit: '15'
      });
      if (debouncedSearch) params.set('search', debouncedSearch);
      if (roleFilter !== 'all') params.set('role', roleFilter);

      const res = await fetch(`${API_URL}/api/admin/users?${params.toString()}`, {
        headers: getAuthHeaders(),
        credentials: 'include'
      });
      const data = await parseJsonResponse(res);

      if (!res.ok || !data.success) {
        throw new Error(data.error || `Failed to load users (${res.status})`);
      }

      setUsers(data.users || []);
      setCounts(data.counts || { total: 0, user: 0, moderator: 0, admin: 0, b2b: 0, banned: 0 });
      setTotalPages(data.totalPages || 1);
      setTotalMatching(data.total || 0);
    } catch (err) {
      setError(err.message || 'Unable to load users.');
    } finally {
      setLoading(false);
    }
  }, [API_URL, page, debouncedSearch, roleFilter]);

  useEffect(() => {
    if (currentUser?.role === 'admin') {
      fetchUsers();
    }
  }, [currentUser?.role, fetchUsers]);

  const handleConfirmAction = async () => {
    if (!pendingAction) return;
    const { type, user, nextRole } = pendingAction;

    setIsSubmittingAction(true);
    try {
      let url = '';
      let method = 'PATCH';
      let body = null;

      if (type === 'role') {
        url = `${API_URL}/api/admin/users/${user.id}/role`;
        body = JSON.stringify({ role: nextRole });
      } else if (type === 'ban') {
        url = `${API_URL}/api/admin/users/${user.id}/ban`;
        body = JSON.stringify({ banned: true, reason: banReason.trim() });
      } else if (type === 'unban') {
        url = `${API_URL}/api/admin/users/${user.id}/ban`;
        body = JSON.stringify({ banned: false });
      } else if (type === 'delete') {
        url = `${API_URL}/api/admin/users/${user.id}`;
        method = 'DELETE';
      }

      const res = await fetch(url, {
        method,
        headers: body ? getJsonAuthHeaders() : getAuthHeaders(),
        credentials: 'include',
        ...(body ? { body } : {})
      });
      const data = await parseJsonResponse(res);

      if (!res.ok || !data.success) {
        throw new Error(data.error || 'Action failed');
      }

      setToast({ type: 'success', text: data.message || 'Action completed.' });
      setPendingAction(null);
      setBanReason('');
      await fetchUsers();
    } catch (err) {
      setToast({ type: 'error', text: err.message || 'Failed to execute action.' });
      setPendingAction(null);
      setBanReason('');
    } finally {
      setIsSubmittingAction(false);
    }
  };

  const getModalConfig = () => {
    if (!pendingAction) return null;
    const { type, user, nextRole } = pendingAction;
    if (type === 'role') {
      const promoting = nextRole === 'moderator';
      return {
        title: promoting ? 'Appoint Moderator' : 'Remove Moderator',
        message: promoting
          ? `Are you sure you want to make @${user.username} a Moderator? They will be able to edit or delete any review, snippet, or comment.`
          : `Are you sure you want to remove Moderator privileges from @${user.username}?`,
        confirmText: promoting ? 'Make Moderator' : 'Remove Moderator',
        variant: promoting ? 'primary' : 'danger'
      };
    }
    if (type === 'ban') {
      return {
        title: 'Ban User',
        message: `Banning @${user.username} will immediately lock them out of Reviewpedia and terminate any active sessions.`,
        confirmText: 'Ban User',
        variant: 'warning'
      };
    }
    if (type === 'unban') {
      return {
        title: 'Unban User',
        message: `Restore access for @${user.username}? They will be able to sign in and participate again.`,
        confirmText: 'Unban User',
        variant: 'success'
      };
    }
    return {
      title: 'Delete User Account',
      message: `Are you sure you want to permanently delete @${user.username}? This will delete their account along with all of their reviews, snippets, comments, and chat history. This action cannot be undone.`,
      confirmText: 'Delete User',
      variant: 'danger'
    };
  };

  const modalConfig = getModalConfig();

  const formatRolePill = (role) => {
    if (role === 'admin') {
      return (
        <span style={{
          display: 'inline-flex', alignItems: 'center', gap: 5,
          padding: '4px 10px', borderRadius: '9999px',
          backgroundColor: '#fef3c7', color: '#b45309', border: '1px solid #fde68a',
          fontSize: '0.76rem', fontWeight: 700
        }}>
          <Crown size={12} /> Admin
        </span>
      );
    }
    if (role === 'moderator') {
      return (
        <span style={{
          display: 'inline-flex', alignItems: 'center', gap: 5,
          padding: '4px 10px', borderRadius: '9999px',
          backgroundColor: '#e0f2fe', color: '#0369a1', border: '1px solid #bae6fd',
          fontSize: '0.76rem', fontWeight: 700
        }}>
          <Shield size={12} /> Moderator
        </span>
      );
    }
    if (role === 'b2b') {
      return (
        <span style={{
          display: 'inline-flex', alignItems: 'center',
          padding: '4px 10px', borderRadius: '9999px',
          backgroundColor: '#ede9fe', color: '#6d28d9', border: '1px solid #ddd6fe',
          fontSize: '0.76rem', fontWeight: 700
        }}>
          B2B
        </span>
      );
    }
    return (
      <span style={{
        display: 'inline-flex', alignItems: 'center',
        padding: '4px 10px', borderRadius: '9999px',
        backgroundColor: '#f1f5f9', color: '#475569', border: '1px solid #e2e8f0',
        fontSize: '0.76rem', fontWeight: 600
      }}>
        User
      </span>
    );
  };

  return (
    <div style={{
      position: 'fixed',
      top: 0,
      left: 0,
      width: '100vw',
      height: '100vh',
      backgroundColor: '#F8F4F0',
      overflowY: 'auto',
      zIndex: 8500,
      fontFamily: 'var(--font-body)',
      color: '#0f172a'
    }}>
      {/* Top Header Bar */}
      <header style={{
        width: '100%',
        padding: '20px 30px 12px 30px',
        boxSizing: 'border-box',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        position: 'sticky',
        top: 0,
        zIndex: 100,
        backgroundColor: 'rgba(248, 244, 240, 0.94)',
        backdropFilter: 'blur(12px)',
        WebkitBackdropFilter: 'blur(12px)'
      }}>
        <button
          onClick={() => {
            if (window.history.length > 2) navigate(-1);
            else navigate('/');
          }}
          onMouseEnter={() => setIsBackHovered(true)}
          onMouseLeave={() => setIsBackHovered(false)}
          style={{
            height: 40,
            padding: '0 20px',
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            backgroundColor: '#F8F4F0',
            border: '1px solid #e5e0da',
            color: isBackHovered ? '#0ea5e9' : '#334155',
            borderRadius: '9999px',
            fontWeight: 600,
            fontSize: '0.88rem',
            cursor: 'pointer',
            transition: 'color 0.15s ease'
          }}
          title="Back"
        >
          <ArrowLeft size={18} color={isBackHovered ? '#0ea5e9' : '#334155'} />
          <span>Back</span>
        </button>

        <div style={{ display: 'flex', alignItems: 'center', gap: '14px' }}>
          <SnippetsIcon color="#000000" fillColor="#F8F4F0" hoverColor="#0ea5e9" size={22} onClick={() => navigate('/snippets')} />
          <ChatIcon unreadCount={unreadChatCount} color="#000000" fillColor="#F8F4F0" hoverColor="#0ea5e9" size={22} onClick={() => navigate('/chat')} />
          <NotificationIcon unreadCount={0} color="#000000" fillColor="#F8F4F0" hoverColor="#0ea5e9" size={22} />
          <ProfileDropdown user={currentUser} logout={logout} />
        </div>
      </header>

      {/* Main Content Container */}
      <main style={{
        maxWidth: 1120,
        margin: '12px auto 64px auto',
        padding: '0 24px',
        boxSizing: 'border-box',
        display: 'flex',
        flexDirection: 'column',
        gap: '20px'
      }}>
        {/* Page Heading + Stats */}
        <div style={{
          display: 'flex',
          flexWrap: 'wrap',
          alignItems: 'flex-end',
          justifyContent: 'space-between',
          gap: '16px'
        }}>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '10px', marginBottom: '6px' }}>
              <h1 style={{
                margin: 0,
                fontSize: '2rem',
                fontWeight: 800,
                color: '#0f172a',
                letterSpacing: '-0.03em'
              }}>
                Admin Panel
              </h1>
              <RoleBadge role="admin" size="md" />
            </div>
            <p style={{ margin: 0, color: '#64748b', fontSize: '0.94rem' }}>
              Manage user roles, appoint moderators, ban abusive accounts, or delete users. Only verified registered accounts are counted.
            </p>
          </div>

          <div style={{ display: 'flex', gap: '10px', flexWrap: 'wrap' }}>
            <div style={{
              backgroundColor: '#ffffff',
              border: '1px solid #e5e0da',
              borderRadius: '14px',
              padding: '10px 16px',
              display: 'flex',
              alignItems: 'center',
              gap: '10px'
            }}>
              <Users size={18} color="#0ea5e9" />
              <div>
                <div style={{ fontSize: '0.72rem', color: '#64748b', fontWeight: 600 }}>Real Users</div>
                <div style={{ fontSize: '1.05rem', fontWeight: 800, color: '#0f172a' }}>{counts.total}</div>
              </div>
            </div>

            <div style={{
              backgroundColor: '#ffffff',
              border: '1px solid #e5e0da',
              borderRadius: '14px',
              padding: '10px 16px',
              display: 'flex',
              alignItems: 'center',
              gap: '10px'
            }}>
              <Shield size={18} color="#0369a1" />
              <div>
                <div style={{ fontSize: '0.72rem', color: '#64748b', fontWeight: 600 }}>Moderators</div>
                <div style={{ fontSize: '1.05rem', fontWeight: 800, color: '#0369a1' }}>{counts.moderator}</div>
              </div>
            </div>

            <div style={{
              backgroundColor: '#ffffff',
              border: '1px solid #e5e0da',
              borderRadius: '14px',
              padding: '10px 16px',
              display: 'flex',
              alignItems: 'center',
              gap: '10px'
            }}>
              <Crown size={18} color="#b45309" />
              <div>
                <div style={{ fontSize: '0.72rem', color: '#64748b', fontWeight: 600 }}>Admins</div>
                <div style={{ fontSize: '1.05rem', fontWeight: 800, color: '#b45309' }}>{counts.admin}</div>
              </div>
            </div>

            <div style={{
              backgroundColor: '#ffffff',
              border: '1px solid #e5e0da',
              borderRadius: '14px',
              padding: '10px 16px',
              display: 'flex',
              alignItems: 'center',
              gap: '10px'
            }}>
              <Ban size={18} color="#dc2626" />
              <div>
                <div style={{ fontSize: '0.72rem', color: '#64748b', fontWeight: 600 }}>Banned</div>
                <div style={{ fontSize: '1.05rem', fontWeight: 800, color: '#dc2626' }}>{counts.banned || 0}</div>
              </div>
            </div>
          </div>
        </div>

        {/* Toast Banner */}
        {toast.text && (
          <div
            role="status"
            style={{
              padding: '12px 16px',
              borderRadius: '12px',
              backgroundColor: toast.type === 'error' ? '#fef2f2' : '#ecfdf5',
              border: `1px solid ${toast.type === 'error' ? '#fecaca' : '#a7f3d0'}`,
              color: toast.type === 'error' ? '#b91c1c' : '#047857',
              display: 'flex',
              alignItems: 'center',
              gap: '10px',
              fontSize: '0.9rem',
              fontWeight: 600
            }}
          >
            {toast.type === 'error' ? <AlertCircle size={18} /> : <CheckCircle2 size={18} />}
            <span>{toast.text}</span>
          </div>
        )}

        {/* Search & Role Filter Toolbar */}
        <div style={{
          backgroundColor: '#ffffff',
          border: '1px solid #e5e0da',
          borderRadius: '16px',
          padding: '14px 18px',
          display: 'flex',
          flexWrap: 'wrap',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: '12px'
        }}>
          <div style={{
            flex: '1 1 260px',
            display: 'flex',
            alignItems: 'center',
            gap: '10px',
            backgroundColor: '#F8F4F0',
            border: '1px solid #e5e0da',
            borderRadius: '9999px',
            padding: '8px 16px'
          }}>
            <Search size={16} color="#64748b" />
            <input
              type="search"
              value={searchInput}
              onChange={(e) => setSearchInput(e.target.value)}
              placeholder="Search by username or email..."
              aria-label="Search users by username or email"
              style={{
                border: 'none',
                background: 'transparent',
                outline: 'none',
                width: '100%',
                fontSize: '0.9rem',
                color: '#0f172a'
              }}
            />
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
            {ROLE_FILTERS.map((f) => {
              const active = roleFilter === f.id;
              return (
                <button
                  key={f.id}
                  type="button"
                  onClick={() => {
                    setRoleFilter(f.id);
                    setPage(1);
                  }}
                  style={{
                    padding: '7px 15px',
                    borderRadius: '9999px',
                    border: active ? '1px solid #0ea5e9' : '1px solid #e5e0da',
                    backgroundColor: active ? '#0ea5e9' : '#ffffff',
                    color: active ? '#ffffff' : '#475569',
                    fontSize: '0.84rem',
                    fontWeight: 600,
                    cursor: 'pointer',
                    transition: 'all 0.15s ease'
                  }}
                >
                  {f.label}
                </button>
              );
            })}
          </div>
        </div>

        {/* Users Table */}
        {loading ? (
          <div style={{
            backgroundColor: '#ffffff',
            border: '1px solid #e5e0da',
            borderRadius: '16px',
            padding: '64px 20px',
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            gap: '12px',
            color: '#64748b'
          }}>
            <Loader2 size={28} color="#0ea5e9" className="animate-spin" />
            <span style={{ fontSize: '0.92rem', fontWeight: 600 }}>Loading users...</span>
          </div>
        ) : error ? (
          <div style={{
            backgroundColor: '#ffffff',
            border: '1px solid #fecaca',
            borderRadius: '16px',
            padding: '32px 24px',
            textAlign: 'center',
            color: '#b91c1c'
          }}>
            <p style={{ margin: '0 0 14px 0', fontWeight: 600 }}>{error}</p>
            <button
              type="button"
              onClick={fetchUsers}
              style={{
                padding: '8px 20px',
                borderRadius: '9999px',
                border: 'none',
                backgroundColor: '#0ea5e9',
                color: '#ffffff',
                fontWeight: 600,
                cursor: 'pointer'
              }}
            >
              Retry
            </button>
          </div>
        ) : users.length === 0 ? (
          <div style={{
            backgroundColor: '#ffffff',
            border: '1px solid #e5e0da',
            borderRadius: '16px',
            padding: '56px 24px',
            textAlign: 'center',
            color: '#64748b'
          }}>
            <Users size={32} color="#94a3b8" style={{ marginBottom: 10 }} />
            <p style={{ margin: 0, fontWeight: 600, fontSize: '0.96rem', color: '#334155' }}>
              No matching users found
            </p>
            <p style={{ margin: '6px 0 0 0', fontSize: '0.86rem' }}>
              Try adjusting your search query or role filter.
            </p>
          </div>
        ) : (
          <div
            tabIndex={0}
            role="region"
            aria-labelledby={tableCaptionId}
            className="admin-table-wrapper"
          >
            <table className="admin-users-table">
              <caption
                id={tableCaptionId}
                style={{
                  textAlign: 'left',
                  padding: '14px 18px 10px 18px',
                  fontSize: '0.84rem',
                  fontWeight: 600,
                  color: '#64748b',
                  borderBottom: '1px solid #f1ece6',
                  backgroundColor: '#ffffff'
                }}
              >
                Directory: {totalMatching} registered {totalMatching === 1 ? 'user' : 'users'} (scraped reviews excluded)
              </caption>
              <thead>
                <tr>
                  <th scope="col">User</th>
                  <th scope="col">Email</th>
                  <th scope="col">Role &amp; Status</th>
                  <th scope="col">Joined</th>
                  <th scope="col" style={{ textAlign: 'right' }}>Actions</th>
                </tr>
              </thead>
              <tbody>
                {users.map((u) => {
                  const isSelf = currentUser && (u.id === currentUser.id?.toString() || u.id === currentUser._id?.toString());
                  return (
                    <tr key={u.id}>
                      <th scope="row">
                        <div style={{ display: 'flex', alignItems: 'center', gap: '10px', minWidth: 160 }}>
                          {u.profilePic ? (
                            <img
                              src={u.profilePic}
                              alt={u.username}
                              style={{ width: 34, height: 34, borderRadius: '50%', objectFit: 'cover', flexShrink: 0, opacity: u.isBanned ? 0.5 : 1 }}
                            />
                          ) : (
                            <div style={{
                              width: 34,
                              height: 34,
                              borderRadius: '50%',
                              backgroundColor: u.isBanned ? '#94a3b8' : '#0ea5e9',
                              color: '#ffffff',
                              display: 'flex',
                              alignItems: 'center',
                              justifyContent: 'center',
                              fontWeight: 700,
                              fontSize: '0.84rem',
                              flexShrink: 0
                            }}>
                              {u.username?.[0]?.toUpperCase() || 'U'}
                            </div>
                          )}
                          <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                            <span style={{ color: u.isBanned ? '#64748b' : '#0f172a', fontWeight: 700, textDecoration: u.isBanned ? 'line-through' : 'none' }}>
                              @{u.username}
                            </span>
                            {isSelf && (
                              <span style={{
                                fontSize: '0.68rem',
                                fontWeight: 600,
                                color: '#64748b',
                                backgroundColor: '#f1f5f9',
                                padding: '1px 6px',
                                borderRadius: '4px'
                              }}>
                                You
                              </span>
                            )}
                          </div>
                        </div>
                      </th>
                      <td style={{ color: '#475569', fontSize: '0.86rem', wordBreak: 'break-word' }}>
                        {u.email}
                      </td>
                      <td>
                        <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                          {formatRolePill(u.role)}
                          {u.isBanned && (
                            <span
                              title={u.banReason ? `Reason: ${u.banReason}` : 'Banned account'}
                              style={{
                                display: 'inline-flex',
                                alignItems: 'center',
                                gap: 4,
                                padding: '3px 9px',
                                borderRadius: '9999px',
                                backgroundColor: '#fef2f2',
                                color: '#dc2626',
                                border: '1px solid #fecaca',
                                fontSize: '0.72rem',
                                fontWeight: 700
                              }}
                            >
                              <Ban size={11} /> Banned
                            </span>
                          )}
                        </div>
                      </td>
                      <td style={{ color: '#64748b', fontSize: '0.85rem', whiteSpace: 'nowrap' }}>
                        {formatDate(u.createdAt)}
                      </td>
                      <td style={{ textAlign: 'right' }}>
                        {u.role === 'admin' ? (
                          <span style={{ fontSize: '0.78rem', color: '#94a3b8', fontWeight: 500 }}>
                            Protected
                          </span>
                        ) : (
                          <div style={{ display: 'inline-flex', alignItems: 'center', justifyContent: 'flex-end', gap: '6px', flexWrap: 'wrap' }}>
                            {u.role === 'user' && (
                              <button
                                type="button"
                                onClick={() => setPendingAction({ type: 'role', user: u, nextRole: 'moderator' })}
                                style={{
                                  display: 'inline-flex',
                                  alignItems: 'center',
                                  gap: '5px',
                                  padding: '6px 12px',
                                  borderRadius: '9999px',
                                  border: 'none',
                                  backgroundColor: '#0ea5e9',
                                  color: '#ffffff',
                                  fontSize: '0.76rem',
                                  fontWeight: 600,
                                  cursor: 'pointer',
                                  transition: 'background-color 0.15s ease',
                                  whiteSpace: 'nowrap'
                                }}
                                onMouseOver={(e) => e.currentTarget.style.backgroundColor = '#0284c7'}
                                onMouseOut={(e) => e.currentTarget.style.backgroundColor = '#0ea5e9'}
                              >
                                <UserPlus size={13} />
                                <span>Make Mod</span>
                              </button>
                            )}
                            {u.role === 'moderator' && (
                              <button
                                type="button"
                                onClick={() => setPendingAction({ type: 'role', user: u, nextRole: 'user' })}
                                style={{
                                  display: 'inline-flex',
                                  alignItems: 'center',
                                  gap: '5px',
                                  padding: '6px 12px',
                                  borderRadius: '9999px',
                                  border: '1px solid #bae6fd',
                                  backgroundColor: '#f0f9ff',
                                  color: '#0369a1',
                                  fontSize: '0.76rem',
                                  fontWeight: 600,
                                  cursor: 'pointer',
                                  transition: 'all 0.15s ease',
                                  whiteSpace: 'nowrap'
                                }}
                                onMouseOver={(e) => e.currentTarget.style.backgroundColor = '#e0f2fe'}
                                onMouseOut={(e) => e.currentTarget.style.backgroundColor = '#f0f9ff'}
                              >
                                <UserMinus size={13} />
                                <span>Remove Mod</span>
                              </button>
                            )}

                            {!u.isBanned ? (
                              <button
                                type="button"
                                onClick={() => {
                                  setBanReason('');
                                  setPendingAction({ type: 'ban', user: u });
                                }}
                                style={{
                                  display: 'inline-flex',
                                  alignItems: 'center',
                                  gap: '5px',
                                  padding: '6px 12px',
                                  borderRadius: '9999px',
                                  border: '1px solid #fde68a',
                                  backgroundColor: '#fffbeb',
                                  color: '#b45309',
                                  fontSize: '0.76rem',
                                  fontWeight: 600,
                                  cursor: 'pointer',
                                  transition: 'all 0.15s ease',
                                  whiteSpace: 'nowrap'
                                }}
                                onMouseOver={(e) => e.currentTarget.style.backgroundColor = '#fef3c7'}
                                onMouseOut={(e) => e.currentTarget.style.backgroundColor = '#fffbeb'}
                              >
                                <Ban size={13} />
                                <span>Ban</span>
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() => setPendingAction({ type: 'unban', user: u })}
                                style={{
                                  display: 'inline-flex',
                                  alignItems: 'center',
                                  gap: '5px',
                                  padding: '6px 12px',
                                  borderRadius: '9999px',
                                  border: '1px solid #a7f3d0',
                                  backgroundColor: '#ecfdf5',
                                  color: '#047857',
                                  fontSize: '0.76rem',
                                  fontWeight: 600,
                                  cursor: 'pointer',
                                  transition: 'all 0.15s ease',
                                  whiteSpace: 'nowrap'
                                }}
                                onMouseOver={(e) => e.currentTarget.style.backgroundColor = '#d1fae5'}
                                onMouseOut={(e) => e.currentTarget.style.backgroundColor = '#ecfdf5'}
                              >
                                <ShieldCheck size={13} />
                                <span>Unban</span>
                              </button>
                            )}

                            <button
                              type="button"
                              onClick={() => setPendingAction({ type: 'delete', user: u })}
                              title={`Delete @${u.username}`}
                              style={{
                                display: 'inline-flex',
                                alignItems: 'center',
                                gap: '5px',
                                padding: '6px 12px',
                                borderRadius: '9999px',
                                border: '1px solid #fecaca',
                                backgroundColor: '#fef2f2',
                                color: '#dc2626',
                                fontSize: '0.76rem',
                                fontWeight: 600,
                                cursor: 'pointer',
                                transition: 'all 0.15s ease',
                                whiteSpace: 'nowrap'
                              }}
                              onMouseOver={(e) => e.currentTarget.style.backgroundColor = '#fee2e2'}
                              onMouseOut={(e) => e.currentTarget.style.backgroundColor = '#fef2f2'}
                            >
                              <Trash2 size={13} />
                              <span>Delete</span>
                            </button>
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}

        {/* Pagination */}
        {!loading && totalPages > 1 && (
          <div style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            padding: '4px 4px'
          }}>
            <span style={{ fontSize: '0.84rem', color: '#64748b', fontWeight: 500 }}>
              Page {page} of {totalPages}
            </span>
            <div style={{ display: 'flex', gap: '8px' }}>
              <button
                type="button"
                disabled={page <= 1}
                onClick={() => setPage((p) => Math.max(1, p - 1))}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: '4px',
                  padding: '7px 14px',
                  borderRadius: '9999px',
                  border: '1px solid #e5e0da',
                  backgroundColor: '#ffffff',
                  color: page <= 1 ? '#cbd5e1' : '#334155',
                  fontSize: '0.84rem',
                  fontWeight: 600,
                  cursor: page <= 1 ? 'not-allowed' : 'pointer'
                }}
              >
                <ChevronLeft size={15} />
                <span>Previous</span>
              </button>
              <button
                type="button"
                disabled={page >= totalPages}
                onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: '4px',
                  padding: '7px 14px',
                  borderRadius: '9999px',
                  border: '1px solid #e5e0da',
                  backgroundColor: '#ffffff',
                  color: page >= totalPages ? '#cbd5e1' : '#334155',
                  fontSize: '0.84rem',
                  fontWeight: 600,
                  cursor: page >= totalPages ? 'not-allowed' : 'pointer'
                }}
              >
                <span>Next</span>
                <ChevronRight size={15} />
              </button>
            </div>
          </div>
        )}
      </main>

      <ConfirmModal
        isOpen={Boolean(pendingAction)}
        title={modalConfig?.title || ''}
        message={modalConfig?.message || ''}
        confirmText={modalConfig?.confirmText || 'Confirm'}
        variant={modalConfig?.variant || 'primary'}
        isSubmitting={isSubmittingAction}
        onConfirm={handleConfirmAction}
        onCancel={() => {
          if (!isSubmittingAction) {
            setPendingAction(null);
            setBanReason('');
          }
        }}
      >
        {pendingAction?.type === 'ban' && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
            <label
              htmlFor="ban-reason-input"
              style={{ fontSize: '0.78rem', fontWeight: 600, color: '#cbd5e1' }}
            >
              Ban Reason (optional)
            </label>
            <input
              id="ban-reason-input"
              type="text"
              value={banReason}
              onChange={(e) => setBanReason(e.target.value)}
              placeholder="e.g. Spam or fake reviews"
              disabled={isSubmittingAction}
              style={{
                width: '100%',
                boxSizing: 'border-box',
                padding: '10px 14px',
                borderRadius: '12px',
                border: '1px solid rgba(255, 255, 255, 0.14)',
                backgroundColor: '#0f172a',
                color: '#ffffff',
                fontSize: '0.88rem',
                outline: 'none'
              }}
            />
          </div>
        )}
      </ConfirmModal>
    </div>
  );
}
