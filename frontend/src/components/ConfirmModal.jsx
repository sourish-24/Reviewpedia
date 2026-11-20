import React, { useEffect, useId, useRef } from 'react';
import { AlertCircle, Shield, Ban, CheckCircle2 } from 'lucide-react';

const VARIANT_CONFIG = {
    danger: {
        accentColor: '#ef4444',
        accentHover: '#dc2626',
        iconBg: 'rgba(239, 68, 68, 0.15)',
        Icon: AlertCircle
    },
    warning: {
        accentColor: '#f59e0b',
        accentHover: '#d97706',
        iconBg: 'rgba(245, 158, 11, 0.16)',
        Icon: Ban
    },
    success: {
        accentColor: '#10b981',
        accentHover: '#059669',
        iconBg: 'rgba(16, 185, 129, 0.16)',
        Icon: CheckCircle2
    },
    primary: {
        accentColor: '#0ea5e9',
        accentHover: '#0284c7',
        iconBg: 'rgba(14, 165, 233, 0.16)',
        Icon: Shield
    }
};

export default function ConfirmModal({
    isOpen,
    title,
    message,
    onConfirm,
    onCancel,
    confirmText = 'Confirm Delete',
    variant = 'danger',
    isSubmitting = false,
    children = null
}) {
    const dialogRef = useRef(null);
    const titleId = useId();
    const { accentColor, accentHover, iconBg, Icon } = VARIANT_CONFIG[variant] || VARIANT_CONFIG.danger;

    useEffect(() => {
        const dialog = dialogRef.current;
        if (!dialog) return;

        if (isOpen && !dialog.open) {
            dialog.returnValue = '';
            dialog.showModal();
        } else if (!isOpen && dialog.open) {
            dialog.close();
        }
    }, [isOpen]);

    const handleDialogClose = () => {
        const dialog = dialogRef.current;
        if (dialog) {
            dialog.returnValue = '';
        }
        if (isOpen && onCancel) {
            onCancel();
        }
    };

    const handleCancelEvent = (e) => {
        if (isSubmitting) {
            e.preventDefault();
        }
    };

    return (
        <dialog
            ref={dialogRef}
            className="rp-modal-dialog"
            aria-labelledby={titleId}
            closedby={isSubmitting ? 'none' : 'closerequest'}
            onClose={handleDialogClose}
            onCancel={handleCancelEvent}
        >
            <div style={{
                background: '#161E2E',
                borderRadius: '24px',
                padding: '28px',
                width: '100%',
                boxShadow: 'none',
                border: '1px solid rgba(255, 255, 255, 0.1)',
                color: '#ffffff',
                fontFamily: 'var(--font-body)',
                boxSizing: 'border-box'
            }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: '12px', marginBottom: '16px', color: accentColor }}>
                    <div style={{ width: '40px', height: '40px', borderRadius: '50%', backgroundColor: iconBg, display: 'flex', alignItems: 'center', justifyContent: 'center', flexShrink: 0 }}>
                        <Icon size={20} color={accentColor} />
                    </div>
                    <h3 id={titleId} style={{ margin: 0, fontSize: '1.25rem', color: '#ffffff', fontFamily: 'var(--font-display)', fontWeight: 600 }}>{title}</h3>
                </div>

                <p style={{ margin: children ? '0 0 16px 0' : '0 0 24px 0', color: '#94a3b8', lineHeight: 1.6, fontSize: '0.92rem' }}>
                    {message}
                </p>

                {children && (
                    <div style={{ marginBottom: '22px' }}>
                        {children}
                    </div>
                )}

                <div style={{ display: 'flex', gap: '12px', alignItems: 'center' }}>
                    <button
                        type="button"
                        autoFocus
                        disabled={isSubmitting}
                        onClick={onCancel}
                        style={{
                            flex: 1,
                            background: '#161E2E',
                            border: '1px solid rgba(255, 255, 255, 0.12)',
                            color: '#ffffff',
                            padding: '10px 20px',
                            borderRadius: '9999px',
                            cursor: isSubmitting ? 'not-allowed' : 'pointer',
                            fontWeight: 600,
                            fontSize: '0.88rem',
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'center',
                            transition: 'color 0.2s'
                        }}
                        onMouseOver={(e) => { if (!isSubmitting) e.currentTarget.style.color = accentColor; }}
                        onMouseOut={(e) => e.currentTarget.style.color = '#ffffff'}
                    >
                        Cancel
                    </button>
                    <button
                        type="button"
                        disabled={isSubmitting}
                        onClick={onConfirm}
                        style={{
                            flex: 1,
                            background: accentColor,
                            border: 'none',
                            color: '#ffffff',
                            padding: '10px 20px',
                            borderRadius: '9999px',
                            cursor: isSubmitting ? 'not-allowed' : 'pointer',
                            opacity: isSubmitting ? 0.7 : 1,
                            fontWeight: 600,
                            fontSize: '0.88rem',
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'center',
                            transition: 'background-color 0.2s'
                        }}
                        onMouseOver={(e) => { if (!isSubmitting) e.currentTarget.style.backgroundColor = accentHover; }}
                        onMouseOut={(e) => e.currentTarget.style.backgroundColor = accentColor}
                    >
                        {isSubmitting ? 'Processing...' : confirmText}
                    </button>
                </div>
            </div>
        </dialog>
    );
}
