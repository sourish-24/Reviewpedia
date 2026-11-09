import { getAuthToken } from './apiUtils.js';

/**
 * Builds a valid WebSocket URL (ws:// or wss://) pointing to /ws
 * with JWT authentication query parameter (?token=<token>).
 *
 * @param {string} [rawUrl] - Base URL (e.g. http://localhost:8080 or https://reviewpedia.onrender.com)
 * @returns {string} Fully qualified ws:// or wss:// URL
 */
export function buildWebSocketUrl(rawUrl) {
    let base = rawUrl || '';

    // Handle relative URLs or empty strings in browser environment
    if (!base && typeof window !== 'undefined') {
        base = window.location.origin;
    } else if (typeof window !== 'undefined' && base.startsWith('/')) {
        base = `${window.location.origin}${base}`;
    }

    if (!base) {
        base = 'http://localhost:8080';
    }

    // Convert http/https to ws/wss
    let isSecure = false;
    let normalized = base;

    if (normalized.startsWith('wss://')) {
        isSecure = true;
    } else if (normalized.startsWith('ws://')) {
        isSecure = false;
    } else if (normalized.startsWith('https://')) {
        isSecure = true;
        normalized = 'wss://' + normalized.slice(8);
    } else if (normalized.startsWith('http://')) {
        isSecure = false;
        normalized = 'ws://' + normalized.slice(7);
    } else if (normalized.startsWith('//')) {
        isSecure = typeof window !== 'undefined' && window.location.protocol === 'https:';
        normalized = (isSecure ? 'wss:' : 'ws:') + normalized;
    } else {
        // Fallback for hostnames without scheme (e.g. localhost:8080)
        isSecure = typeof window !== 'undefined' && window.location.protocol === 'https:';
        normalized = (isSecure ? 'wss://' : 'ws://') + normalized;
    }

    // Parse URL to properly manage path and query params
    try {
        const tempHttpUrl = normalized.replace(/^wss:\/\//, 'https://').replace(/^ws:\/\//, 'http://');
        const parsed = new URL(tempHttpUrl);

        let pathname = parsed.pathname || '/';
        // Ensure path ends with /ws
        if (!pathname.endsWith('/ws')) {
            pathname = pathname.replace(/\/+$/, '') + '/ws';
        }
        parsed.pathname = pathname;

        const token = getAuthToken();
        if (token) {
            parsed.searchParams.set('token', token);
        }

        const finalHttp = parsed.toString();
        return isSecure
            ? finalHttp.replace(/^https:\/\//, 'wss://')
            : finalHttp.replace(/^http:\/\//, 'ws://');
    } catch {
        // Fallback in case URL parsing fails
        let clean = normalized.replace(/\/+$/, '');
        if (!clean.endsWith('/ws')) {
            clean += '/ws';
        }
        const token = getAuthToken();
        if (token) {
            const sep = clean.includes('?') ? '&' : '?';
            clean += `${sep}token=${encodeURIComponent(token)}`;
        }
        return clean;
    }
}

/**
 * Drop-in native WebSocket client mimicking socket.io-client API.
 */
export class WSClient {
    constructor(url, options = {}) {
        this.rawUrl = url;
        this.options = options;
        this.listeners = new Map();
        this.reconnectAttempts = 0;
        this.reconnectTimer = null;
        this.isManuallyClosed = false;
        this.connected = false;
        this.ws = null;

        // Reconnection configuration
        this.minReconnectDelay = options.minReconnectDelay || 1000;
        this.maxReconnectDelay = options.maxReconnectDelay || 30000;
        this.backoffMultiplier = options.backoffMultiplier || 1.5;

        // Allow custom WebSocket constructor injection (useful for tests/node)
        this.WebSocketClass = options.WebSocket || (typeof WebSocket !== 'undefined' ? WebSocket : null);
    }

    connect() {
        if (this.isManuallyClosed) {
            this.isManuallyClosed = false;
        }

        if (this.reconnectTimer) {
            clearTimeout(this.reconnectTimer);
            this.reconnectTimer = null;
        }

        if (!this.WebSocketClass) {
            // Environment without WebSocket support (e.g. SSR or Node without polyfill)
            return this;
        }

        const wsUrl = buildWebSocketUrl(this.rawUrl);

        try {
            this.ws = new this.WebSocketClass(wsUrl);
        } catch (err) {
            console.error('[wsClient] WebSocket initialization error:', err);
            this._scheduleReconnect();
            return this;
        }

        this.ws.onopen = () => {
            this.connected = true;
            this.reconnectAttempts = 0;
            this._emitLocal('connect');
        };

        this.ws.onmessage = (event) => {
            this._handleMessage(event.data);
        };

        this.ws.onerror = (err) => {
            this._emitLocal('error', err);
        };

        this.ws.onclose = (event) => {
            const wasConnected = this.connected;
            this.connected = false;
            if (wasConnected) {
                this._emitLocal('disconnect', event?.reason || 'transport close');
            }
            if (!this.isManuallyClosed) {
                this._scheduleReconnect();
            }
        };

        return this;
    }

    _handleMessage(rawData) {
        if (typeof rawData !== 'string') {
            this._emitLocal('message', rawData);
            return;
        }

        try {
            const parsed = JSON.parse(rawData);
            if (parsed && typeof parsed === 'object' && typeof parsed.event === 'string') {
                this._emitLocal(parsed.event, parsed.data);
            } else {
                this._emitLocal('message', parsed);
            }
        } catch {
            this._emitLocal('message', rawData);
        }
    }

    _scheduleReconnect() {
        if (this.isManuallyClosed || this.reconnectTimer) {
            return;
        }

        // Exponential backoff: minDelay * (multiplier ^ attempts) capped at maxDelay
        const delay = Math.min(
            this.minReconnectDelay * Math.pow(this.backoffMultiplier, this.reconnectAttempts),
            this.maxReconnectDelay
        );
        this.reconnectAttempts++;

        this.reconnectTimer = setTimeout(() => {
            this.reconnectTimer = null;
            if (!this.isManuallyClosed) {
                this.connect();
            }
        }, delay);
    }

    on(event, handler) {
        if (typeof handler !== 'function') return this;
        if (!this.listeners.has(event)) {
            this.listeners.set(event, new Set());
        }
        this.listeners.get(event).add(handler);
        return this;
    }

    off(event, handler) {
        if (!this.listeners.has(event)) return this;
        if (handler) {
            this.listeners.get(event).delete(handler);
            if (this.listeners.get(event).size === 0) {
                this.listeners.delete(event);
            }
        } else {
            this.listeners.delete(event);
        }
        return this;
    }

    removeListener(event, handler) {
        return this.off(event, handler);
    }

    removeAllListeners(event) {
        if (event) {
            this.listeners.delete(event);
        } else {
            this.listeners.clear();
        }
        return this;
    }

    emit(event, data) {
        // Backend Go WebSocket hub authenticates user via handshake query token ?token=
        // 'join' event is a safe no-op since user is already authenticated upon handshake
        if (event === 'join') {
            return this;
        }

        if (this.ws && this.ws.readyState === (this.WebSocketClass?.OPEN ?? 1)) {
            try {
                this.ws.send(JSON.stringify({ event, data }));
            } catch (err) {
                console.error('[wsClient] Failed to send WebSocket message:', err);
            }
        }
        return this;
    }

    close() {
        this.isManuallyClosed = true;

        if (this.reconnectTimer) {
            clearTimeout(this.reconnectTimer);
            this.reconnectTimer = null;
        }

        if (this.ws) {
            // Null out callbacks to prevent reconnect on clean manual close
            this.ws.onopen = null;
            this.ws.onclose = null;
            this.ws.onerror = null;
            this.ws.onmessage = null;
            try {
                this.ws.close();
            } catch (_) {}
            this.ws = null;
        }

        if (this.connected) {
            this.connected = false;
            this._emitLocal('disconnect', 'io client disconnect');
        }

        return this;
    }

    disconnect() {
        return this.close();
    }

    _emitLocal(event, ...args) {
        const handlers = this.listeners.get(event);
        if (!handlers || handlers.size === 0) return;
        Array.from(handlers).forEach(handler => {
            try {
                handler(...args);
            } catch (err) {
                console.error(`[wsClient] Error in "${event}" listener:`, err);
            }
        });
    }
}

/**
 * Socket.io-compatible drop-in entry point
 */
export function io(url, options) {
    const client = new WSClient(url, options);
    client.connect();
    return client;
}

let defaultSocket = null;

/**
 * Returns a shared or newly created socket instance
 */
export function getSocket(url, options) {
    if (!defaultSocket || defaultSocket.isManuallyClosed) {
        defaultSocket = io(url, options);
    }
    return defaultSocket;
}

export default io;
