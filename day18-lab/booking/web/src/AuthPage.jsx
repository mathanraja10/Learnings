import { useState } from 'react';
import { useAuth } from './AuthContext';
import { useForm } from './useForm';
import { Field, LogoMark } from './ui';

const validate = (mode) => ({ name, email, password }) => {
  const e = {};
  if (mode === 'register' && name.trim().length < 2) e.name = 'Enter your full name (at least 2 characters).';
  if (!/^\S+@\S+\.\S+$/.test(email)) e.email = 'Enter a valid email address.';
  if (password.length < (mode === 'register' ? 6 : 1)) e.password = mode === 'register' ? 'Use at least 6 characters.' : 'Enter your password.';
  return e;
};

export function AuthPage() {
  const { login, register } = useAuth();
  const [mode, setMode] = useState('login');

  const { errors, field, handleSubmit, submitting } = useForm({
    initial: { name: '', email: '', password: '', role: 'customer' },
    validate: validate(mode),
    resetOnSuccess: false,
    onSubmit: (v) => (mode === 'login' ? login(v.email, v.password) : register(v)),
  });

  return (
    <div className="auth">
      <section className="auth-art" aria-hidden="true">
        <div className="brand brand-light"><LogoMark size={34} /><span>BookEasy</span></div>
        <div>
          <h1>Pick a service. Pick a time. You're booked.</h1>
          <p>See open times as they are, move or cancel whenever plans change, and get a reminder before you go.</p>
        </div>
        <div className="art-slots">
          <span>9:00 am</span><span>9:30 am</span><span className="taken">10:00 am</span><span className="picked">10:30 am</span><span>11:00 am</span>
        </div>
      </section>

      <section className="auth-form">
        <form onSubmit={handleSubmit} noValidate className="form">
          <div className="brand brand-mobile"><LogoMark size={30} /><span>BookEasy</span></div>
          <h2>{mode === 'login' ? 'Welcome back' : 'Create your account'}</h2>
          <p className="muted">{mode === 'login' ? 'Log in to manage your appointments.' : 'It takes less than a minute.'}</p>

          {mode === 'register' && <Field label="Full name" error={errors.name}><input autoComplete="name" {...field('name')} /></Field>}
          <Field label="Email" error={errors.email}><input type="email" autoComplete="email" {...field('email')} /></Field>
          <Field label="Password" error={errors.password}><input type="password" autoComplete={mode === 'login' ? 'current-password' : 'new-password'} {...field('password')} /></Field>
          {mode === 'register' && (
            <Field label="I am a" error={errors.role}>
              <select {...field('role')}>
                <option value="customer">Customer, booking appointments</option>
                <option value="provider">Provider, offering services</option>
              </select>
            </Field>
          )}
          {errors.form && <p className="error" role="alert">{errors.form}</p>}
          <button className="btn btn-primary btn-lg" disabled={submitting}>{submitting ? 'One moment…' : mode === 'login' ? 'Log in' : 'Create account'}</button>
          <p className="switch">
            {mode === 'login' ? 'New to BookEasy?' : 'Already have an account?'}{' '}
            <button type="button" className="link" onClick={() => setMode(mode === 'login' ? 'register' : 'login')}>
              {mode === 'login' ? 'Create an account' : 'Log in'}
            </button>
          </p>
          <p className="hint">Demo accounts: customer@example.com or provider@example.com, password “password”.</p>
        </form>
      </section>
    </div>
  );
}
