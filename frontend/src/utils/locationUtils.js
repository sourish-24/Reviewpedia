/**
 * Unified Location Detection Utility
 *
 * Strategy (matching Reddit / Gemini behavior):
 * 1. If browser location access is granted -> uses browser Geolocation API for precise current location.
 * 2. If browser location is denied, unavailable, or not yet allowed -> automatically falls back to
 *    IP-based approximate geolocation (city/area level).
 * 3. Supports explicit 'approximate' mode for privacy-preserving review posting without triggering GPS prompts.
 */

const APPROX_CACHE_KEY = 'approxLoc';
const APPROX_CACHE_TTL_MS = 15 * 60 * 1000; // 15 minutes

let memoryApproxCache = null;
let inFlightIpPromise = null;

const fetchJsonWithTimeout = async (url, timeoutMs = 4500) => {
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

const readCachedApprox = () => {
    if (memoryApproxCache && Date.now() - memoryApproxCache.timestamp < APPROX_CACHE_TTL_MS) {
        return memoryApproxCache.data;
    }
    try {
        const raw = sessionStorage.getItem(APPROX_CACHE_KEY);
        if (raw) {
            const parsed = JSON.parse(raw);
            if (parsed?.data && Date.now() - parsed.timestamp < APPROX_CACHE_TTL_MS) {
                memoryApproxCache = parsed;
                return parsed.data;
            }
        }
    } catch {
        // Ignore storage access errors
    }
    return null;
};

const writeCachedApprox = (data) => {
    const entry = { data, timestamp: Date.now() };
    memoryApproxCache = entry;
    try {
        sessionStorage.setItem(APPROX_CACHE_KEY, JSON.stringify(entry));
    } catch {
        // Ignore storage quota errors
    }
};

/**
 * Resolves approximate city-level location from the user's public IP address.
 */
export const getIpApproxLocation = async (force = false) => {
    if (!force) {
        const cached = readCachedApprox();
        if (cached) return cached;
    }

    if (inFlightIpPromise) return inFlightIpPromise;

    inFlightIpPromise = (async () => {
        try {
            // 1. ipwho.is (HTTPS, CORS-enabled, accurate city + coords)
            const ipwho = await fetchJsonWithTimeout('https://ipwho.is/');
            if (ipwho && ipwho.success !== false && typeof ipwho.latitude === 'number' && typeof ipwho.longitude === 'number') {
                const loc = {
                    lat: ipwho.latitude,
                    lng: ipwho.longitude,
                    city: ipwho.city || ipwho.region || 'Local',
                    region: ipwho.region || '',
                    country: ipwho.country || '',
                    accuracy: 'approximate',
                    source: 'ip'
                };
                writeCachedApprox(loc);
                return loc;
            }

            // 2. GeoJS fallback (HTTPS, CORS-enabled)
            const geojs = await fetchJsonWithTimeout('https://get.geojs.io/v1/ip/geo.json');
            if (geojs && geojs.latitude && geojs.longitude) {
                const lat = parseFloat(geojs.latitude);
                const lng = parseFloat(geojs.longitude);
                if (!Number.isNaN(lat) && !Number.isNaN(lng)) {
                    const loc = {
                        lat,
                        lng,
                        city: geojs.city || geojs.region || 'Local',
                        region: geojs.region || '',
                        country: geojs.country || '',
                        accuracy: 'approximate',
                        source: 'ip'
                    };
                    writeCachedApprox(loc);
                    return loc;
                }
            }

            // 3. Backend IP lookup fallback (in case browser blocks third-party geo APIs)
            const API_URL = import.meta.env.VITE_API_URL || '';
            const backendRes = await fetchJsonWithTimeout(`${API_URL}/api/location/approx`);
            if (backendRes?.success && backendRes.location && typeof backendRes.location.lat === 'number') {
                writeCachedApprox(backendRes.location);
                return backendRes.location;
            }

            return null;
        } finally {
            inFlightIpPromise = null;
        }
    })();

    return inFlightIpPromise;
};

/**
 * Checks browser Geolocation permission status cleanly.
 * @returns {Promise<'granted' | 'prompt' | 'denied' | 'unknown'>}
 */
export const getGeolocationPermissionState = async () => {
    if (typeof navigator === 'undefined' || !navigator.geolocation) return 'denied';
    if (!navigator.permissions?.query) return 'unknown';
    try {
        const status = await navigator.permissions.query({ name: 'geolocation' });
        return status.state || 'unknown';
    } catch {
        return 'unknown';
    }
};

/**
 * Requests the browser's exact current location.
 * Tries high-accuracy GPS first, falls back to standard Wi-Fi positioning on timeout/unavailable,
 * and rejects immediately if permission is denied.
 */
export const getBrowserExactLocation = () => {
    return new Promise((resolve, reject) => {
        if (typeof navigator === 'undefined' || !navigator.geolocation) {
            reject(Object.assign(new Error('Geolocation not supported'), { code: 2 }));
            return;
        }

        navigator.geolocation.getCurrentPosition(
            (pos) => {
                resolve({
                    lat: pos.coords.latitude,
                    lng: pos.coords.longitude,
                    accuracyMeters: pos.coords.accuracy,
                    accuracy: 'accurate',
                    source: 'gps'
                });
            },
            (err) => {
                // Code 1 = PERMISSION_DENIED -> fail immediately without waiting on fallback
                if (err && err.code === 1) {
                    reject(err);
                    return;
                }
                navigator.geolocation.getCurrentPosition(
                    (pos2) => {
                        resolve({
                            lat: pos2.coords.latitude,
                            lng: pos2.coords.longitude,
                            accuracyMeters: pos2.coords.accuracy,
                            accuracy: 'accurate',
                            source: 'gps'
                        });
                    },
                    (err2) => reject(err2),
                    { enableHighAccuracy: false, timeout: 5000, maximumAge: 60000 }
                );
            },
            { enableHighAccuracy: true, timeout: 5000, maximumAge: 30000 }
        );
    });
};

/**
 * Coarsens coordinates to ~1.1 km precision when approximate location is requested
 * and IP geolocation is unavailable.
 */
export const coarsenCoordinates = (lat, lng) => ({
    lat: Math.round(lat * 100) / 100,
    lng: Math.round(lng * 100) / 100
});

/**
 * Best-effort city lookup for precise GPS coordinates (never throws, fast timeout).
 */
export const reverseGeocodeCity = async (lat, lng) => {
    const data = await fetchJsonWithTimeout(
        `https://api.bigdatacloud.net/data/reverse-geocode-client?latitude=${encodeURIComponent(lat)}&longitude=${encodeURIComponent(lng)}&localityLanguage=en`,
        2000
    );
    if (data) {
        return data.city || data.locality || data.principalSubdivision || null;
    }
    return null;
};

/**
 * Unified location resolver:
 * - If preferAccurate is false: returns IP-based approximate location (no GPS prompt).
 * - If preferAccurate is true: uses browser geolocation when allowed; otherwise falls back to IP-based approximate location automatically.
 */
export const resolveUserLocation = async ({ preferAccurate = true, allowPrompt = true } = {}) => {
    if (!preferAccurate) {
        const ipLoc = await getIpApproxLocation();
        if (ipLoc) return ipLoc;

        const storedUserLoc = readStoredUserLoc();
        if (storedUserLoc) {
            const coarse = coarsenCoordinates(storedUserLoc[0], storedUserLoc[1]);
            return { ...coarse, city: 'Local', accuracy: 'approximate', source: 'fallback' };
        }
        return { lat: 28.7041, lng: 77.1025, city: 'Local', accuracy: 'approximate', source: 'fallback' };
    }

    const permState = await getGeolocationPermissionState();
    const shouldSkipGps = permState === 'denied' || (permState === 'prompt' && !allowPrompt);

    if (!shouldSkipGps) {
        try {
            const exact = await getBrowserExactLocation();
            return exact;
        } catch (err) {
            const ipLoc = await getIpApproxLocation();
            if (ipLoc) {
                return { ...ipLoc, permissionDenied: err?.code === 1 };
            }
            const storedUserLoc = readStoredUserLoc();
            if (storedUserLoc) {
                return {
                    lat: storedUserLoc[0],
                    lng: storedUserLoc[1],
                    city: 'Local',
                    accuracy: 'approximate',
                    source: 'fallback',
                    permissionDenied: err?.code === 1
                };
            }
            return {
                lat: 28.7041,
                lng: 77.1025,
                city: 'Local',
                accuracy: 'approximate',
                source: 'fallback',
                permissionDenied: err?.code === 1
            };
        }
    }

    const ipLoc = await getIpApproxLocation();
    if (ipLoc) {
        return { ...ipLoc, permissionDenied: permState === 'denied' };
    }

    return {
        lat: 28.7041,
        lng: 77.1025,
        city: 'Local',
        accuracy: 'approximate',
        source: 'fallback',
        permissionDenied: permState === 'denied'
    };
};

const readStoredUserLoc = () => {
    try {
        const raw = sessionStorage.getItem('userLoc');
        if (raw) {
            const parsed = JSON.parse(raw);
            if (Array.isArray(parsed) && parsed.length === 2 && typeof parsed[0] === 'number' && typeof parsed[1] === 'number') {
                return parsed;
            }
        }
    } catch {
        // Ignore storage errors
    }
    return null;
};
