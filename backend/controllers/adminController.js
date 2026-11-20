import mongoose from 'mongoose';
import User from '../models/User.js';
import { deleteUserCascade } from '../services/authService.js';

const REAL_ACCOUNT_FILTER = { email: { $exists: true, $ne: '' } };

/**
 * GET /api/admin/users
 * Returns paginated list of real registered accounts only (scraped reviews are excluded).
 */
export const listUsers = async (req, res, next) => {
    try {
        const { search = '', role = 'all', page = 1, limit = 15 } = req.query;

        const pageNum = Math.max(1, parseInt(page, 10) || 1);
        const limitNum = Math.min(100, Math.max(1, parseInt(limit, 10) || 15));
        const skip = (pageNum - 1) * limitNum;

        const filter = { ...REAL_ACCOUNT_FILTER };
        if (search && search.trim()) {
            const escaped = search.trim().replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
            const regex = new RegExp(escaped, 'i');
            filter.$or = [{ username: regex }, { email: regex }];
        }

        if (role === 'banned') {
            filter.isBanned = true;
        } else if (role && role !== 'all' && ['user', 'moderator', 'admin', 'b2b'].includes(role)) {
            filter.role = role;
        }

        const [users, total, roleGroups, bannedCount] = await Promise.all([
            User.find(filter)
                .select('_id username email role isBanned banReason bannedAt profilePic createdAt')
                .sort({ createdAt: -1 })
                .skip(skip)
                .limit(limitNum)
                .lean(),
            User.countDocuments(filter),
            User.aggregate([
                { $match: REAL_ACCOUNT_FILTER },
                { $group: { _id: '$role', count: { $sum: 1 } } }
            ]),
            User.countDocuments({ ...REAL_ACCOUNT_FILTER, isBanned: true })
        ]);

        const counts = { total: 0, user: 0, moderator: 0, admin: 0, b2b: 0, banned: bannedCount || 0 };
        roleGroups.forEach((g) => {
            if (g._id && Object.prototype.hasOwnProperty.call(counts, g._id)) {
                counts[g._id] = g.count;
            }
            counts.total += g.count;
        });

        const formattedUsers = users.map((u) => ({
            ...u,
            id: u._id.toString(),
            isBanned: Boolean(u.isBanned)
        }));

        res.json({
            success: true,
            users: formattedUsers,
            total,
            page: pageNum,
            totalPages: Math.max(1, Math.ceil(total / limitNum)),
            counts
        });
    } catch (err) {
        next(err);
    }
};

/**
 * PATCH /api/admin/users/:id/role
 * Promotes a user to moderator or demotes a moderator back to user.
 */
export const setUserRole = async (req, res, next) => {
    try {
        const { id } = req.params;
        const { role } = req.body;

        if (!mongoose.Types.ObjectId.isValid(id)) {
            return res.status(400).json({ success: false, error: 'Invalid user ID.' });
        }

        if (!['moderator', 'user'].includes(role)) {
            return res.status(400).json({ success: false, error: 'Role must be either "moderator" or "user".' });
        }

        const targetUser = await User.findById(id).select('-password');
        if (!targetUser) {
            return res.status(404).json({ success: false, error: 'User not found.' });
        }

        if (targetUser._id.toString() === req.user.id.toString()) {
            return res.status(403).json({ success: false, error: 'You cannot change your own role.' });
        }

        if (targetUser.role === 'admin') {
            return res.status(403).json({ success: false, error: "Cannot change another admin's role." });
        }

        targetUser.role = role;
        await targetUser.save();

        res.json({
            success: true,
            user: {
                id: targetUser._id.toString(),
                _id: targetUser._id,
                username: targetUser.username,
                email: targetUser.email,
                role: targetUser.role,
                isBanned: Boolean(targetUser.isBanned),
                profilePic: targetUser.profilePic,
                createdAt: targetUser.createdAt
            },
            message: role === 'moderator'
                ? `${targetUser.username} has been promoted to Moderator.`
                : `${targetUser.username} has been removed from Moderator role.`
        });
    } catch (err) {
        next(err);
    }
};

/**
 * PATCH /api/admin/users/:id/ban
 * Bans or unbans a non-admin account.
 */
export const setUserBanStatus = async (req, res, next) => {
    try {
        const { id } = req.params;
        const { banned, reason = '' } = req.body;

        if (!mongoose.Types.ObjectId.isValid(id)) {
            return res.status(400).json({ success: false, error: 'Invalid user ID.' });
        }

        const targetUser = await User.findById(id).select('-password');
        if (!targetUser) {
            return res.status(404).json({ success: false, error: 'User not found.' });
        }

        if (targetUser._id.toString() === req.user.id.toString()) {
            return res.status(403).json({ success: false, error: 'You cannot ban or unban yourself.' });
        }

        if (targetUser.role === 'admin') {
            return res.status(403).json({ success: false, error: 'Cannot ban an admin account.' });
        }

        targetUser.isBanned = Boolean(banned);
        if (targetUser.isBanned) {
            targetUser.banReason = typeof reason === 'string' ? reason.trim() : '';
            targetUser.bannedAt = new Date();
        } else {
            targetUser.banReason = '';
            targetUser.bannedAt = null;
        }
        await targetUser.save();

        res.json({
            success: true,
            user: {
                id: targetUser._id.toString(),
                _id: targetUser._id,
                username: targetUser.username,
                email: targetUser.email,
                role: targetUser.role,
                isBanned: targetUser.isBanned,
                banReason: targetUser.banReason,
                bannedAt: targetUser.bannedAt,
                profilePic: targetUser.profilePic,
                createdAt: targetUser.createdAt
            },
            message: targetUser.isBanned
                ? `${targetUser.username} has been banned.`
                : `${targetUser.username} has been unbanned.`
        });
    } catch (err) {
        next(err);
    }
};

/**
 * DELETE /api/admin/users/:id
 * Permanently deletes a non-admin user and all of their content.
 */
export const deleteUser = async (req, res, next) => {
    try {
        const { id } = req.params;

        if (!mongoose.Types.ObjectId.isValid(id)) {
            return res.status(400).json({ success: false, error: 'Invalid user ID.' });
        }

        const targetUser = await User.findById(id).select('-password');
        if (!targetUser) {
            return res.status(404).json({ success: false, error: 'User not found.' });
        }

        if (targetUser._id.toString() === req.user.id.toString()) {
            return res.status(403).json({ success: false, error: 'You cannot delete your own account from the admin panel.' });
        }

        if (targetUser.role === 'admin') {
            return res.status(403).json({ success: false, error: 'Cannot delete an admin account.' });
        }

        await deleteUserCascade(id);

        res.json({
            success: true,
            message: `@${targetUser.username} and all their content have been permanently deleted.`
        });
    } catch (err) {
        next(err);
    }
};
