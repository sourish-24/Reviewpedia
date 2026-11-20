import express from 'express';
import { listUsers, setUserRole, setUserBanStatus, deleteUser } from '../controllers/adminController.js';
import { requireAuth, requireAdmin } from '../middlewares/authMiddleware.js';

const router = express.Router();

router.use(requireAuth, requireAdmin);

router.get('/users', listUsers);
router.patch('/users/:id/role', setUserRole);
router.patch('/users/:id/ban', setUserBanStatus);
router.delete('/users/:id', deleteUser);

export default router;
