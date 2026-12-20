// Signed-out pages that must stay put when the shell's /me probe returns 401.
const signedOutPages = ['/forgot-password', '/reset-password', '/accept-invite'];

export function shouldRedirectToLogin(status: number, path: string, pathname: string, errorCode?: string): boolean {
  return status === 401 && errorCode !== 'snowflake_auth_required' && !path.startsWith('/auth/') && pathname !== '/login' && !signedOutPages.includes(pathname) && !pathname.startsWith('/p/');
}
