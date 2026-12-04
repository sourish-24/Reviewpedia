/**
 * IP-based approximate geolocation utility.
 * Extracts the client's public IP from reverse-proxy headers and resolves
 * city-level coordinates without requiring browser GPS permissions.
 */

const isPrivateOrLoopbackIp = (ip) => {
    if (!ip) return true;
    const clean = ip.replace(/^::ffff:/i, '').trim();
    if (
        clean === '127.0.0.1' ||
        clean === '::1' ||
        clean === 'localhost' ||
        clean.startsWith('10.') ||
        clean.startsWith('192.168.') ||
        clean.startsWith('fc') ||
        clean.startsWith('fd') ||
        clean.startsWith('fe80:')
    ) {
        return true;
    }
    if (clean.startsWith('172.')) {
        const secondOctet = parseInt(clean.split('.')[1], 10);
        if (secondOctet >= 16 && secondOctet <= 31) return true;
    }
    return false;
};

export const extractClientIp = (req) => {
    const forwarded = req?.headers?.['x-forwarded-for'];
    if (typeof forwarded === 'string' && forwarded.length > 0) {
        const parts = forwarded.split(',').map((p) => p.trim()).filter(Boolean);
        const publicIp = parts.find((p) => !isPrivateOrLoopbackIp(p));
        if (publicIp) return publicIp;
        if (parts[0]) return parts[0];
    }
    const realIp = req?.headers?.['x-real-ip'];
    if (typeof realIp === 'string' && realIp.trim()) {
        return realIp.trim();
    }
    return req?.ip || req?.socket?.remoteAddress || '';
};

const fetchWithTimeout = async (url, timeoutMs = 4000) => {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
        const res = await fetch(url, { signal: controller.signal });
        if (!res.ok) return null;
        return await res.json();
    } catch {
        return null;
    } finally {
        clearTimeout(timer);
    }
};

/**
 * Resolves approximate city-level coordinates and metadata from the request's IP address.
 * Falls back across multiple providers and returns null if all lookups fail.
 */
export const getApproxLocationByIp = async (req) => {
    const rawIp = extractClientIp(req);
    const cleanIp = rawIp.replace(/^::ffff:/i, '').trim();
    const useSelfLookup = !cleanIp || isPrivateOrLoopbackIp(cleanIp);

    const ipwhoUrl = useSelfLookup
        ? 'https://ipwho.is/'
        : `https://ipwho.is/${encodeURIComponent(cleanIp)}`;
    const ipwho = await fetchWithTimeout(ipwhoUrl);
    if (ipwho && ipwho.success !== false && typeof ipwho.latitude === 'number' && typeof ipwho.longitude === 'number') {
        return {
            lat: ipwho.latitude,
            lng: ipwho.longitude,
            city: ipwho.city || ipwho.region || 'Local',
            region: ipwho.region || '',
            country: ipwho.country || '',
            accuracy: 'approximate',
            source: 'ip'
        };
    }

    const geojsUrl = useSelfLookup
        ? 'https://get.geojs.io/v1/ip/geo.json'
        : `https://get.geojs.io/v1/ip/geo/${encodeURIComponent(cleanIp)}.json`;
    const geojs = await fetchWithTimeout(geojsUrl);
    if (geojs && geojs.latitude && geojs.longitude) {
        const lat = parseFloat(geojs.latitude);
        const lng = parseFloat(geojs.longitude);
        if (!Number.isNaN(lat) && !Number.isNaN(lng)) {
            return {
                lat,
                lng,
                city: geojs.city || geojs.region || 'Local',
                region: geojs.region || '',
                country: geojs.country || '',
                accuracy: 'approximate',
                source: 'ip'
            };
        }
    }

    return null;
};
