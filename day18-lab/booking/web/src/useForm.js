import { useState } from 'react';
import { ApiError } from './api';

// Reusable form logic: values, client-side validation, touched fields, server (422) errors.
// validate(values) -> { field: 'message' }   (empty object = valid)
export function useForm({ initial, validate, onSubmit, resetOnSuccess = true }) {
  const [values, setValues] = useState(initial);
  const [touched, setTouched] = useState({});
  const [serverErrors, setServerErrors] = useState({});
  const [submitting, setSubmitting] = useState(false);

  const clientErrors = validate(values);
  const errors = {};
  for (const key of new Set([...Object.keys(clientErrors), ...Object.keys(serverErrors)])) {
    if (touched[key] && clientErrors[key]) errors[key] = clientErrors[key];
    else if (serverErrors[key]) errors[key] = serverErrors[key];
  }

  const field = (name) => ({
    name,
    value: values[name],
    onChange: (e) => {
      setValues((v) => ({ ...v, [name]: e.target.value }));
      setServerErrors((s) => ({ ...s, [name]: undefined, form: undefined }));
    },
    onBlur: () => setTouched((t) => ({ ...t, [name]: true })),
    'aria-invalid': !!errors[name],
  });

  // for values that are not plain text inputs (e.g. a chosen File)
  const setValue = (name, value) => {
    setValues((v) => ({ ...v, [name]: value }));
    setServerErrors((s) => ({ ...s, [name]: undefined, form: undefined }));
  };

  async function handleSubmit(e) {
    e.preventDefault();
    setTouched(Object.fromEntries(Object.keys(values).map((k) => [k, true])));
    if (Object.keys(clientErrors).length) return; // invalid: never hit the server

    setSubmitting(true);
    try {
      await onSubmit(values);
      if (resetOnSuccess) { setValues(initial); setTouched({}); }
      setServerErrors({});
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) {
        setServerErrors(Object.fromEntries(Object.entries(err.errors || {}).map(([k, v]) => [k, v[0]])));
      } else {
        setServerErrors({ form: err.message });
      }
    } finally {
      setSubmitting(false);
    }
  }

  return { values, errors, field, setValue, handleSubmit, submitting };
}
