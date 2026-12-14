import userApi from '@/api/user'
import { TwoFACancelledError, use2FAModal } from '@/components/TwoFA'
import { useUserStore } from '@/pinia'
import PasswordReentry from './PasswordReentry.vue'
import { obtainRevealSecureSession } from './stepUp'

/**
 * Establishes the step-up an explicit reveal needs: the existing two-factor
 * prompt first, then, for an account without a second factor, a password
 * re-entry prompt. A dismissal rejects with TwoFACancelledError so the caller
 * sends no reveal request.
 */
export function useRevealStepUp() {
  const twoFAModal = use2FAModal()
  const userStore = useUserStore()

  function openPasswordReentry(): Promise<string> {
    return new Promise((resolve, reject) => {
      const { modal } = useGlobalApp()
      const instance = modal.confirm({
        title: $gettext('Confirm your current password'),
        centered: true,
        closable: true,
        keyboard: true,
        maskClosable: false,
        footer: null,
        width: '440px',
        appContext: getCurrentInstance()?.appContext,
        content: () => h(PasswordReentry, {
          verify: async (password: string) => {
            try {
              const result = await userApi.startPasswordSecureSession(password)
              if (!result.session_id)
                return false
              userStore.setSecureSession(result.session_id, result.session_ttl)
              instance.destroy()
              resolve(result.session_id)
              return true
            }
            catch {
              // The request layer reports the failure; keep the prompt open.
              return false
            }
          },
        }),
        onCancel: () => {
          instance.destroy()
          reject(new TwoFACancelledError())
        },
      })
    })
  }

  async function ensureStepUp(): Promise<void> {
    const sessionId = await obtainRevealSecureSession(
      () => twoFAModal.open(),
      openPasswordReentry,
    )
    if (!sessionId)
      throw new TwoFACancelledError()
  }

  return { ensureStepUp }
}

export default useRevealStepUp
