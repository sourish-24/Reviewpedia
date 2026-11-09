import test from 'node:test';
import assert from 'node:assert/strict';
import { buildWebSocketUrl, WSClient, io, getSocket } from './wsClient.js';
import { setAuthToken, removeAuthToken } from './apiUtils.js';

// Setup Mock Window and LocalStorage for Node testing
class MockLocalStorage {
    constructor() {
        this.store = {};
    }
    getItem(key) {
        return this.store[key] || null;
    }
    setItem(key, value) {
        this.store[key] = String(value);
    }
    removeItem(key) {
        delete this.store[key];
    }
    clear() {
        this.store = {};
    }
}

globalThis.localStorage = new MockLocalStorage();
globalThis.window = {
    location: {
        origin: 'http://localhost:5173',
        protocol: 'http:',
        host: 'localhost:5173',
        hostname: 'localhost'
    }
};

// Mock WebSocket implementation for unit tests
class MockWebSocket {
    static OPEN = 1;
    static CLOSED = 3;

    constructor(url) {
        this.url = url;
        this.readyState = MockWebSocket.OPEN;
        this.sent = [];
        this.onopen = null;
        this.onmessage = null;
        this.onerror = null;
        this.onclose = null;

        // Auto trigger open on next tick
        setTimeout(() => {
            if (this.onopen && this.readyState === MockWebSocket.OPEN) {
                this.onopen();
            }
        }, 10);
    }

    send(data) {
        this.sent.push(data);
    }

    close(code = 1000, reason = '') {
        this.readyState = MockWebSocket.CLOSED;
        if (this.onclose) {
            this.onclose({ code, reason });
        }
    }

    // Test helper to simulate incoming server message
    simulateServerMessage(payload) {
        if (this.onmessage) {
            this.onmessage({ data: typeof payload === 'string' ? payload : JSON.stringify(payload) });
        }
    }

    // Test helper to simulate connection drop
    simulateDrop(reason = 'abnormal') {
        this.readyState = MockWebSocket.CLOSED;
        if (this.onclose) {
            this.onclose({ code: 1006, reason });
        }
    }
}

test('buildWebSocketUrl converts http/https to ws/wss and appends /ws', () => {
    removeAuthToken();

    assert.equal(
        buildWebSocketUrl('http://localhost:8080'),
        'ws://localhost:8080/ws'
    );

    assert.equal(
        buildWebSocketUrl('https://reviewpedia.onrender.com'),
        'wss://reviewpedia.onrender.com/ws'
    );

    assert.equal(
        buildWebSocketUrl('http://localhost:8080/'),
        'ws://localhost:8080/ws'
    );

    assert.equal(
        buildWebSocketUrl('http://localhost:8080/ws'),
        'ws://localhost:8080/ws'
    );

    assert.equal(
        buildWebSocketUrl('https://api.example.com/custom/ws'),
        'wss://api.example.com/custom/ws'
    );
});

test('buildWebSocketUrl attaches auth token query parameter when present', () => {
    setAuthToken('mock-jwt-token-xyz');

    const url = buildWebSocketUrl('http://localhost:8080');
    assert.equal(url, 'ws://localhost:8080/ws?token=mock-jwt-token-xyz');

    const urlWithQuery = buildWebSocketUrl('http://localhost:8080/ws?v=1');
    assert.match(urlWithQuery, /ws:\/\/localhost:8080\/ws\?/);
    assert.match(urlWithQuery, /v=1/);
    assert.match(urlWithQuery, /token=mock-jwt-token-xyz/);

    removeAuthToken();
});

test('WSClient connects and triggers connect event', async () => {
    const client = new WSClient('http://localhost:8080', {
        WebSocket: MockWebSocket
    });

    let connectCalled = false;
    client.on('connect', () => {
        connectCalled = true;
    });

    client.connect();

    await new Promise(resolve => setTimeout(resolve, 30));

    assert.equal(connectCalled, true);
    assert.equal(client.connected, true);

    client.close();
    assert.equal(client.connected, false);
});

test('WSClient handles incoming envelope frames and triggers event listeners', async () => {
    const client = new WSClient('http://localhost:8080', {
        WebSocket: MockWebSocket
    });
    client.connect();
    await new Promise(resolve => setTimeout(resolve, 30));

    let receivedMsg = null;
    let messagesReadConvo = null;
    let deletedMsgId = null;

    client.on('receive_message', (msg) => {
        receivedMsg = msg;
    });

    client.on('messages_read', ({ conversationId }) => {
        messagesReadConvo = conversationId;
    });

    client.on('message_deleted', ({ messageId }) => {
        deletedMsgId = messageId;
    });

    // Simulate backend hub frames
    client.ws.simulateServerMessage({
        event: 'receive_message',
        data: { _id: 'm123', conversationId: 'c456', content: 'Hello Go backend!' }
    });

    client.ws.simulateServerMessage({
        event: 'messages_read',
        data: { conversationId: 'c456' }
    });

    client.ws.simulateServerMessage({
        event: 'message_deleted',
        data: { messageId: 'm123', conversationId: 'c456' }
    });

    assert.deepEqual(receivedMsg, { _id: 'm123', conversationId: 'c456', content: 'Hello Go backend!' });
    assert.equal(messagesReadConvo, 'c456');
    assert.equal(deletedMsgId, 'm123');

    // Test .off() unregistration
    let callCount = 0;
    const testHandler = () => { callCount++; };
    client.on('test_event', testHandler);
    client.ws.simulateServerMessage({ event: 'test_event', data: 1 });
    assert.equal(callCount, 1);

    client.off('test_event', testHandler);
    client.ws.simulateServerMessage({ event: 'test_event', data: 2 });
    assert.equal(callCount, 1);

    client.close();
});

test('WSClient safely handles emit("join") and sends regular events', async () => {
    const client = new WSClient('http://localhost:8080', {
        WebSocket: MockWebSocket
    });
    client.connect();
    await new Promise(resolve => setTimeout(resolve, 30));

    // emit('join') should be a safe no-op
    client.emit('join', 'user123');
    assert.equal(client.ws.sent.length, 0);

    // emit other event should send JSON frame
    client.emit('ping', { text: 'ping' });
    assert.equal(client.ws.sent.length, 1);
    assert.equal(client.ws.sent[0], JSON.stringify({ event: 'ping', data: { text: 'ping' } }));

    client.close();
});

test('WSClient schedules reconnect on unexpected close', async () => {
    let reconnectAttempts = 0;
    class TrackingMockWebSocket extends MockWebSocket {
        constructor(url) {
            super(url);
            reconnectAttempts++;
        }
    }

    const client = new WSClient('http://localhost:8080', {
        WebSocket: TrackingMockWebSocket,
        minReconnectDelay: 20,
        maxReconnectDelay: 50,
        backoffMultiplier: 1.5
    });

    let disconnected = false;
    client.on('disconnect', () => {
        disconnected = true;
    });

    client.connect();
    await new Promise(resolve => setTimeout(resolve, 30));
    assert.equal(reconnectAttempts, 1);
    assert.equal(client.connected, true);

    // Simulate unexpected network drop
    client.ws.simulateDrop();
    assert.equal(client.connected, false);
    assert.equal(disconnected, true);

    // Wait for backoff reconnect (minReconnectDelay: 20ms)
    await new Promise(resolve => setTimeout(resolve, 60));
    assert.equal(reconnectAttempts >= 2, true);

    // Clean close stops reconnection
    client.close();
    const finalAttempts = reconnectAttempts;
    await new Promise(resolve => setTimeout(resolve, 60));
    assert.equal(reconnectAttempts, finalAttempts);
});

test('io and getSocket exports function correctly', async () => {
    const socket = io('http://localhost:8080', {
        WebSocket: MockWebSocket
    });
    assert.ok(socket);
    assert.equal(typeof socket.on, 'function');
    assert.equal(typeof socket.off, 'function');
    assert.equal(typeof socket.emit, 'function');
    assert.equal(typeof socket.close, 'function');
    assert.equal(typeof socket.disconnect, 'function');
    assert.equal('connected' in socket, true);

    socket.close();

    const shared = getSocket('http://localhost:8080', {
        WebSocket: MockWebSocket
    });
    assert.ok(shared);
    shared.close();
});
