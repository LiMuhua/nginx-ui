import type { ModelBase } from '@/api/curd'
import { extendCurdApi, http, useCurdApi } from '@uozi-admin/request'

export interface User extends ModelBase {
  name: string
  password: string
  enabled_2fa: boolean
  mfa_required: boolean
  mfa_policy_source: 'optional' | 'user' | 'global'
  mfa_pending: boolean
  status: boolean
  language: string
}

/** A short-lived secure session issued after re-entering the current password. */
export interface PasswordSecureSessionResponse {
  session_id: string
  /** Seconds the backend keeps the re-authentication session valid. */
  session_ttl?: number
}

const user = extendCurdApi(useCurdApi<User>('/users'), {
  resetMFA: (id: number) => http.post(`/users/${id}/mfa/reset`),
  getCurrentUser: () => {
    return http.get('/user', { skipNodeProxy: true })
  },
  updateCurrentUser: (data: Partial<User>) => {
    return http.post('/user', data, { skipNodeProxy: true })
  },
  updateCurrentUserPassword: (data: { old_password: string, new_password: string }) => {
    return http.post('/user/password', data, { skipNodeProxy: true })
  },
  updateCurrentUserLanguage: (data: { language: string }) => {
    return http.post('/user/language', data, { skipNodeProxy: true })
  },
  // The caller reports a failure itself. The endpoint also answers 403 when
  // the session-binding cookie is missing, which must not end the session.
  fetchShortToken: (): Promise<{ short_token: string }> => {
    return http.post('/token/short', {}, { skipNodeProxy: true, skipAuthRedirect: true, skipErrHandling: true })
  },
  /**
   * Re-enters the current password to obtain a short-lived secure session. The
   * backend accepts this only for an account without a second factor, which
   * must use the two-factor step-up instead; a refusal must not log the user
   * out. The body is encrypted like login, so the password never travels in
   * clear.
   */
  startPasswordSecureSession: (password: string): Promise<PasswordSecureSessionResponse> => {
    return http.post('/user/secure_session/password', { password }, {
      crypto: true,
      skipNodeProxy: true,
      skipAuthRedirect: true,
    })
  },
})

export default user
