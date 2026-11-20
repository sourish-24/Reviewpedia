import User from '../models/User.js';
import Review from '../models/Review.js';
import Comment from '../models/Comment.js';
import Snippet from '../models/Snippet.js';
import Conversation from '../models/Conversation.js';
import Message from '../models/Message.js';
import jwt from 'jsonwebtoken';

const getJwtSecret = () => {
    if (process.env.JWT_SECRET) return process.env.JWT_SECRET;
    console.warn('⚠️ WARNING: JWT_SECRET environment variable is missing. Using default fallback secret key.');
    return 'reviewpedia_default_jwt_secret_key_production_2026';
};

export const registerUser = async (data) => {
    const { username, email, password } = data;
    
    const existingUser = await User.findOne({ $or: [{ email }, { username }] });
    if (existingUser) {
        throw new Error('User already exists with this email or username');
    }

    const newUser = new User({ username, email, password });
    await newUser.save();

    const payload = {
        id: newUser._id,
        username: newUser.username,
        email: newUser.email,
        role: newUser.role,
        profilePic: newUser.profilePic,
        totalMediaBytes: newUser.totalMediaBytes || 0
    };

    const token = jwt.sign(payload, getJwtSecret(), { expiresIn: '7d' });

    return {
        token,
        user: payload
    };
};

export const loginUser = async (email, password) => {
    const user = await User.findOne({ email });
    if (!user) {
        throw new Error('Invalid credentials');
    }

    const isMatch = await user.comparePassword(password);
    if (!isMatch) {
        throw new Error('Invalid credentials');
    }

    if (user.isBanned) {
        const msg = user.banReason
            ? `Your account has been banned. Reason: ${user.banReason}`
            : 'Your account has been banned.';
        const banErr = new Error(msg);
        banErr.banned = true;
        throw banErr;
    }

    const payload = {
        id: user._id,
        username: user.username,
        email: user.email,
        role: user.role,
        profilePic: user.profilePic,
        totalMediaBytes: user.totalMediaBytes || 0
    };

    const token = jwt.sign(payload, getJwtSecret(), { expiresIn: '7d' });

    return {
        token,
        user: payload
    };
};

export const updateProfile = async (userId, data) => {
    const user = await User.findById(userId);
    if (!user) {
        throw new Error('User not found');
    }

    const oldUsername = user.username;
    if (data.username && data.username !== user.username) {
        const existingUsername = await User.findOne({ username: data.username });
        if (existingUsername) throw new Error('Username already taken');
        user.username = data.username;

        // Cascade username update to user's existing reviews
        await Review.updateMany(
            { $or: [{ 'user.id': user._id.toString() }, { 'user.id': user._id }, { 'user.name': oldUsername }] },
            { $set: { 'user.name': data.username } }
        );
    }

    if (data.email && data.email !== user.email) {
        const existingEmail = await User.findOne({ email: data.email });
        if (existingEmail) throw new Error('Email already taken');
        user.email = data.email;
    }

    if (data.profilePic) {
        user.profilePic = data.profilePic;
    }

    await user.save();

    const payload = {
        id: user._id,
        username: user.username,
        email: user.email,
        role: user.role,
        profilePic: user.profilePic,
        totalMediaBytes: user.totalMediaBytes || 0
    };

    const token = jwt.sign(payload, getJwtSecret(), { expiresIn: '7d' });

    return {
        token,
        user: {
            id: user._id,
            username: user.username,
            email: user.email,
            role: user.role,
            profilePic: user.profilePic,
            totalMediaBytes: user.totalMediaBytes || 0
        }
    };
};

export const deleteUserCascade = async (userId) => {
    const user = await User.findById(userId);
    if (!user) {
        throw new Error('User not found');
    }

    const userFilter = { $or: [{ 'user.id': user._id.toString() }, { 'user.id': user._id }] };

    await Review.deleteMany(userFilter);
    await Comment.deleteMany(userFilter);
    await Snippet.deleteMany(userFilter);
    await Snippet.updateMany({}, { $pull: { comments: { 'user.id': { $in: [user._id.toString(), user._id] } } } });

    const userConvos = await Conversation.find({ participants: userId });
    const userConvoIds = userConvos.map(c => c._id);
    if (userConvoIds.length > 0) {
        await Message.deleteMany({
            $or: [{ conversationId: { $in: userConvoIds } }, { sender: userId }]
        });
        await Conversation.deleteMany({ participants: userId });
    }

    await User.findByIdAndDelete(userId);

    return { success: true, username: user.username, message: 'Account deleted successfully' };
};

export const deleteAccount = async (userId, confirmEmail) => {
    const user = await User.findById(userId);
    if (!user) {
        throw new Error('User not found');
    }

    if (!confirmEmail || confirmEmail.trim().toLowerCase() !== user.email.toLowerCase()) {
        throw new Error('Email address does not match');
    }

    return deleteUserCascade(userId);
};

export const resetUserPassword = async (email, newPassword) => {
    const cleanEmail = (email || '').trim().toLowerCase();
    const user = await User.findOne({ email: cleanEmail });
    if (!user) {
        throw new Error('No account found with this email address');
    }
    if (user.isBanned) {
        throw new Error('Your account has been banned.');
    }

    if (!newPassword || newPassword.length < 6) {
        throw new Error('Password must be at least 6 characters long');
    }

    user.password = newPassword;
    await user.save();

    const payload = {
        id: user._id,
        username: user.username,
        email: user.email,
        role: user.role,
        profilePic: user.profilePic,
        totalMediaBytes: user.totalMediaBytes || 0
    };

    const token = jwt.sign(payload, getJwtSecret(), { expiresIn: '7d' });

    return {
        token,
        user: payload
    };
};
