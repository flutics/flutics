// One record of "this visitor has already signed up", written by the inline
// Signup form and read by the exit modal so it never asks twice.
export const SIGNED_UP_KEY = 'flutics-site-signed-up';

export function markSignedUp() {
  try {
    localStorage.setItem(SIGNED_UP_KEY, '1');
  } catch {
    // Private mode or storage disabled: the form still worked.
  }
}

export function alreadySignedUp() {
  try {
    return localStorage.getItem(SIGNED_UP_KEY) === '1';
  } catch {
    return false;
  }
}
