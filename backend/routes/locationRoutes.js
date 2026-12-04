import express from 'express';
import { getApproxLocationByIp } from '../utils/ipLocation.js';

const router = express.Router();

/**
 * GET /api/location/approx
 * Resolves the caller's approximate city-level location from their IP address.
 */
router.get('/approx', async (req, res) => {
    try {
        const location = await getApproxLocationByIp(req);
        if (!location) {
            return res.status(503).json({
                success: false,
                error: 'Could not determine approximate location from IP'
            });
        }
        return res.json({ success: true, location });
    } catch (err) {
        return res.status(500).json({
            success: false,
            error: err.message || 'Location lookup failed'
        });
    }
});

export default router;
