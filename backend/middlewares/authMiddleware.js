import jwt from 'jsonwebtoken';
import User from '../models/User.js';

const getJwtSecret = () => {
    if (process.env.JWT_SECRET) return process.env.JWT_SECRET;
    console.warn('⚠️ WARNING: JWT_SECRET environment variable is missing. Using default fallback secret key.');
    return 'reviewpedia_default_jwt_secret_key_production_2026';
};

const extractToken = (req) => {
    let token = req.cookies?.token;
    if (!token && req.headers.authorization && req.headers.authorization.startsWith('Bearer ')) {
        token = req.headers.authorization.split(' ')[1];
    }
    return token;
};

/** Resolve live user state from DB so role updates, bans, and deletions take effect immediately. */
const resolveLiveUser = async (decoded) => {
    if (!decoded?.id) return null;
    const dbUser = await User.findById(decoded.id)
        .select('username email role isBanned banReason profilePic totalMediaBytes')
        .lean();
    if (!dbUser) return null;

    return {
        ...decoded,
        id: dbUser._id.toString(),
        _id: dbUser._id,
        username: dbUser.username,
        email: dbUser.email,
        role: dbUser.role,
        isBanned: Boolean(dbUser.isBanned),
        banReason: dbUser.banReason || '',
        profilePic: dbUser.profilePic,
        totalMediaBytes: dbUser.totalMediaBytes || 0
    };
};

export const requireAuth = async (req, res, next) => {
    const token = extractToken(req);

    if (!token) {
        return res.status(401).json({ success: false, error: 'Access denied. No token provided.' });
    }

    try {
        const decoded = jwt.verify(token, getJwtSecret());
        const liveUser = await resolveLiveUser(decoded);
        if (!liveUser) {
            return res.status(401).json({ success: false, error: 'Access denied. User not found.' });
        }
        if (liveUser.isBanned) {
            const msg = liveUser.banReason
                ? `Your account has been banned. Reason: ${liveUser.banReason}`
                : 'Your account has been banned.';
            return res.status(403).json({ success: false, banned: true, error: msg });
        }
        req.user = liveUser;
        next();
    } catch (ex) {
        res.status(401).json({ success: false, error: 'Invalid token.' });
    }
};

export const optionalAuth = async (req, res, next) => {
    const token = extractToken(req);
    if (token) {
        try {
            const decoded = jwt.verify(token, getJwtSecret());
            const liveUser = await resolveLiveUser(decoded);
            if (liveUser?.isBanned) {
                req.bannedInfo = { banned: true, reason: liveUser.banReason || '' };
            } else if (liveUser) {
                req.user = liveUser;
            }
        } catch (ex) {
            // Ignore invalid token for optional auth
        }
    }
    next();
};

/** Requires moderator or admin role; must be chained after requireAuth. */
export const requireMod = (req, res, next) => {
    if (!req.user || !['moderator', 'admin'].includes(req.user.role)) {
        return res.status(403).json({ success: false, error: 'Moderator access required.' });
    }
    next();
};

/** Requires admin role only; must be chained after requireAuth. */
export const requireAdmin = (req, res, next) => {
    if (!req.user || req.user.role !== 'admin') {
        return res.status(403).json({ success: false, error: 'Admin access required.' });
    }
    next();
};
