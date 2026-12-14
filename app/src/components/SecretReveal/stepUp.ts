/**
 * Obtains a secure session for an explicit reveal.
 *
 * The second-factor prompt (OTP or passkey) comes first. The password re-entry
 * prompt runs only when that prompt reports an empty session id, which the
 * host does for an account with no second factor. A dismissal rejects, so the
 * caller never falls through to the reveal request.
 */
export async function obtainRevealSecureSession(
  openSecondFactor: () => Promise<string>,
  openPasswordReentry: () => Promise<string>,
): Promise<string> {
  const sessionId = await openSecondFactor()
  if (sessionId)
    return sessionId
  return openPasswordReentry()
}
