import { createContext, useContext, useState, useCallback, useMemo } from 'react';
import { api } from './api';

// Global auth state. Any component calls useAuth() instead of receiving token/user via props.
const AuthContext = createContext(null);

const load = (k) => JSON.parse(localStorage.getItem(k) || 'null');

export function AuthProvider({ children }) {
  const [token, setToken] = useState(() => load('token'));
  const [user, setUser] = useState(() => load('user'));

  const persist = (res) => {
    localStorage.setItem('token', JSON.stringify(res.token));
    localStorage.setItem('user', JSON.stringify(res.user));
    setToken(res.token);
    setUser(res.user);
  };

  const login = useCallback(async (email, password) => persist(await api('/login', { method: 'POST', body: { email, password } })), []);
  const register = useCallback(async (data) => persist(await api('/register', { method: 'POST', body: data })), []);

  const logout = useCallback(async () => {
    try { await api('/logout', { method: 'POST', token }); } catch { /* token may already be invalid */ }
    localStorage.clear();
    setToken(null);
    setUser(null);
  }, [token]);

  const value = useMemo(() => ({ user, token, login, register, logout }), [user, token, login, register, logout]);
  return <AuthContext value={value}>{children}</AuthContext>; // React 19: Context itself is the provider
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside <AuthProvider>');
  return ctx;
}
